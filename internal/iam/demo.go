package iam

import (
	"context"
	"crypto/sha256"
	"errors"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
	"github.com/Nevana/cloudipam/internal/reqctx"
)

// Demo mode (IPAM_DEMO) lets anyone look at this server without a password:
// every visitor gets a session of one shared account that holds the viewer
// role. The HTTP layer refuses its writes, whatever else is bound to it.

// demoEmail is the shared account. The reserved domain keeps it apart from real users.
const demoEmail = "demo@cloudipam.invalid"

const (
	demoRole         = "roles/ipam.viewer"
	demoMaxSignIns   = 60 // per client address inside loginWindow
	demoTokenMaxDays = 1
)

// ManageDemo creates or re-enables the demo account at startup. With demo mode
// off it disables an account left from before, which ends its sessions and tokens.
func (s *Service) ManageDemo(ctx context.Context, on bool) error {
	ctx = reqctx.WithActor(ctx, "system:deployment")
	return s.store.InTx(ctx, func(r *postgres.Repo) error {
		if err := r.LockManagedIAM(ctx); err != nil {
			return err
		}
		id, _, _, err := r.LocalCredentials(ctx, demoEmail)
		if err != nil {
			return err
		}
		if id == "" {
			if !on {
				return nil
			}
			if id, err = r.CreateUser(ctx, &domain.User{Provider: "local", Email: demoEmail, DisplayName: "Demo visitor"}, nil); err != nil {
				return err
			}
		}
		u, err := r.GetUser(ctx, id, true)
		if err != nil {
			return err
		}
		if on && u.IsSuperAdmin {
			return errors.New("IPAM_DEMO: " + demoEmail + " is a super admin; remove that first")
		}
		if u.Disabled == on {
			u.Disabled = !on
			if err := r.UpdateUser(ctx, u); err != nil {
				return err
			}
		}
		if !on {
			return r.RevokeUserSessions(ctx, id)
		}
		if err := r.SyncRootRoles(ctx, "user_id", id, []string{demoRole}); err != nil {
			return err
		}
		s.demoUser = id
		return nil
	})
}

// DemoLogin opens a session of the demo account. There is no password to
// guess, so no one can lock the others out; the limit counts per address.
func (s *Service) DemoLogin(ctx context.Context, clientIP string) (*LoginResult, error) {
	if s.demoUser == "" {
		return nil, domain.Errorf(domain.CodeNotFound, "this server has no demo")
	}
	key := sha256.Sum256([]byte("demo|" + clientIP))
	if err := s.reserve(ctx, key[:], demoMaxSignIns, "too many demo sign-ins from this address"); err != nil {
		return nil, err
	}
	u, err := s.store.Read().GetUser(ctx, s.demoUser, false)
	if err != nil {
		return nil, err
	}
	if u.Disabled {
		return nil, domain.Errorf(domain.CodePermissionDenied, "the demo is closed")
	}
	token, u, err := s.openSession(ctx, u.ID, SessionTTL)
	if err != nil {
		return nil, err
	}
	// Without the address: visitors of a public demo are strangers.
	s.security(ctx, "SIGN_IN", u.Email, u.ID, u.Email, map[string]any{"method": "demo"})
	return &LoginResult{Token: token, User: u, Demo: true}, nil
}

// tokenScope limits a demo visitor to the tokens of their own session; "" is no limit.
func tokenScope(p *domain.Principal) string {
	if p.Demo {
		return p.SessionID
	}
	return ""
}
