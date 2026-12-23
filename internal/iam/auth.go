package iam

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"time"

	"github.com/Nevana/cloudipam/internal/auth"
	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

// ─── Authentication ─────────────────────────────────────────────────────────

// Authenticate resolves a session or API token to a principal; (nil, nil)
// for unknown, expired or revoked tokens and disabled users.
func (s *Service) Authenticate(ctx context.Context, token string) (*domain.Principal, error) {
	r := s.store.Read()
	sess, err := r.SessionByHash(ctx, auth.HashToken(token))
	if err != nil || sess == nil {
		return nil, err
	}
	u, err := r.GetUser(ctx, sess.UserID, false)
	if err != nil {
		if domain.IsCode(err, domain.CodeNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if u.Disabled {
		return nil, nil
	}
	groups, err := r.GroupIDsForUser(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	if sess.LastUsed == nil || time.Since(*sess.LastUsed) > time.Minute {
		_ = r.TouchSession(ctx, sess.ID)
	}
	email := u.Email
	if u.IsServiceAccount {
		email = "serviceAccount:" + u.DisplayName // the audit actor
	}
	demo := s.demoUser != "" && u.ID == s.demoUser
	p := &domain.Principal{
		UserID: u.ID, Email: email, DisplayName: u.DisplayName, Provider: u.Provider, Demo: demo,
		SuperAdmin: u.IsSuperAdmin && !demo, GroupIDs: groups, SessionID: sess.ID, ViaToken: sess.Kind == "api_token",
	}
	if u.Provider == "local" && u.IsSuperAdmin && !p.ViaToken && !u.MFAEnabled {
		if p.MFASetupRequired, err = r.RequireMFAForLocalAdmins(ctx); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// reserveAttempt counts one password check against key and fails with
// TOO_MANY_REQUESTS once loginMaxFailures are used up inside loginWindow.
func (s *Service) reserveAttempt(ctx context.Context, key []byte) error {
	return s.reserve(ctx, key, loginMaxFailures, "too many failed sign-ins")
}

func (s *Service) reserve(ctx context.Context, key []byte, limit int, reason string) error {
	var ok bool
	var oldest time.Time
	if err := s.store.InTx(ctx, func(r *postgres.Repo) (err error) {
		ok, oldest, err = r.ReserveLoginAttempt(ctx, key, loginWindow, limit)
		return
	}); err != nil {
		return err
	}
	if !ok {
		return domain.Errorf(domain.CodeTooManyRequests, "%s; try again in %s",
			reason, time.Until(oldest.Add(loginWindow)).Round(time.Second))
	}
	return nil
}

var errBadCredentials = domain.Errorf(domain.CodeUnauthenticated, "invalid email or password")

// LoginResult is a session, or, for a user with two-factor sign-in, a challenge
// to answer at LoginMFA.
type LoginResult struct {
	Token     string
	User      *domain.User
	Challenge string
	Demo      bool
}

const mfaChallengeTTL = 5 * time.Minute

// throttleKey is keyed on the email alone unless the client IP is trustworthy
// (see IPAM_TRUSTED_PROXIES): behind a proxy every client shares one address.
func throttleKey(email, clientIP string, perIP bool) []byte {
	id := email
	if perIP {
		id += "|" + clientIP
	}
	sum := sha256.Sum256([]byte(id))
	return sum[:]
}

// Login checks a local password and opens a session, or issues an MFA challenge.
func (s *Service) Login(ctx context.Context, in domain.LoginRequest, clientIP string, perIP bool) (*LoginResult, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	key := throttleKey(email, clientIP, perIP)
	r := s.store.Read()
	local, err := r.GetProvider(ctx, "local", false)
	if err != nil {
		return nil, err
	}
	if !local.Enabled {
		return nil, domain.Errorf(domain.CodePermissionDenied, "local sign-in is disabled")
	}
	// The attempt is counted before the password is checked and cleared on success.
	if err := s.reserveAttempt(ctx, key); err != nil {
		return nil, err
	}
	id, hash, disabled, err := r.LocalCredentials(ctx, email)
	if err != nil {
		return nil, err
	}
	if !auth.VerifyPassword(hash, in.Password) || id == "" || disabled {
		reason := "bad_password"
		if id == "" {
			reason, id = "unknown_user", email
		} else if disabled {
			reason = "disabled"
		}
		s.security(ctx, "SIGN_IN_FAILED", email, id, email, map[string]any{"method": "local", "reason": reason, "ip": clientIP})
		return nil, errBadCredentials
	}
	mfa, err := r.GetMFA(ctx, id)
	if err != nil {
		return nil, err
	}
	if mfa != nil && mfa.Confirmed {
		// The throttle stays: guessing codes costs attempts until the code is right.
		token, h, err := auth.NewToken("ipam_m_")
		if err != nil {
			return nil, err
		}
		if err := r.CreateMFAChallenge(ctx, h, id, time.Now().Add(mfaChallengeTTL)); err != nil {
			return nil, err
		}
		return &LoginResult{Challenge: token}, nil
	}
	return s.finishLogin(ctx, id, key, in.Remember, clientIP)
}

func (s *Service) finishLogin(ctx context.Context, userID string, key []byte, remember bool, clientIP string) (*LoginResult, error) {
	if err := s.store.Read().ClearLoginFailures(ctx, key); err != nil {
		s.log.Warn("clear login failures", "err", err)
	}
	ttl := SessionTTL
	if remember {
		ttl = RememberTTL
	}
	token, u, err := s.openSession(ctx, userID, ttl)
	if err != nil {
		return nil, err
	}
	s.security(ctx, "SIGN_IN", u.Email, u.ID, u.Email, map[string]any{"method": "local", "ip": clientIP})
	return &LoginResult{Token: token, User: u}, nil
}

func (s *Service) openSession(ctx context.Context, userID string, ttl time.Duration) (string, *domain.User, error) {
	token, hash, err := auth.NewToken("ipam_s_")
	if err != nil {
		return "", nil, err
	}
	var u *domain.User
	err = s.store.InTx(ctx, func(r *postgres.Repo) error {
		if _, err := r.CreateSession(ctx, userID, "session", nil, "", hash, time.Now().Add(ttl)); err != nil {
			return err
		}
		if err := r.TouchLogin(ctx, userID); err != nil {
			return err
		}
		u, err = r.GetUser(ctx, userID, false)
		return err
	})
	return token, u, err
}

// Logout revokes the session (or token) used for this request.
func (s *Service) Logout(ctx context.Context) error {
	p, err := principal(ctx)
	if err != nil {
		return err
	}
	if err := s.store.Read().RevokeSession(ctx, p.SessionID); err != nil {
		return err
	}
	s.security(ctx, "SIGN_OUT", p.Email, p.UserID, p.Email, map[string]any{"via_token": p.ViaToken})
	return nil
}

func (s *Service) Me(ctx context.Context) (*domain.Me, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	u, err := s.store.Read().GetUser(ctx, p.UserID, false)
	if err != nil {
		return nil, err
	}
	method := "session"
	if p.ViaToken {
		method = "api_token"
	}
	a, err := s.Access(ctx)
	if err != nil {
		return nil, err
	}
	return &domain.Me{User: u, AuthMethod: method, MFASetupRequired: p.MFASetupRequired,
		CanSilenceAlerts: !p.Demo && a.HoldsAnywhere(domain.PermAlertsSilence), Demo: p.Demo}, nil
}

// Dashboard returns the caller's saved layout (nil: the default applies) and
// the deployment's default (nil: the UI's built-in layout).
func (s *Service) Dashboard(ctx context.Context) (layout, def []domain.DashboardPanel, err error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, nil, err
	}
	r := s.store.Read()
	st, err := r.GetSettings(ctx, false)
	if err != nil {
		return nil, nil, err
	}
	raw, err := r.GetDashboard(ctx, p.UserID)
	if err != nil || raw == nil {
		return nil, st.DashboardDefaultLayout, err
	}
	if err := json.Unmarshal(raw, &layout); err != nil || domain.CheckDashboard(layout) != "" {
		layout = nil // a layout saved by an earlier version (sixtieths, pixel heights): the default applies
	}
	return layout, st.DashboardDefaultLayout, nil
}

// SetDashboard saves the caller's layout; nil or empty restores the default.
func (s *Service) SetDashboard(ctx context.Context, l []domain.DashboardPanel) error {
	p, err := principal(ctx)
	if err != nil {
		return err
	}
	var raw []byte
	if len(l) > 0 {
		if msg := domain.CheckDashboard(l); msg != "" {
			return fieldErr("layout", msg)
		}
		if raw, err = json.Marshal(l); err != nil {
			return err
		}
	}
	return s.store.Read().SetDashboard(ctx, p.UserID, raw)
}

func (s *Service) ChangePassword(ctx context.Context, in domain.PasswordChange) error {
	p, err := principal(ctx)
	if err != nil {
		return err
	}
	if p.Provider != "local" {
		return domain.Errorf(domain.CodeValidation, "password is managed by your identity provider")
	}
	sum := sha256.Sum256([]byte("password|" + p.UserID))
	if err := s.reserveAttempt(ctx, sum[:]); err != nil {
		return err
	}
	_, hash, _, err := s.store.Read().LocalCredentials(ctx, p.Email)
	if err != nil {
		return err
	}
	if !auth.VerifyPassword(hash, in.Current) {
		return domain.Errorf(domain.CodeUnauthenticated, "current password is wrong")
	}
	if err := s.store.Read().ClearLoginFailures(ctx, sum[:]); err != nil {
		s.log.Warn("clear login failures", "err", err)
	}
	if err := auth.ValidatePassword(in.New); err != nil {
		return fieldErr("new_password", err.Error())
	}
	newHash, err := auth.HashPassword(in.New)
	if err != nil {
		return err
	}
	// A changed password must also end a stolen session; keep the caller's own.
	return s.store.InTx(ctx, func(r *postgres.Repo) error {
		if err := r.SetPassword(ctx, p.UserID, newHash); err != nil {
			return err
		}
		return r.RevokeOtherSessions(ctx, p.UserID, p.SessionID)
	})
}

// ─── API tokens ─────────────────────────────────────────────────────────────

func (s *Service) ListTokens(ctx context.Context) ([]*domain.APIToken, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	return s.store.Read().ListTokens(ctx, p.UserID, tokenScope(p))
}

func (s *Service) CreateToken(ctx context.Context, in domain.TokenCreate) (*domain.APIToken, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if p.ViaToken { // a leaked token must not mint tokens that outlive its revocation
		return nil, domain.Errorf(domain.CodePermissionDenied, "API tokens cannot create API tokens; sign in to create one")
	}
	return s.newToken(ctx, p.UserID, "", in)
}

// newToken creates an API token for owner. For a service account (ownerName
// set) the audit event names the acting admin and the account.
func (s *Service) newToken(ctx context.Context, owner, ownerName string, in domain.TokenCreate) (*domain.APIToken, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	var f domain.FieldErrors
	if f.Required("name", in.Name) {
		f.MaxLen("name", in.Name, 128)
	}
	if in.ExpiresInDays == 0 {
		in.ExpiresInDays = defaultTokenTTL
	}
	f.Range("expires_in_days", in.ExpiresInDays, 1, maxTokenTTL)
	if p.Demo {
		in.ExpiresInDays = min(in.ExpiresInDays, demoTokenMaxDays)
	}
	if err := f.Err(); err != nil {
		return nil, err
	}
	token, hash, err := auth.NewToken("ipam_t_")
	if err != nil {
		return nil, err
	}
	expires := time.Now().Add(time.Duration(in.ExpiresInDays) * 24 * time.Hour)
	id, err := s.store.Read().CreateSession(ctx, owner, "api_token", &in.Name, p.SessionID, hash, expires)
	if err != nil {
		return nil, err
	}
	detail := map[string]any{"token_id": id, "name": in.Name, "expires_at": expires}
	if ownerName != "" {
		detail["service_account"] = ownerName
	}
	s.security(ctx, "TOKEN_CREATED", p.Email, p.UserID, p.Email, detail)
	return &domain.APIToken{ID: id, Name: in.Name, CreatedAt: time.Now(), ExpiresAt: expires, Token: token}, nil
}

func (s *Service) RevokeToken(ctx context.Context, id string) error {
	p, err := principal(ctx)
	if err != nil {
		return err
	}
	if err := s.store.Read().RevokeToken(ctx, p.UserID, id, tokenScope(p)); err != nil {
		return err
	}
	s.security(ctx, "TOKEN_REVOKED", p.Email, p.UserID, p.Email, map[string]any{"token_id": id})
	return nil
}

func errText(err error) string {
	if e, ok := domain.AsError(err); ok {
		return e.Detail
	}
	return err.Error()
}
