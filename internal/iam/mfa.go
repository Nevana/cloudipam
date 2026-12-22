package iam

import (
	"context"
	"strings"
	"time"

	"github.com/Nevana/cloudIPAM/internal/auth"
	"github.com/Nevana/cloudIPAM/internal/domain"
	"github.com/Nevana/cloudIPAM/internal/repository/postgres"
)

var errBadCode = domain.Errorf(domain.CodeUnauthenticated, "invalid code")

const recoveryCodeCount = 10

// localSession is the caller as someone who may manage their own authenticator:
// a local account signed in with a password, not an API token.
func localSession(ctx context.Context) (*domain.Principal, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if p.ViaToken || p.Provider != "local" {
		return nil, domain.Errorf(domain.CodePermissionDenied, "two-factor sign-in is for local accounts signed in with a password; federated accounts use their identity provider")
	}
	return p, nil
}

func (s *Service) requireMFAKey() error {
	if s.mfaKey == nil {
		return domain.Errorf(domain.CodeValidation, "two-factor sign-in is off: the server has no IPAM_MFA_KEY")
	}
	return nil
}

// MFAStatus tells the caller whether two-factor sign-in is on for them.
func (s *Service) MFAStatus(ctx context.Context) (*domain.MFAStatus, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	r := s.store.Read()
	m, err := r.GetMFA(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	st := &domain.MFAStatus{Available: s.mfaKey != nil, Enabled: m != nil && m.Confirmed}
	if st.Enabled {
		if st.RecoveryCodesLeft, err = r.RecoveryCodesLeft(ctx, p.UserID); err != nil {
			return nil, err
		}
	}
	return st, nil
}

// BeginTOTP creates a secret for the caller's authenticator app. It is not
// active until ConfirmTOTP gets a code from the app.
func (s *Service) BeginTOTP(ctx context.Context) (*domain.TOTPSetup, error) {
	p, err := localSession(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.requireMFAKey(); err != nil {
		return nil, err
	}
	secret := auth.NewTOTPSecret()
	sealed, err := auth.SealSecret(s.mfaKey, secret)
	if err != nil {
		return nil, err
	}
	ok, err := s.store.Read().StartMFA(ctx, p.UserID, sealed)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, domain.Errorf(domain.CodeDuplicate, "two-factor sign-in is already on; ask a super admin to reset it first")
	}
	return &domain.TOTPSetup{Secret: auth.TOTPSecretText(secret), URI: auth.TOTPURI("Cloud IPAM", p.Email, secret)}, nil
}

// ConfirmTOTP turns two-factor sign-in on once the app shows a valid code, and
// returns the recovery codes, which are never shown again.
func (s *Service) ConfirmTOTP(ctx context.Context, code string) ([]string, error) {
	p, err := localSession(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.requireMFAKey(); err != nil {
		return nil, err
	}
	r := s.store.Read()
	m, err := r.GetMFA(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	if m == nil || m.Confirmed {
		return nil, domain.Errorf(domain.CodeValidation, "start the setup first")
	}
	secret, err := auth.OpenSecret(s.mfaKey, m.SecretEnc)
	if err != nil {
		return nil, err
	}
	step, ok := auth.VerifyTOTP(secret, code, time.Now(), m.LastStep)
	if !ok {
		return nil, domain.Errorf(domain.CodeValidation, "that code does not match; check the time on your device and try the next one")
	}
	codes, hashes := auth.NewRecoveryCodes(recoveryCodeCount)
	if err := s.store.InTx(ctx, func(tx *postgres.Repo) error { return tx.ConfirmMFA(ctx, p.UserID, step, hashes) }); err != nil {
		return nil, err
	}
	s.security(ctx, "MFA_ENABLED", p.Email, p.UserID, p.Email, map[string]any{})
	return codes, nil
}

// ResetMFA removes a user's two-factor sign-in (a super admin, for a lost device).
func (s *Service) ResetMFA(ctx context.Context, userID string) error {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return err
	}
	p, _ := principal(ctx)
	r := s.store.Read()
	u, err := r.GetUser(ctx, userID, false)
	if err != nil {
		return err
	}
	var removed bool
	if err := s.store.InTx(ctx, func(tx *postgres.Repo) (err error) {
		removed, err = tx.DeleteMFA(ctx, userID)
		return err
	}); err != nil {
		return err
	}
	if !removed {
		return domain.NotFound("mfa", userID)
	}
	s.security(ctx, "MFA_RESET", p.Email, u.ID, u.Email, map[string]any{"by": p.Email})
	return nil
}

// LoginMFA answers a challenge from Login with an authenticator code or a recovery code.
func (s *Service) LoginMFA(ctx context.Context, in domain.MFALoginRequest, clientIP string, perIP bool) (*LoginResult, error) {
	if err := s.requireMFAKey(); err != nil {
		return nil, err
	}
	r := s.store.Read()
	h := auth.HashToken(in.Challenge)
	userID, err := r.MFAChallengeUser(ctx, h)
	if err != nil {
		return nil, err
	}
	if userID == "" {
		return nil, domain.Errorf(domain.CodeUnauthenticated, "the sign-in expired; enter your password again")
	}
	u, err := r.GetUser(ctx, userID, false)
	if err != nil {
		return nil, err
	}
	key := throttleKey(strings.ToLower(u.Email), clientIP, perIP)
	if err := s.reserveAttempt(ctx, key); err != nil {
		return nil, err
	}
	fail := func() (*LoginResult, error) {
		s.security(ctx, "SIGN_IN_FAILED", u.Email, u.ID, u.Email, map[string]any{"method": "local", "reason": "bad_mfa", "ip": clientIP})
		return nil, errBadCode
	}
	if u.Disabled {
		return fail()
	}
	m, err := r.GetMFA(ctx, userID)
	if err != nil {
		return nil, err
	}
	if m == nil || !m.Confirmed {
		return fail()
	}
	code := strings.TrimSpace(in.Code)
	ok := false
	if len(strings.ReplaceAll(code, " ", "")) == 6 {
		secret, err := auth.OpenSecret(s.mfaKey, m.SecretEnc)
		if err != nil {
			return nil, err
		}
		if step, good := auth.VerifyTOTP(secret, code, time.Now(), m.LastStep); good {
			if ok, err = r.AdvanceMFAStep(ctx, userID, step); err != nil {
				return nil, err
			}
		}
	} else if ok, err = r.UseRecoveryCode(ctx, userID, auth.HashRecoveryCode(code)); err != nil {
		return nil, err
	}
	if !ok {
		return fail()
	}
	// The challenge is single use: a second request with it loses the race here.
	if id, err := r.TakeMFAChallenge(ctx, h); err != nil {
		return nil, err
	} else if id == "" {
		return fail()
	}
	return s.finishLogin(ctx, userID, key, in.Remember, clientIP)
}
