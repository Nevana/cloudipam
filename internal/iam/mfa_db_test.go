package iam

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Nevana/cloudIPAM/internal/auth"
	"github.com/Nevana/cloudIPAM/internal/domain"
	"github.com/Nevana/cloudIPAM/internal/repository/postgres"
	"github.com/Nevana/cloudIPAM/internal/reqctx"
	"github.com/Nevana/cloudIPAM/internal/testdb"
)

func newServiceWithPool(t *testing.T) (*Service, *pgxpool.Pool) {
	t.Helper()
	pool := testdb.New(t)
	s := New(postgres.New(pool), slog.New(slog.NewTextHandler(io.Discard, nil)), "https://ipam.example.com")
	if err := s.Bootstrap(context.Background(), adminEmail, adminPW); err != nil {
		t.Fatal(err)
	}
	return s, pool
}

func TestTOTPSignInRecoveryAndReset(t *testing.T) {
	s, pool := newServiceWithPool(t)
	bg := context.Background()
	if _, err := s.BeginTOTP(adminCtx(t, s)); !domain.IsCode(err, domain.CodeValidation) {
		t.Fatalf("without IPAM_MFA_KEY enrollment is refused: %v", err)
	}
	s.SetMFAKey(bytes.Repeat([]byte{9}, 32))
	ctx := adminCtx(t, s)

	setup, err := s.BeginTOTP(ctx)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := auth.ParseTOTPSecret(setup.Secret)
	if err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := pool.QueryRow(bg, `SELECT secret_enc FROM ipam.user_mfa`).Scan(&raw); err != nil || bytes.Contains(raw, secret) {
		t.Fatalf("the secret must be sealed: %v", err)
	}
	if _, err := s.ConfirmTOTP(ctx, "000000"); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("wrong confirm code: %v", err)
	}
	codes, err := s.ConfirmTOTP(ctx, auth.TOTPCode(secret, time.Now()))
	if err != nil || len(codes) != recoveryCodeCount {
		t.Fatalf("confirm: %v %v", codes, err)
	}
	if _, err := s.BeginTOTP(ctx); !domain.IsCode(err, domain.CodeDuplicate) {
		t.Errorf("a second setup while on: %v", err)
	}

	in := domain.LoginRequest{Email: adminEmail, Password: adminPW}
	signIn := func(code string) (*LoginResult, error) {
		res, err := s.Login(bg, in, "10.0.0.2", true)
		if err != nil || res.Challenge == "" {
			t.Fatalf("password step must end in a challenge: %+v %v", res, err)
		}
		return s.LoginMFA(bg, domain.MFALoginRequest{Challenge: res.Challenge, Code: code}, "10.0.0.2", true)
	}
	if _, _, err := s.LoginLocal(bg, in, "10.0.0.3", true); !domain.IsCode(err, domain.CodeUnauthenticated) {
		t.Errorf("a password alone must not sign in: %v", err)
	}
	if _, err := signIn("123456"); !domain.IsCode(err, domain.CodeUnauthenticated) {
		t.Errorf("wrong code: %v", err)
	}
	// The code that confirmed the setup is used up; the next step's code works once.
	next := auth.TOTPCode(secret, time.Now().Add(30*time.Second))
	if _, err := signIn(next); err != nil {
		t.Fatalf("a valid code: %v", err)
	}
	if _, err := signIn(next); !domain.IsCode(err, domain.CodeUnauthenticated) {
		t.Errorf("the same code twice: %v", err)
	}
	if res, err := signIn(codes[0]); err != nil || res.Token == "" {
		t.Fatalf("recovery code: %v", err)
	}
	if _, err := signIn(codes[0]); !domain.IsCode(err, domain.CodeUnauthenticated) {
		t.Errorf("a recovery code twice: %v", err)
	}
	if _, err := s.LoginMFA(bg, domain.MFALoginRequest{Challenge: "ipam_m_unknown", Code: "123456"}, "", false); !domain.IsCode(err, domain.CodeUnauthenticated) {
		t.Errorf("unknown challenge: %v", err)
	}

	if err := s.ResetMFA(ctx, adminID(t, s)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.LoginLocal(bg, in, "10.0.0.4", true); err != nil {
		t.Errorf("after a reset the password signs in: %v", err)
	}
	if err := s.ResetMFA(ctx, adminID(t, s)); !domain.IsCode(err, domain.CodeNotFound) {
		t.Errorf("reset without MFA: %v", err)
	}
}

func TestRequireMFAForLocalAdmins(t *testing.T) {
	s, pool := newServiceWithPool(t)
	bg := context.Background()
	s.SetMFAKey(bytes.Repeat([]byte{9}, 32))
	if _, err := pool.Exec(bg, `UPDATE ipam.settings SET require_mfa_local_admins = true`); err != nil {
		t.Fatal(err)
	}
	_, token := login(t, s, adminEmail, adminPW)
	p, err := s.Authenticate(bg, token)
	if err != nil || !p.MFASetupRequired {
		t.Fatalf("a local super admin without MFA must set it up: %+v %v", p, err)
	}
	me, err := s.Me(reqctx.WithPrincipal(bg, p))
	if err != nil || !me.MFASetupRequired {
		t.Errorf("Me tells the UI: %+v %v", me, err)
	}
}

func adminID(t *testing.T, s *Service) string {
	t.Helper()
	id, _, _, err := s.store.Read().LocalCredentials(context.Background(), adminEmail)
	if err != nil || id == "" {
		t.Fatal(id, err)
	}
	return id
}

func adminCtx(t *testing.T, s *Service) context.Context {
	t.Helper()
	ctx, _ := login(t, s, adminEmail, adminPW)
	return ctx
}
