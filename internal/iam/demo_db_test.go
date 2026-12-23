package iam

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
	"github.com/Nevana/cloudipam/internal/reqctx"
	"github.com/Nevana/cloudipam/internal/testdb"
)

func TestDemoAccount(t *testing.T) {
	pool := testdb.New(t)
	s := New(postgres.New(pool), slog.New(slog.NewTextHandler(io.Discard, nil)), "https://ipam.example.com")
	bg := context.Background()
	if err := s.Bootstrap(bg, adminEmail, adminPW); err != nil {
		t.Fatal(err)
	}
	if err := s.ManageDemo(bg, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DemoLogin(bg, "192.0.2.1"); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatalf("demo sign-in while off: %v", err)
	}
	if err := s.ManageDemo(bg, true); err != nil {
		t.Fatal(err)
	}
	after := auditCount(t, pool)
	if err := s.ManageDemo(bg, true); err != nil { // another replica, or a restart
		t.Fatal(err)
	}
	if n := auditCount(t, pool); n != after {
		t.Errorf("starting again wrote %d audit events", n-after)
	}

	visitor := func() (context.Context, string) {
		t.Helper()
		res, err := s.DemoLogin(bg, "192.0.2.1")
		if err != nil {
			t.Fatal(err)
		}
		p, err := s.Authenticate(bg, res.Token)
		if err != nil || p == nil || !p.Demo {
			t.Fatalf("visitor: %+v, %v", p, err)
		}
		return reqctx.WithPrincipal(bg, p), res.Token
	}
	one, token := visitor()
	two, _ := visitor()
	tok, err := s.CreateToken(one, domain.TokenCreate{Name: "try"})
	if err != nil {
		t.Fatal(err)
	}
	if ts, err := s.ListTokens(two); err != nil || len(ts) != 0 {
		t.Errorf("another visitor lists %v, %v", ts, err)
	}
	if err := s.RevokeToken(two, tok.ID); !domain.IsCode(err, domain.CodeNotFound) {
		t.Errorf("another visitor revokes: %v", err)
	}
	if ts, err := s.ListTokens(one); err != nil || len(ts) != 1 {
		t.Errorf("the visitor lists %v, %v", ts, err)
	}

	// Super admin rights given by mistake do not count, and stop the next start.
	if _, err := pool.Exec(bg, `UPDATE ipam.users SET is_super_admin = true WHERE email = $1`, demoEmail); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Authenticate(bg, token); err != nil || p.SuperAdmin {
		t.Errorf("the demo account became a super admin: %+v, %v", p, err)
	}
	if err := s.ManageDemo(bg, true); err == nil {
		t.Error("a super admin was accepted as the demo account")
	}
	if _, err := pool.Exec(bg, `UPDATE ipam.users SET is_super_admin = false WHERE email = $1`, demoEmail); err != nil {
		t.Fatal(err)
	}

	if err := s.ManageDemo(bg, false); err != nil {
		t.Fatal(err)
	}
	for _, x := range []string{token, tok.Token} {
		if p, err := s.Authenticate(bg, x); err != nil || p != nil {
			t.Errorf("a session or token survived turning the demo off: %+v, %v", p, err)
		}
	}
}
