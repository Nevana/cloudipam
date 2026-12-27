package iam

import (
	"context"
	"strings"

	"github.com/Nevana/cloudipam/internal/auth"
	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

// ─── Users ──────────────────────────────────────────────────────────────────

// requireDirectory guards the user and group lists. Super admins pass, and so
// does anyone who can grant roles somewhere (ipam.iam.setPolicy), because the
// access-policy member picker reads these lists to offer candidates. Everyone
// else is denied: the directory reveals every account's email, super-admin and
// MFA status, which must not be exposed to users who hold no access at all.
func (s *Service) requireDirectory(ctx context.Context) error {
	a, err := s.Access(ctx)
	if err != nil {
		return err
	}
	if a.SuperAdmin() || a.HoldsAnywhere(domain.PermIAMSetPolicy) {
		return nil
	}
	return domain.Errorf(domain.CodePermissionDenied,
		"only super admins or users who can grant access may list the directory")
}

// ListUsers lists accounts for the access-policy member picker; it is limited
// to super admins and users who can grant roles (see requireDirectory) and
// exposes no credentials.
func (s *Service) ListUsers(ctx context.Context, p domain.PageRequest, provider string) (domain.Page[*domain.User], error) {
	if err := s.requireDirectory(ctx); err != nil {
		return domain.Page[*domain.User]{}, err
	}
	return s.store.Read().ListUsers(ctx, p, provider, false)
}

func (s *Service) GetUser(ctx context.Context, id string) (*domain.User, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if !p.SuperAdmin && p.UserID != id {
		return nil, domain.Errorf(domain.CodePermissionDenied, "only super admins can view other users")
	}
	return s.store.Read().GetUser(ctx, id, false)
}

func validateEmail(f *domain.FieldErrors, field, e string) {
	if len(e) > 320 || !emailRe.MatchString(e) {
		f.Add(field, domain.CodeValidation, "must be an email address")
	}
}

func (s *Service) CreateUser(ctx context.Context, in domain.UserCreate) (*domain.User, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if in.Provider == "" {
		in.Provider = "local"
	}
	in.Email = strings.TrimSpace(in.Email)
	var f domain.FieldErrors
	validateEmail(&f, "email", in.Email)
	f.MaxLen("display_name", in.DisplayName, 128)
	var hash *string
	if in.Invite && in.Provider != "local" {
		f.Add("invite", domain.CodeValidation, "federated users sign in with their identity provider")
	}
	if in.Provider == "local" {
		if in.Invite {
			if in.Password != nil {
				f.Add("password", domain.CodeValidation, "an invited user sets it")
			}
		} else if in.Password == nil {
			f.Add("password", domain.CodeValidation, "is required for local users")
		} else if err := auth.ValidatePassword(*in.Password); err != nil {
			f.Add("password", domain.CodeValidation, "%s", err.Error())
		}
	} else if in.Password != nil {
		f.Add("password", domain.CodeValidation, "federated users sign in with their identity provider")
	}
	if in.ExternalSubject != nil && in.Provider == "local" {
		f.Add("external_subject", domain.CodeValidation, "only federated users have an external subject")
	}
	if err := f.Err(); err != nil {
		return nil, err
	}
	if in.Invite {
		if err := s.inviteReady(ctx); err != nil {
			return nil, err
		}
	}
	if in.Password != nil {
		h, err := auth.HashPassword(*in.Password)
		if err != nil {
			return nil, err
		}
		hash = &h
	}
	var id string
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		var err error
		id, err = r.CreateUser(ctx, &domain.User{Provider: in.Provider, Email: in.Email, DisplayName: in.DisplayName, IsSuperAdmin: in.IsSuperAdmin, ExternalSubject: in.ExternalSubject}, hash)
		if err != nil || !in.Invite {
			return err
		}
		return s.sendInvite(ctx, r, id, in.Email)
	})
	if err != nil {
		return nil, err
	}
	return s.store.Read().GetUser(ctx, id, false)
}

func (s *Service) UpdateUser(ctx context.Context, id string, rev int64, in domain.UserUpdate) (*domain.User, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	var f domain.FieldErrors
	domain.AnySet(&f, in.Email.Set, in.DisplayName.Set, in.Password.Set, in.IsSuperAdmin.Set, in.Disabled.Set)
	domain.NotNull(&f, "email", in.Email)
	domain.NotNull(&f, "display_name", in.DisplayName)
	domain.NotNull(&f, "password", in.Password)
	domain.NotNull(&f, "is_super_admin", in.IsSuperAdmin)
	domain.NotNull(&f, "disabled", in.Disabled)
	if in.Email.Set && !in.Email.Null {
		validateEmail(&f, "email", in.Email.Value)
	}
	f.MaxLen("display_name", in.DisplayName.Value, 128)
	if in.Password.Set && !in.Password.Null {
		if err := auth.ValidatePassword(in.Password.Value); err != nil {
			f.Add("password", domain.CodeValidation, "%s", err.Error())
		}
	}
	if err := f.Err(); err != nil {
		return nil, err
	}
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		u, err := r.GetUser(ctx, id, true)
		if err != nil {
			return err
		}
		if rev != 0 && rev != u.Revision {
			return domain.Errorf(domain.CodeRevisionMismatch, "user is at revision %d", u.Revision)
		}
		if u.IsServiceAccount {
			return domain.Errorf(domain.CodeValidation, "service accounts are managed under /v1/iam/service-accounts")
		}
		if in.Password.Set && u.Provider != "local" {
			return fieldErr("password", "federated users sign in with their identity provider")
		}
		wasActive := !u.Disabled
		in.Email.Apply(&u.Email)
		in.DisplayName.Apply(&u.DisplayName)
		in.IsSuperAdmin.Apply(&u.IsSuperAdmin)
		in.Disabled.Apply(&u.Disabled)
		if err := r.UpdateUser(ctx, u); err != nil {
			return err
		}
		if in.Password.Set {
			h, err := auth.HashPassword(in.Password.Value)
			if err != nil {
				return err
			}
			if err := r.SetPassword(ctx, id, h); err != nil {
				return err
			}
		}
		if wasActive && u.Disabled || in.Password.Set {
			return r.RevokeUserSessions(ctx, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.store.Read().GetUser(ctx, id, false)
}

func (s *Service) DeleteUser(ctx context.Context, id string) error {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return err
	}
	return s.store.InTx(ctx, func(r *postgres.Repo) error { return r.DeleteUser(ctx, id) })
}

// ─── Groups ─────────────────────────────────────────────────────────────────

func (s *Service) ListGroups(ctx context.Context) ([]*domain.Group, error) {
	if err := s.requireDirectory(ctx); err != nil {
		return nil, err
	}
	gs, err := s.store.Read().ListGroups(ctx)
	for _, g := range gs {
		g.Managed = s.managed.groups[g.ID]
	}
	return gs, err
}

func (s *Service) GetGroup(ctx context.Context, id string) (*domain.Group, error) {
	if _, err := principal(ctx); err != nil {
		return nil, err
	}
	g, err := s.store.Read().GetGroup(ctx, id, false)
	if err == nil {
		g.Managed = s.managed.groups[g.ID]
	}
	return g, err
}

func (s *Service) refuseManagedGroup(id string) error {
	if s.managed.groups[id] {
		return domain.Errorf(domain.CodePermissionDenied, "group %s %s", id, errManaged)
	}
	return nil
}

func validateGroup(f *domain.FieldErrors, g *domain.Group, members []string, mappings []domain.GroupMapping) {
	f.Slug("name", g.Name)
	f.MaxLen("display_name", g.DisplayName, 128)
	f.MaxLen("description", g.Description, 2048)
	for _, m := range members {
		if !domain.IsUUID(m) {
			f.Add("members", domain.CodeValidation, "%q is not a user id", m)
		}
	}
	for _, m := range mappings {
		if m.Provider == "" || m.ExternalGroup == "" || len(m.ExternalGroup) > 256 {
			f.Add("mappings", domain.CodeValidation, "each mapping needs a provider and an external_group (≤256 chars)")
		}
	}
}

func (s *Service) CreateGroup(ctx context.Context, in domain.GroupCreate) (*domain.Group, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	g := &domain.Group{Name: in.Name, DisplayName: in.DisplayName, Description: in.Description}
	var f domain.FieldErrors
	validateGroup(&f, g, in.Members, in.Mappings)
	if err := f.Err(); err != nil {
		return nil, err
	}
	var id string
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		var err error
		if id, err = r.CreateGroup(ctx, g); err != nil {
			return err
		}
		if err := r.SetManualMembers(ctx, id, nonNil(in.Members)); err != nil {
			return err
		}
		return r.SetMappings(ctx, id, in.Mappings)
	})
	if err != nil {
		return nil, err
	}
	return s.store.Read().GetGroup(ctx, id, false)
}

func (s *Service) UpdateGroup(ctx context.Context, id string, rev int64, in domain.GroupUpdate) (*domain.Group, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if err := s.refuseManagedGroup(id); err != nil {
		return nil, err
	}
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		g, err := r.GetGroup(ctx, id, true)
		if err != nil {
			return err
		}
		if rev != 0 && rev != g.Revision {
			return domain.Errorf(domain.CodeRevisionMismatch, "group is at revision %d", g.Revision)
		}
		in.Name.Apply(&g.Name)
		in.DisplayName.Apply(&g.DisplayName)
		in.Description.Apply(&g.Description)
		var f domain.FieldErrors
		domain.AnySet(&f, in.Name.Set, in.DisplayName.Set, in.Description.Set, in.Members.Set, in.Mappings.Set)
		validateGroup(&f, g, in.Members.Value, in.Mappings.Value)
		if err := f.Err(); err != nil {
			return err
		}
		if err := r.UpdateGroup(ctx, g); err != nil {
			return err
		}
		if in.Members.Set {
			if err := r.SetManualMembers(ctx, id, nonNil(in.Members.Value)); err != nil {
				return err
			}
		}
		if in.Mappings.Set {
			return r.SetMappings(ctx, id, in.Mappings.Value)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.store.Read().GetGroup(ctx, id, false)
}

func (s *Service) DeleteGroup(ctx context.Context, id string) error {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return err
	}
	if err := s.refuseManagedGroup(id); err != nil {
		return err
	}
	return s.store.InTx(ctx, func(r *postgres.Repo) error { return r.DeleteGroup(ctx, id) })
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
