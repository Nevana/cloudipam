package iam

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/mail"
)

func TestInviteByMail(t *testing.T) {
	s, pool := newServiceWithPool(t)
	bg, admin := context.Background(), adminCtx(t, s)
	invite := func(email string) (*domain.User, error) {
		return s.CreateUser(admin, domain.UserCreate{Email: email, Invite: true})
	}
	confirm := func(token string) error {
		return s.ConfirmPasswordReset(bg, domain.PasswordResetConfirm{Token: token, New: "a-brand-new-password"}, "192.0.2.1", false)
	}
	count := func(sql string, args ...any) (n int) {
		t.Helper()
		if err := pool.QueryRow(bg, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if _, err := invite("early@example.com"); !domain.IsCode(err, domain.CodeValidation) {
		t.Fatalf("without a mail server: %v", err)
	}
	// Nobody listens on this port: the account must not stay behind.
	dead, err := mail.New(mail.Config{Host: "127.0.0.1", Port: "1", TLS: mail.NoTLS, From: "ipam@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	s.SetMailer(dead)
	if _, err := invite("early@example.com"); !domain.IsCode(err, domain.CodeUnavailable) {
		t.Fatalf("mail server down: %v", err)
	}
	if n := count(`SELECT count(*) FROM ipam.users WHERE email = 'early@example.com'`); n != 0 {
		t.Fatal("a failed invitation left an account")
	}

	mailer, inbox := mailbox(t)
	s.SetMailer(mailer)
	token := func() string {
		t.Helper()
		select {
		case m := <-inbox:
			g := regexp.MustCompile(`https://ipam\.example\.com/#invite=(ipam_r_\S+)`).FindStringSubmatch(m)
			if g == nil {
				t.Fatalf("no link in %q", m)
			}
			return g[1]
		case <-time.After(10 * time.Second):
			t.Fatal("no mail")
			return ""
		}
	}

	u, err := invite("nina@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if left := time.Until(*u.InviteExpiresAt); u.HasPassword || left < 24*time.Hour-time.Minute || left > 24*time.Hour {
		t.Errorf("invited user: %+v", u)
	}
	first := token()
	if _, err := pool.Exec(bg, `UPDATE ipam.settings SET invite_valid_hours = 72`); err != nil {
		t.Fatal(err)
	}
	if u, err = s.InviteUser(admin, u.ID); err != nil {
		t.Fatal(err)
	}
	if left := time.Until(*u.InviteExpiresAt); left < 72*time.Hour-time.Minute || left > 72*time.Hour {
		t.Errorf("the setting does not count: %s left", left)
	}
	second := token()
	if err := confirm(first); !domain.IsCode(err, domain.CodeUnauthenticated) {
		t.Errorf("the first link after a second one: %v", err)
	}
	// A failed second mail keeps the link that was sent.
	s.SetMailer(dead)
	if _, err := s.InviteUser(admin, u.ID); !domain.IsCode(err, domain.CodeUnavailable) {
		t.Errorf("inviting again, mail server down: %v", err)
	}
	s.SetMailer(mailer)
	if err := confirm(second); err != nil {
		t.Fatal(err)
	}
	if err := confirm(second); !domain.IsCode(err, domain.CodeUnauthenticated) {
		t.Errorf("a link works once: %v", err)
	}
	login(t, s, "nina@example.com", "a-brand-new-password")
	if u, err = s.GetUser(admin, u.ID); err != nil || u.InviteExpiresAt != nil || !u.HasPassword {
		t.Errorf("after accepting: %+v %v", u, err)
	}
	if _, err := s.InviteUser(admin, u.ID); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("a user with a password: %v", err)
	}
	if n := count(`SELECT count(*) FROM ipam.audit_log WHERE op = 'PASSWORD_RESET' AND new_row ->> 'invitation' = 'true'`); n != 1 {
		t.Errorf("accepted invitations in the audit log: %d", n)
	}

	for n, want := range map[int]string{1: "1 hour", 24: "24 hours", 36: "36 hours", 72: "3 days"} {
		if got := hoursText(n); got != want {
			t.Errorf("hoursText(%d) = %q, want %q", n, got, want)
		}
	}

	// Links die with the invitation.
	for name, sql := range map[string]string{
		"expired":  `UPDATE ipam.password_resets SET expires_at = now() - interval '1 second'`,
		"email":    `UPDATE ipam.users SET email = 'new-' || email WHERE id = $1::uuid`,
		"disabled": `UPDATE ipam.users SET disabled = true WHERE id = $1::uuid`,
		"deleted":  `DELETE FROM ipam.users WHERE id = $1::uuid`,
	} {
		u, err := invite(name + "@example.com")
		if err != nil {
			t.Fatal(err)
		}
		tok := token()
		args := []any{u.ID}
		if name == "expired" {
			args = nil
		}
		if _, err := pool.Exec(bg, sql, args...); err != nil {
			t.Fatal(err)
		}
		if err := confirm(tok); !domain.IsCode(err, domain.CodeUnauthenticated) {
			t.Errorf("%s: %v", name, err)
		}
		if name == "disabled" {
			if _, err := s.InviteUser(admin, u.ID); !domain.IsCode(err, domain.CodeValidation) {
				t.Errorf("inviting a disabled user: %v", err)
			}
		}
	}

	pw := "some-password-12"
	for name, in := range map[string]domain.UserCreate{
		"with a password":      {Email: "x@example.com", Invite: true, Password: &pw},
		"federated":            {Email: "x@example.com", Invite: true, Provider: "google"},
		"not a mail recipient": {Email: "x>@example.com", Invite: true},
	} {
		if _, err := s.CreateUser(admin, in); !domain.IsCode(err, domain.CodeValidation) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := s.ManageDemo(bg, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InviteUser(admin, s.demoUser); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("the demo account: %v", err)
	}
	if _, err := pool.Exec(bg, `UPDATE ipam.identity_providers SET enabled = false WHERE id = 'local'`); err != nil {
		t.Fatal(err)
	}
	if _, err := invite("late@example.com"); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("local sign-in disabled: %v", err)
	}
	select {
	case m := <-inbox:
		t.Errorf("unexpected mail %q", m)
	default:
	}
}
