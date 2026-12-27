package iam

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Nevana/cloudipam/internal/auth"
	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/mail"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
	"github.com/Nevana/cloudipam/internal/reqctx"
)

const (
	SessionTTL      = 12 * time.Hour
	RememberTTL     = 30 * 24 * time.Hour // "remember me" at sign-in
	defaultTokenTTL = 90
	maxTokenTTL     = 365
)

type Service struct {
	store     *postgres.Store
	oidc      *auth.OIDC
	log       *slog.Logger
	mfaKey    []byte       // IPAM_MFA_KEY; nil turns enrollment off
	mailer    *mail.Mailer // IPAM_SMTP_*; nil turns password reset and invitations by mail off
	publicURL string
	managed   managed // IPAM_MANAGED_IAM; set once at startup
	demoUser  string  // id of the shared demo account (IPAM_DEMO); "": demo mode is off
}

// SetMFAKey enables TOTP enrollment with the key that seals the secrets.
func (s *Service) SetMFAKey(key []byte) { s.mfaKey = key }

// SetMailer enables password reset and invitations by mail.
func (s *Service) SetMailer(m *mail.Mailer) { s.mailer = m }

// Failed local sign-ins allowed per email and client IP inside the window,
// counted in the database so every replica shares them.
const (
	loginMaxFailures = 10
	loginWindow      = 10 * time.Minute
)

// maxOIDCStates caps pending sign-in requests; the login route is public.
const maxOIDCStates = 10000

func New(store *postgres.Store, log *slog.Logger, publicURL string) *Service {
	return &Service{
		store:     store,
		oidc:      auth.NewOIDC(publicURL),
		log:       log,
		publicURL: strings.TrimRight(publicURL, "/"),
	}
}

// ─── Authorization ──────────────────────────────────────────────────────────

func principal(ctx context.Context) (*domain.Principal, error) {
	p := reqctx.Principal(ctx)
	if p == nil {
		return nil, domain.Errorf(domain.CodeUnauthenticated, "sign in or send an API token")
	}
	return p, nil
}

// Access returns the caller's resolved bindings, loaded once per request.
func (s *Service) Access(ctx context.Context) (*Access, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if p.SuperAdmin {
		return NewAccess(true, nil), nil
	}
	return reqctx.Memo(ctx, "iam.access", func() (*Access, error) {
		rows, err := s.store.Read().BindingsForPrincipal(ctx, p.UserID, p.GroupIDs)
		if err != nil {
			return nil, err
		}
		return NewAccess(false, rows), nil
	})
}

// PathOf resolves a node's ancestry.
func (s *Service) PathOf(ctx context.Context, level domain.Level, id string) (domain.NodePath, error) {
	return s.store.Read().PathOf(ctx, level, id)
}

// Require fails unless the caller has perm on the node. For non-admins a
// missing node is reported as PERMISSION_DENIED too, so existence never leaks.
func (s *Service) Require(ctx context.Context, perm domain.Permission, level domain.Level, id string) error {
	a, err := s.Access(ctx)
	if err != nil {
		return err
	}
	if a.SuperAdmin() {
		return nil
	}
	path, err := s.PathOf(ctx, level, id)
	if err != nil {
		if domain.IsCode(err, domain.CodeNotFound) {
			return denied(perm, level, id)
		}
		return err
	}
	if !a.Has(perm, level, path) {
		return denied(perm, level, id)
	}
	return nil
}

// RequirePath is Require for a node given by its path. The import uses it
// for nodes it created earlier in its own transaction, which PathOf (reading
// outside that transaction) cannot see yet.
func (s *Service) RequirePath(ctx context.Context, perm domain.Permission, level domain.Level, path domain.NodePath) error {
	a, err := s.Access(ctx)
	if err != nil {
		return err
	}
	if !a.Has(perm, level, path) {
		return denied(perm, level, path.At(level))
	}
	return nil
}

func denied(perm domain.Permission, level domain.Level, id string) error {
	where := string(level)
	if id != "" {
		where += " " + id
	}
	return domain.Errorf(domain.CodePermissionDenied, "permission %s denied on %s (or it does not exist)", perm, where)
}

// AuditScope is the part of the history the caller may read.
func (s *Service) AuditScope(ctx context.Context) (domain.AuditScope, error) {
	a, err := s.Access(ctx)
	if err != nil {
		return domain.AuditScope{}, err
	}
	return a.AuditScope(), nil
}

// security records a sign-in/out or token event; failures are only logged,
// they never block the user.
func (s *Service) security(ctx context.Context, op, actor, userKey, name string, detail map[string]any) {
	if err := s.store.Read().InsertSecurityEvent(ctx, op, actor, userKey, name, detail); err != nil {
		s.log.Warn("audit security event", "op", op, "err", err)
	}
}

func (s *Service) RequireSuperAdmin(ctx context.Context) error {
	p, err := principal(ctx)
	if err != nil {
		return err
	}
	if !p.SuperAdmin {
		return domain.Errorf(domain.CodePermissionDenied, "only super admins can do this")
	}
	return nil
}

// TestPermissions returns which of the requested permissions the caller holds.
func (s *Service) TestPermissions(ctx context.Context, req domain.TestPermissionsRequest) (*domain.TestPermissionsResult, error) {
	if err := validResource(req.Resource); err != nil {
		return nil, err
	}
	a, err := s.Access(ctx)
	if err != nil {
		return nil, err
	}
	res := &domain.TestPermissionsResult{Resource: req.Resource, SuperAdmin: a.SuperAdmin()}
	path, err := s.PathOf(ctx, req.Resource.Kind, req.Resource.ID)
	if err != nil {
		if domain.IsCode(err, domain.CodeNotFound) && !a.SuperAdmin() {
			res.Permissions = []domain.Permission{}
			return res, nil
		}
		return nil, err
	}
	res.Permissions = a.Granted(req.Resource.Kind, path, req.Permissions)
	return res, nil
}

func validResource(r domain.ResourceRef) error {
	if r.Kind != domain.LevelRoot && r.Kind != domain.LevelSecondaryRange && !domain.BindableLevels[r.Kind] {
		return fieldErr("resource.kind", "must be one of root, org, block, stage, subnetwork, secondary_range")
	}
	if r.Kind == domain.LevelRoot {
		if r.ID != "" {
			return fieldErr("resource.id", "must be empty for the root")
		}
		return nil
	}
	if !domain.IsUUID(r.ID) {
		return fieldErr("resource.id", "must be a UUID")
	}
	return nil
}

func fieldErr(field, msg string) error {
	return (&domain.FieldErrors{{Field: field, Code: domain.CodeValidation, Message: msg}}).Err()
}

// ─── Bootstrap ──────────────────────────────────────────────────────────────

// Bootstrap guarantees an active super admin. If none exists it promotes (or
// creates) the local user with the given email. A missing password is
// generated and logged once; change it after the first sign-in.
func (s *Service) Bootstrap(ctx context.Context, email, password string) error {
	r := s.store.Read()
	n, err := r.ActiveSuperAdmins(ctx)
	if err != nil || n > 0 {
		return err
	}
	generated := false
	if password == "" {
		password, generated = auth.RandomString(18), true
	}
	if err := auth.ValidatePasswordLength(password); err != nil {
		return fmt.Errorf("IPAM_BOOTSTRAP_ADMIN_PASSWORD %v", err)
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	ctx = reqctx.WithActor(ctx, "system:bootstrap")
	err = s.store.InTx(ctx, func(r *postgres.Repo) error {
		id, _, _, err := r.LocalCredentials(ctx, email)
		if err != nil {
			return err
		}
		if id == "" {
			_, err = r.CreateUser(ctx, &domain.User{Provider: "local", Email: email, DisplayName: "Super admin", IsSuperAdmin: true}, &hash)
			return err
		}
		u, err := r.GetUser(ctx, id, true)
		if err != nil {
			return err
		}
		u.IsSuperAdmin, u.Disabled = true, false
		if err := r.UpdateUser(ctx, u); err != nil {
			return err
		}
		return r.SetPassword(ctx, id, hash)
	})
	if err != nil {
		return err
	}
	if generated {
		s.log.Warn("no super admin existed; created one with a generated password. Sign in and change it now.",
			"email", email, "password", password)
	} else {
		s.log.Warn("no super admin existed; bootstrapped one from IPAM_BOOTSTRAP_ADMIN_*", "email", email)
	}
	return nil
}

// Housekeeping purges expired sessions and OIDC states.
func (s *Service) Housekeeping(ctx context.Context) {
	if err := s.store.Read().PurgeExpired(ctx); err != nil {
		s.log.Warn("purge expired sessions", "err", err)
	}
}
