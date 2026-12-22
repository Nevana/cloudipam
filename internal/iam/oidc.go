package iam

import (
	"context"
	"net/url"
	"strings"

	"github.com/Nevana/cloudIPAM/internal/auth"
	"github.com/Nevana/cloudIPAM/internal/domain"
	"github.com/Nevana/cloudIPAM/internal/repository/postgres"
)

// ─── OIDC (Google, Entra ID, generic) ───────────────────────────────────────

// BeginOIDC stores a single-use state and returns the IdP authorization URL.
func (s *Service) BeginOIDC(ctx context.Context, providerID, redirect string) (string, error) {
	r := s.store.Read()
	p, err := r.GetProvider(ctx, providerID, false)
	if err != nil {
		return "", err
	}
	if p.Kind == "local" || !p.Enabled {
		return "", domain.Errorf(domain.CodeNotFound, "no enabled federated provider %q", providerID)
	}
	state, nonce, verifier := auth.RandomString(24), auth.RandomString(24), auth.RandomString(48)
	// Store first: it rejects a flood before we call the identity provider.
	if err := r.PutOIDCState(ctx, state, providerID, nonce, verifier, SafeRedirect(redirect), maxOIDCStates); err != nil {
		return "", err
	}
	u, err := s.oidc.AuthURL(ctx, p, state, nonce, verifier)
	if err != nil {
		s.log.Warn("oidc begin failed", "provider", providerID, "err", err)
		return "", domain.Errorf(domain.CodeUnavailable, "identity provider %s is not reachable or not configured", providerID)
	}
	return u, nil
}

// CompleteOIDC handles the callback: verifies the IdP response, finds or
// provisions the user, syncs IdP groups and opens a session.
func (s *Service) CompleteOIDC(ctx context.Context, providerID, state, code string) (token, redirect string, err error) {
	r := s.store.Read()
	nonce, verifier, redirect, ok, err := r.TakeOIDCState(ctx, state, providerID)
	if err != nil {
		return "", "/", err
	}
	if !ok {
		return "", "/", domain.Errorf(domain.CodeUnauthenticated, "sign-in request expired or was already used; please try again")
	}
	p, err := r.GetProvider(ctx, providerID, false)
	if err != nil {
		return "", redirect, err
	}
	if !p.Enabled {
		return "", redirect, domain.Errorf(domain.CodePermissionDenied, "identity provider %s is disabled", providerID)
	}
	id, err := s.oidc.Exchange(ctx, p, code, verifier, nonce)
	if err != nil {
		s.log.Warn("oidc callback rejected", "provider", providerID, "err", err)
		s.security(ctx, "SIGN_IN_FAILED", "provider:"+providerID, providerID, providerID,
			map[string]any{"method": "oidc", "provider": providerID, "reason": err.Error()})
		return "", redirect, domain.Errorf(domain.CodeUnauthenticated, "sign-in failed: %v", err)
	}
	if id.GroupsOverage {
		s.log.Warn("entra groups overage: user is in too many groups for the token; group sync skipped",
			"provider", providerID, "email", id.Email)
	}

	var userID string
	err = s.store.InTx(ctx, func(r *postgres.Repo) error {
		linkEmail := id.Email
		if !id.LinkByEmail {
			linkEmail = "" // matches no account
		}
		u, linked, err := r.FindFederatedUser(ctx, p.ID, id.Subject, linkEmail)
		if err != nil {
			return err
		}
		subject := id.Subject
		if u == nil {
			if !p.AutoProvision {
				return domain.Errorf(domain.CodePermissionDenied, "no account exists for %s; ask an administrator to add you", id.Email)
			}
			userID, err = r.CreateUser(ctx, &domain.User{Provider: p.ID, Email: id.Email, DisplayName: id.Name, ExternalSubject: &subject}, nil)
			if domain.IsCode(err, domain.CodeDuplicate) {
				return domain.Errorf(domain.CodePermissionDenied, "an account for %s exists but is not linked to this identity; ask an administrator to link it", id.Email)
			}
			if err != nil {
				return err
			}
		} else {
			if u.Disabled {
				return domain.Errorf(domain.CodePermissionDenied, "your account is disabled")
			}
			userID = u.ID
			u.Email = id.Email
			if id.Name != "" {
				u.DisplayName = id.Name
			}
			if !linked {
				u.ExternalSubject = &subject
			}
			if err := r.UpdateUser(ctx, u); err != nil {
				return err
			}
		}
		if !id.GroupsOverage {
			return r.SyncIdPMemberships(ctx, userID, p.ID, id.Groups)
		}
		return nil
	})
	if err != nil {
		s.security(ctx, "SIGN_IN_FAILED", id.Email, id.Email, id.Email,
			map[string]any{"method": "oidc", "provider": providerID, "reason": errText(err)})
		return "", redirect, err
	}
	token, _, err = s.openSession(ctx, userID, SessionTTL)
	if err == nil {
		s.security(ctx, "SIGN_IN", id.Email, userID, id.Email,
			map[string]any{"method": "oidc", "provider": providerID, "groups": id.Groups})
	}
	s.log.Info("federated sign-in", "provider", providerID, "user_id", userID, "groups", len(id.Groups))
	return token, redirect, err
}

// SafeRedirect keeps post-login redirects on this site.
func SafeRedirect(r string) string {
	if r == "" || !strings.HasPrefix(r, "/") || strings.HasPrefix(r, "//") || strings.HasPrefix(r, "/\\") {
		return "/"
	}
	if u, err := url.Parse(r); err != nil || u.Host != "" || u.Scheme != "" {
		return "/"
	}
	return r
}
