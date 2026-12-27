package iam

import (
	"bufio"
	"context"
	"io"
	"mime/quotedprintable"
	"net"
	"net/textproto"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Nevana/cloudipam/internal/auth"
	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/mail"
)

// mailbox starts an SMTP server and returns a mailer for it and the mails it got.
func mailbox(t *testing.T) (*mail.Mailer, <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got := make(chan string, 10)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			c := textproto.NewConn(conn)
			_ = c.PrintfLine("220 test")
			for {
				l, err := c.ReadLine()
				if err != nil || l == "QUIT" {
					break
				}
				if l == "DATA" {
					_ = c.PrintfLine("354 go")
					b, _ := c.ReadDotBytes()
					_, body, _ := strings.Cut(string(b), "\n\n")
					text, _ := io.ReadAll(quotedprintable.NewReader(bufio.NewReader(strings.NewReader(body))))
					got <- string(text)
				}
				_ = c.PrintfLine("250 ok")
			}
			_ = c.Close()
		}
	}()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	m, err := mail.New(mail.Config{Host: host, Port: port, TLS: mail.NoTLS, From: "ipam@example.com", URL: "https://ipam.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	return m, got
}

func TestPasswordResetByMail(t *testing.T) {
	s, pool := newServiceWithPool(t)
	bg, admin := context.Background(), adminCtx(t, s)
	request := func(email string) error {
		return s.RequestPasswordReset(bg, domain.PasswordResetRequest{Email: email}, "192.0.2.1")
	}
	confirm := func(token, pw string) error {
		return s.ConfirmPasswordReset(bg, domain.PasswordResetConfirm{Token: token, New: pw}, "192.0.2.1", false)
	}
	if err := request(adminEmail); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatalf("without a mail server: %v", err)
	}
	mailer, inbox := mailbox(t)
	s.SetMailer(mailer)
	token := func() string {
		t.Helper()
		select {
		case m := <-inbox:
			g := regexp.MustCompile(`https://ipam\.example\.com/#reset=(ipam_r_\S+)`).FindStringSubmatch(m)
			if g == nil {
				t.Fatalf("no link in %q", m)
			}
			return g[1]
		case <-time.After(10 * time.Second):
			t.Fatal("no mail")
			return ""
		}
	}
	reset := func() { // a fresh window for the limits
		if _, err := pool.Exec(bg, `DELETE FROM ipam.login_failures`); err != nil {
			t.Fatal(err)
		}
	}

	old, _, err := s.LoginLocal(bg, domain.LoginRequest{Email: adminEmail, Password: adminPW}, "192.0.2.1", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := request(" " + strings.ToUpper(adminEmail)); err != nil {
		t.Fatal(err)
	}
	tok := token()
	var raw int
	if err := pool.QueryRow(bg, `SELECT count(*) FROM ipam.password_resets WHERE token_hash = $1`, auth.HashToken(tok)).Scan(&raw); err != nil || raw != 1 {
		t.Fatalf("only the hash is stored: %d %v", raw, err)
	}
	if err := confirm(tok, "short"); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("a short password: %v", err)
	}
	if err := confirm(tok+"x", "a-brand-new-password"); !domain.IsCode(err, domain.CodeUnauthenticated) {
		t.Errorf("a wrong token: %v", err)
	}
	if err := confirm(tok, "a-brand-new-password"); err != nil {
		t.Fatalf("the short password must not use the link up: %v", err)
	}
	if err := confirm(tok, "another-new-password"); !domain.IsCode(err, domain.CodeUnauthenticated) {
		t.Errorf("a link works once: %v", err)
	}
	if p, err := s.Authenticate(bg, old); err != nil || p != nil {
		t.Errorf("old sessions end: %v %v", p, err)
	}
	if _, _, err := s.LoginLocal(bg, domain.LoginRequest{Email: adminEmail, Password: adminPW}, "192.0.2.1", false); err == nil {
		t.Error("the old password still works")
	}
	if _, _, err := s.LoginLocal(bg, domain.LoginRequest{Email: adminEmail, Password: "a-brand-new-password"}, "192.0.2.1", false); err != nil {
		t.Errorf("the new password: %v", err)
	}
	var events int
	if err := pool.QueryRow(bg, `SELECT count(*) FROM ipam.audit_log WHERE op = 'PASSWORD_RESET'`).Scan(&events); err != nil || events != 1 {
		t.Errorf("audit events = %d %v", events, err)
	}

	// Links die when they expire, or when the password or the email changes.
	for _, tc := range []struct{ name, sql string }{
		{"expired", `UPDATE ipam.password_resets SET expires_at = now() - interval '1 second'`},
		{"email-changed", `UPDATE ipam.users SET email = 'new-' || email WHERE NOT is_super_admin`},
		{"disabled", `UPDATE ipam.users SET disabled = true WHERE NOT is_super_admin`},
	} {
		reset()
		email := tc.name + "@example.com"
		pw := "bobs-first-password"
		if _, err := s.CreateUser(admin, domain.UserCreate{Email: email, Password: &pw}); err != nil {
			t.Fatal(err)
		}
		if err := request(email); err != nil {
			t.Fatal(err)
		}
		tok := token()
		if _, err := pool.Exec(bg, tc.sql); err != nil {
			t.Fatal(err)
		}
		if err := confirm(tok, "a-brand-new-password"); !domain.IsCode(err, domain.CodeUnauthenticated) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	reset()
	if err := request(adminEmail); err != nil {
		t.Fatal(err)
	}
	tok = token()
	hash, _ := auth.HashPassword("set-by-someone-else")
	var id string
	if err := pool.QueryRow(bg, `SELECT id::text FROM ipam.users WHERE email = $1`, adminEmail).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := s.store.Read().SetPassword(bg, id, hash); err != nil {
		t.Fatal(err)
	}
	if err := confirm(tok, "a-brand-new-password"); !domain.IsCode(err, domain.CodeUnauthenticated) {
		t.Errorf("password changed: %v", err)
	}

	// Unknown and disabled accounts get the same answer, and no mail; the limit counts them too.
	reset()
	for i := range resetMaxPerEmail + 1 {
		err := request("nobody@example.com")
		if want := i == resetMaxPerEmail; domain.IsCode(err, domain.CodeTooManyRequests) != want {
			t.Errorf("request %d for an unknown email: %v", i, err)
		}
	}
	if err := request("disabled@example.com"); err != nil {
		t.Errorf("a disabled account: %v", err)
	}
	for i := 0; ; i++ {
		if err := request("x" + strings.Repeat("y", i) + "@example.com"); err != nil {
			if !domain.IsCode(err, domain.CodeTooManyRequests) || i > resetMaxPerIP {
				t.Errorf("per address limit: %d %v", i, err)
			}
			break
		}
	}
	select {
	case m := <-inbox:
		t.Errorf("unexpected mail %q", m)
	case <-time.After(300 * time.Millisecond):
	}
}
