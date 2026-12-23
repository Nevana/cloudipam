package iam

import (
	"context"
	"regexp"
	"strings"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

// A service account is a flagged local user (migration 0016); this file maps
// between the two. Only super admins manage them.

const serviceEmailDomain = "@service-account.invalid"

var serviceNameRe = regexp.MustCompile(`^sa-[a-z0-9]([a-z0-9-]{0,56}[a-z0-9])?$`)

func (s *Service) toServiceAccount(u *domain.User) *domain.ServiceAccount {
	return &domain.ServiceAccount{ID: u.ID, Name: u.DisplayName, Disabled: u.Disabled, Managed: s.managed.accounts[u.ID], Meta: u.Meta}
}

func (s *Service) refuseManagedAccount(id string) error {
	if s.managed.accounts[id] {
		return domain.Errorf(domain.CodePermissionDenied, "service account %s %s", id, errManaged)
	}
	return nil
}

// serviceAccount loads one and hides ordinary users behind NOT_FOUND.
func serviceAccount(ctx context.Context, r *postgres.Repo, id string, forUpdate bool) (*domain.User, error) {
	u, err := r.GetUser(ctx, id, forUpdate)
	if err == nil && !u.IsServiceAccount {
		return nil, domain.Errorf(domain.CodeNotFound, "service account %q not found", id)
	}
	return u, err
}

func (s *Service) ListServiceAccounts(ctx context.Context, p domain.PageRequest) (domain.Page[*domain.ServiceAccount], error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return domain.Page[*domain.ServiceAccount]{}, err
	}
	page, err := s.store.Read().ListUsers(ctx, p, "", true)
	out := domain.Page[*domain.ServiceAccount]{NextCursor: page.NextCursor, Items: []*domain.ServiceAccount{}}
	for _, u := range page.Items {
		out.Items = append(out.Items, s.toServiceAccount(u))
	}
	return out, err
}

func (s *Service) GetServiceAccount(ctx context.Context, id string) (*domain.ServiceAccount, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	u, err := serviceAccount(ctx, s.store.Read(), id, false)
	if err != nil {
		return nil, err
	}
	return s.toServiceAccount(u), nil
}

func (s *Service) CreateServiceAccount(ctx context.Context, in domain.ServiceAccountCreate) (*domain.ServiceAccount, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	var f domain.FieldErrors
	if !serviceNameRe.MatchString(in.Name) {
		f.Add("name", domain.CodeValidation, "must look like sa-<name>: lowercase letters, digits and hyphens, at most 59 characters")
	}
	if err := f.Err(); err != nil {
		return nil, err
	}
	id, err := s.store.Read().CreateUser(ctx, &domain.User{Provider: "local", Email: in.Name + serviceEmailDomain,
		DisplayName: in.Name, IsServiceAccount: true}, nil)
	if err != nil {
		return nil, err
	}
	return s.GetServiceAccount(ctx, id)
}

func (s *Service) UpdateServiceAccount(ctx context.Context, id string, rev int64, in domain.ServiceAccountUpdate) (*domain.ServiceAccount, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if err := s.refuseManagedAccount(id); err != nil {
		return nil, err
	}
	var f domain.FieldErrors
	domain.AnySet(&f, in.Disabled.Set)
	domain.NotNull(&f, "disabled", in.Disabled)
	if err := f.Err(); err != nil {
		return nil, err
	}
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		u, err := serviceAccount(ctx, r, id, true)
		if err != nil {
			return err
		}
		if rev != 0 && rev != u.Revision {
			return domain.Errorf(domain.CodeRevisionMismatch, "service account is at revision %d", u.Revision)
		}
		wasActive := !u.Disabled
		in.Disabled.Apply(&u.Disabled)
		if err := r.UpdateUser(ctx, u); err != nil {
			return err
		}
		if wasActive && u.Disabled { // tokens stay listed but stop working at once
			return r.RevokeUserSessions(ctx, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetServiceAccount(ctx, id)
}

// DeleteServiceAccount removes its tokens and bindings through the foreign keys.
func (s *Service) DeleteServiceAccount(ctx context.Context, id string) error {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return err
	}
	if err := s.refuseManagedAccount(id); err != nil {
		return err
	}
	return s.store.InTx(ctx, func(r *postgres.Repo) error {
		if _, err := serviceAccount(ctx, r, id, true); err != nil {
			return err
		}
		return r.DeleteUser(ctx, id)
	})
}

func (s *Service) ListServiceAccountTokens(ctx context.Context, id string) ([]*domain.APIToken, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if _, err := serviceAccount(ctx, s.store.Read(), id, false); err != nil {
		return nil, err
	}
	return s.store.Read().ListTokens(ctx, id, "")
}

func (s *Service) CreateServiceAccountToken(ctx context.Context, id string, in domain.TokenCreate) (*domain.APIToken, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	u, err := serviceAccount(ctx, s.store.Read(), id, false)
	if err != nil {
		return nil, err
	}
	if u.Disabled {
		return nil, domain.Errorf(domain.CodeValidation, "service account is disabled")
	}
	return s.newToken(ctx, u.ID, u.DisplayName, in)
}

func (s *Service) RevokeServiceAccountToken(ctx context.Context, id, tokenID string) error {
	p, err := principal(ctx)
	if err != nil {
		return err
	}
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return err
	}
	if _, err := serviceAccount(ctx, s.store.Read(), id, false); err != nil {
		return err
	}
	if s.managed.accounts[id] { // the deployment re-creates its token at the next start: rotate the Secret instead
		toks, err := s.store.Read().ListTokens(ctx, id, "")
		if err != nil {
			return err
		}
		for _, t := range toks {
			if t.ID == tokenID && t.Name == managedTokenName {
				return domain.Errorf(domain.CodePermissionDenied, "this token %s; rotate its Secret instead", errManaged)
			}
		}
	}
	if err := s.store.Read().RevokeToken(ctx, id, tokenID, ""); err != nil {
		return err
	}
	s.security(ctx, "TOKEN_REVOKED", p.Email, p.UserID, p.Email, map[string]any{"token_id": tokenID, "service_account_id": id})
	return nil
}
