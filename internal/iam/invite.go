package iam

import (
	"context"
	"fmt"
	"net/mail"
	"time"

	"github.com/Nevana/cloudipam/internal/auth"
	"github.com/Nevana/cloudipam/internal/domain"
	ipammail "github.com/Nevana/cloudipam/internal/mail"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

// inviteReady fails unless this server can invite local users by mail.
func (s *Service) inviteReady(ctx context.Context) error {
	if s.mailer == nil {
		return fieldErr("invite", "this server sends no mail (IPAM_SMTP_HOST is not set); set a password instead")
	}
	local, err := s.store.Read().GetProvider(ctx, "local", false)
	if err == nil && !local.Enabled {
		err = fieldErr("invite", "local sign-in is disabled")
	}
	return err
}

// InviteUser mails a new link to a local user who has no password yet. Links
// mailed before stop working.
func (s *Service) InviteUser(ctx context.Context, id string) (*domain.User, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if err := s.inviteReady(ctx); err != nil {
		return nil, err
	}
	if err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		u, err := r.GetUser(ctx, id, true)
		if err != nil {
			return err
		}
		switch {
		case u.IsServiceAccount || u.Provider != "local" || u.Email == demoEmail:
			return fieldErr("invite", "only local users can be invited")
		case u.HasPassword:
			return fieldErr("invite", "this user already has a password")
		case u.Disabled:
			return fieldErr("invite", "this user is disabled")
		}
		return s.sendInvite(ctx, r, u.ID, u.Email)
	}); err != nil {
		return nil, err
	}
	return s.store.Read().GetUser(ctx, id, false)
}

// sendInvite stores the link and mails it. It must be the last step of the
// transaction: a mail that cannot be sent then leaves no trace of the invitation.
func (s *Service) sendInvite(ctx context.Context, r *postgres.Repo, id, email string) error {
	p, err := principal(ctx)
	if err != nil {
		return err
	}
	// Stricter than validateEmail: this one becomes an SMTP recipient.
	if a, err := mail.ParseAddress(email); err != nil || a.Address != email || len(email) > 254 {
		return fieldErr("email", "must be an address that can receive mail")
	}
	token, hash, err := auth.NewToken("ipam_r_")
	if err != nil {
		return err
	}
	settings, err := r.GetSettings(ctx, false)
	if err != nil {
		return err
	}
	expires := time.Now().Add(time.Duration(settings.InviteValidHours) * time.Hour)
	if err := r.StartInvite(ctx, id, expires); err != nil {
		return err
	}
	if err := r.CreatePasswordReset(ctx, hash, id, email, expires); err != nil {
		return err
	}
	// The token sits in the fragment for the same reason as in sendReset.
	if _, err := s.mailer.Send(ctx, ipammail.Message{To: []string{email}, Subject: "You are invited to cloudipam", Text: fmt.Sprintf(
		"%s invited you to cloudipam, which manages the IP addresses of your networks.\n\n"+
			"Choose a password within %s:\n%s/#invite=%s\n\n"+
			"Then sign in with this email address: %s\n"+
			"If you did not expect this mail, ignore it.\n", p.Email, hoursText(settings.InviteValidHours), s.publicURL, token, email)}); err != nil {
		return domain.Errorf(domain.CodeUnavailable, "the invitation could not be mailed: %v", err)
	}
	return nil
}

// hoursText says 36 as "36 hours" and 48 as "2 days".
func hoursText(n int) string {
	switch {
	case n == 1:
		return "1 hour"
	case n > 24 && n%24 == 0:
		return fmt.Sprintf("%d days", n/24)
	}
	return fmt.Sprintf("%d hours", n)
}
