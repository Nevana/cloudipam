package iam

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/Nevana/cloudipam/internal/auth"
	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/mail"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
	"github.com/Nevana/cloudipam/internal/reqctx"
)

const (
	resetTTL         = time.Hour
	resetMaxPerEmail = 3 // inside loginWindow
	resetMaxPerIP    = 30
)

// resetReady fails unless this server resets local passwords by mail.
func (s *Service) resetReady(ctx context.Context) error {
	if s.mailer == nil {
		return domain.Errorf(domain.CodeNotFound, "this server does not reset passwords by mail")
	}
	local, err := s.store.Read().GetProvider(ctx, "local", false)
	if err == nil && !local.Enabled {
		err = domain.Errorf(domain.CodePermissionDenied, "local sign-in is disabled")
	}
	return err
}

// RequestPasswordReset mails a reset link to a local user. The caller learns
// nothing about the account: the limits count unknown emails too, and the
// lookup and the mail happen after the answer, so its timing says nothing.
func (s *Service) RequestPasswordReset(ctx context.Context, in domain.PasswordResetRequest, clientIP string) error {
	if err := s.resetReady(ctx); err != nil {
		return err
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if email == "" || len(email) > 254 {
		return fieldErr("email", "must be an email address")
	}
	ipKey, emailKey := sha256.Sum256([]byte("reset-ip|"+clientIP)), sha256.Sum256([]byte("reset|"+email))
	if err := s.reserve(ctx, ipKey[:], resetMaxPerIP, "too many password resets from this address"); err != nil {
		return err
	}
	if err := s.reserve(ctx, emailKey[:], resetMaxPerEmail, "too many password resets for this email"); err != nil {
		return err
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if err := s.sendReset(ctx, email); err != nil {
			s.log.Error("password reset mail", "err", err)
		}
	}()
	return nil
}

func (s *Service) sendReset(ctx context.Context, email string) error {
	r := s.store.Read()
	id, _, disabled, err := r.LocalCredentials(ctx, email)
	if err != nil || id == "" || disabled || id == s.demoUser {
		return err
	}
	u, err := r.GetUser(ctx, id, false)
	if err != nil {
		return err
	}
	token, hash, err := auth.NewToken("ipam_r_")
	if err != nil {
		return err
	}
	if err := r.CreatePasswordReset(ctx, hash, id, u.Email, time.Now().Add(resetTTL)); err != nil {
		return err
	}
	// The token sits in the fragment, which browsers send to no server, so it
	// reaches no access log. The host is the configured one, never the request's.
	_, err = s.mailer.Send(ctx, mail.Message{To: []string{u.Email}, Subject: "Reset your cloudipam password", Text: fmt.Sprintf(
		"Someone asked to reset the cloudipam password of %s.\n\n"+
			"Set a new password within one hour:\n%s/#reset=%s\n\n"+
			"This signs you out everywhere and revokes your API tokens.\n"+
			"If it was not you, ignore this mail: your password stays the same.\n", u.Email, s.publicURL, token)})
	if err == nil {
		s.log.Info("password reset mail sent", "user_id", id)
	}
	return err
}

// ConfirmPasswordReset sets the password for a mailed reset or invitation token and ends the
// user's sessions and API tokens. It signs nobody in, so two-factor still applies.
func (s *Service) ConfirmPasswordReset(ctx context.Context, in domain.PasswordResetConfirm, clientIP string, perIP bool) error {
	if err := s.resetReady(ctx); err != nil {
		return err
	}
	if err := auth.ValidatePassword(in.New); err != nil { // before the token is used up
		return fieldErr("new_password", err.Error())
	}
	var id, email string
	var invited bool
	if err := s.store.InTx(reqctx.WithActor(ctx, "system:password-reset"), func(r *postgres.Repo) (err error) {
		if id, email, invited, err = r.TakePasswordReset(ctx, auth.HashToken(in.Token)); err != nil {
			return err
		}
		if id == "" {
			return domain.Errorf(domain.CodeUnauthenticated, "this link is invalid, expired or used; ask for a new one")
		}
		hash, err := auth.HashPassword(in.New)
		if err != nil {
			return err
		}
		if err := r.SetPassword(ctx, id, hash); err != nil {
			return err
		}
		return r.RevokeUserSessions(ctx, id)
	}); err != nil {
		return err
	}
	if err := s.store.Read().ClearLoginFailures(ctx, throttleKey(strings.ToLower(email), clientIP, perIP)); err != nil {
		s.log.Warn("clear login failures", "err", err)
	}
	detail := map[string]any{"ip": clientIP}
	if invited {
		detail["invitation"] = true
	}
	s.security(ctx, "PASSWORD_RESET", email, id, email, detail)
	return nil
}
