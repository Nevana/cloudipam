package iam

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"testing"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
	"github.com/Nevana/cloudipam/internal/reqctx"
	"github.com/Nevana/cloudipam/internal/testdb"
)

const adminEmail, adminPW = "admin@example.com", "correct horse battery"

func newService(t *testing.T) *Service {
	t.Helper()
	s := New(postgres.New(testdb.New(t)), slog.New(slog.NewTextHandler(io.Discard, nil)), "https://ipam.example.com")
	if err := s.Bootstrap(context.Background(), adminEmail, adminPW); err != nil {
		t.Fatal(err)
	}
	return s
}

// login signs in and returns the principal the HTTP layer would build.
func login(t *testing.T, s *Service, email, pw string) (context.Context, string) {
	t.Helper()
	token, _, err := s.LoginLocal(context.Background(), domain.LoginRequest{Email: email, Password: pw}, "10.0.0.1", true)
	if err != nil {
		t.Fatalf("login %s: %v", email, err)
	}
	p, err := s.Authenticate(context.Background(), token)
	if err != nil || p == nil {
		t.Fatalf("authenticate: %v %v", p, err)
	}
	return reqctx.WithPrincipal(reqctx.WithCache(context.Background()), p), token
}

func TestLoginAndSessionLifecycle(t *testing.T) {
	s := newService(t)
	bg := context.Background()

	if err := s.Bootstrap(bg, "second@example.com", adminPW); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.LoginLocal(bg, domain.LoginRequest{Email: "second@example.com", Password: adminPW}, "", false); !domain.IsCode(err, domain.CodeUnauthenticated) {
		t.Error("Bootstrap must do nothing when a super admin exists")
	}

	for name, in := range map[string]domain.LoginRequest{
		"wrong password": {Email: adminEmail, Password: "nope nope nope"}, //nolint:gosec // test credential
		"unknown user":   {Email: "ghost@example.com", Password: adminPW},
	} {
		if _, _, err := s.LoginLocal(bg, in, "", false); !domain.IsCode(err, domain.CodeUnauthenticated) {
			t.Errorf("%s: got %v", name, err)
		}
	}

	ctx, token := login(t, s, " Admin@Example.com ", adminPW) // email is trimmed and lower-cased
	me, err := s.Me(ctx)
	if err != nil || me.User.Email != adminEmail || me.AuthMethod != "session" {
		t.Fatalf("Me: %+v %v", me, err)
	}
	if err := s.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Authenticate(bg, token); p != nil || err != nil {
		t.Errorf("a signed-out session must not authenticate: %v %v", p, err)
	}
	if p, _ := s.Authenticate(bg, "ipam_s_unknown"); p != nil {
		t.Error("unknown token authenticated")
	}
}

func TestLoginThrottle(t *testing.T) {
	s := newService(t)
	bad := domain.LoginRequest{Email: adminEmail, Password: "wrong wrong wrong"}
	for i := 0; i < loginMaxFailures; i++ {
		if _, _, err := s.LoginLocal(context.Background(), bad, "1.1.1.1", true); !domain.IsCode(err, domain.CodeUnauthenticated) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	// Locked out, even with the right password.
	good := domain.LoginRequest{Email: adminEmail, Password: adminPW}
	if _, _, err := s.LoginLocal(context.Background(), good, "1.1.1.1", true); !domain.IsCode(err, domain.CodeTooManyRequests) {
		t.Errorf("want TOO_MANY_REQUESTS, got %v", err)
	}
	// Another client address is counted separately when the IP is trusted.
	if _, _, err := s.LoginLocal(context.Background(), good, "2.2.2.2", true); err != nil {
		t.Errorf("other IP must not be locked out: %v", err)
	}
}

func TestUsersAndPermissions(t *testing.T) {
	s := newService(t)
	admin, _ := login(t, s, adminEmail, adminPW)
	pw := "another long password"

	if _, err := s.CreateUser(admin, domain.UserCreate{Email: "bad", Password: &pw}); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("bad email: %v", err)
	}
	if _, err := s.CreateUser(admin, domain.UserCreate{Email: "u@example.com"}); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("local user without password: %v", err)
	}
	u, err := s.CreateUser(admin, domain.UserCreate{Email: "u@example.com", Password: &pw})
	if err != nil || u.IsSuperAdmin {
		t.Fatalf("CreateUser: %+v %v", u, err)
	}
	if _, err := s.CreateUser(admin, domain.UserCreate{Email: "u@example.com", Password: &pw}); !domain.IsCode(err, domain.CodeDuplicate) {
		t.Errorf("duplicate user: %v", err)
	}

	user, _ := login(t, s, "u@example.com", pw)
	if _, err := s.CreateUser(user, domain.UserCreate{Email: "x@example.com", Password: &pw}); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Errorf("non-admin created a user: %v", err)
	}
	if err := s.RequireSuperAdmin(user); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Errorf("RequireSuperAdmin: %v", err)
	}
	// A node that does not exist is reported as denied, so existence never leaks.
	if err := s.Require(user, domain.PermsFor[domain.LevelOrg].Get, domain.LevelOrg, "123e4567-e89b-12d3-a456-426614174000"); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Errorf("Require on a missing org: %v", err)
	}
	if err := s.Require(admin, domain.PermsFor[domain.LevelOrg].Get, domain.LevelOrg, "123e4567-e89b-12d3-a456-426614174000"); err != nil {
		t.Errorf("super admin must pass: %v", err)
	}
	if _, err := s.SetPolicy(user, domain.PolicyUpdate{Resource: domain.ResourceRef{Kind: domain.LevelRoot}}); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Errorf("non-admin SetPolicy: %v", err)
	}
}

func TestPolicyGrantAndEtag(t *testing.T) {
	s := newService(t)
	admin, _ := login(t, s, adminEmail, adminPW)
	pw := "another long password"
	u, err := s.CreateUser(admin, domain.UserCreate{Email: "v@example.com", Password: &pw})
	if err != nil {
		t.Fatal(err)
	}
	root := domain.ResourceRef{Kind: domain.LevelRoot}
	bindings := []domain.Binding{{Role: "roles/ipam.viewer", Members: []domain.Member{{Type: "user", ID: u.ID}, {Type: "user", ID: u.ID}}}}
	pol, err := s.SetPolicy(admin, domain.PolicyUpdate{Resource: root, Bindings: bindings})
	if err != nil || len(pol.Bindings) != 1 || len(pol.Bindings[0].Members) != 1 {
		t.Fatalf("SetPolicy must drop duplicate members: %+v %v", pol, err)
	}
	if _, err := s.SetPolicy(admin, domain.PolicyUpdate{Resource: root, Etag: "stale", Bindings: nil}); !domain.IsCode(err, domain.CodeRevisionMismatch) {
		t.Errorf("stale etag: %v", err)
	}
	if _, err := s.SetPolicy(admin, domain.PolicyUpdate{Resource: root, Etag: pol.Etag, Bindings: []domain.Binding{{Role: "viewer"}}}); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("role without roles/ prefix: %v", err)
	}

	viewer, _ := login(t, s, "v@example.com", pw)
	res, err := s.TestPermissions(viewer, domain.TestPermissionsRequest{Resource: root,
		Permissions: []domain.Permission{domain.PermsFor[domain.LevelOrg].Get, domain.PermsFor[domain.LevelOrg].Create}})
	if err != nil || len(res.Permissions) != 1 || res.Permissions[0] != domain.PermsFor[domain.LevelOrg].Get {
		t.Errorf("viewer must hold get but not create: %+v %v", res, err)
	}
}

// TestDirectoryListingAccess locks the user and group directory to super
// admins and users who can grant access. A signed-in user without that grant
// must not enumerate accounts (emails, super-admin and MFA status), and
// read-only access (viewer, getPolicy but not setPolicy) is not enough either.
func TestDirectoryListingAccess(t *testing.T) {
	s := newService(t)
	admin, _ := login(t, s, adminEmail, adminPW)
	pw := "another long password"

	if _, err := s.CreateUser(admin, domain.UserCreate{Email: "nobody@example.com", Password: &pw}); err != nil {
		t.Fatal(err)
	}
	owner, err := s.CreateUser(admin, domain.UserCreate{Email: "owner@example.com", Password: &pw})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := s.CreateUser(admin, domain.UserCreate{Email: "viewer@example.com", Password: &pw})
	if err != nil {
		t.Fatal(err)
	}
	root := domain.ResourceRef{Kind: domain.LevelRoot}
	if _, err := s.SetPolicy(admin, domain.PolicyUpdate{Resource: root, Bindings: []domain.Binding{
		{Role: "roles/ipam.owner", Members: []domain.Member{{Type: "user", ID: owner.ID}}},
		{Role: "roles/ipam.viewer", Members: []domain.Member{{Type: "user", ID: viewer.ID}}},
	}}); err != nil {
		t.Fatal(err)
	}

	// Super admin and a user who can grant access (owner holds setPolicy) pass.
	if _, err := s.ListUsers(admin, domain.PageRequest{Limit: 100}, ""); err != nil {
		t.Errorf("admin ListUsers: %v", err)
	}
	ownerCtx, _ := login(t, s, "owner@example.com", pw)
	if _, err := s.ListUsers(ownerCtx, domain.PageRequest{Limit: 100}, ""); err != nil {
		t.Errorf("access-granting owner ListUsers: %v", err)
	}
	if _, err := s.ListGroups(ownerCtx); err != nil {
		t.Errorf("access-granting owner ListGroups: %v", err)
	}

	// A viewer (getPolicy only, no setPolicy) and a user with no grant at all
	// are both denied, on users and groups alike.
	for name, email := range map[string]string{"viewer": "viewer@example.com", "nobody": "nobody@example.com"} {
		ctx, _ := login(t, s, email, pw)
		if _, err := s.ListUsers(ctx, domain.PageRequest{Limit: 100}, ""); !domain.IsCode(err, domain.CodePermissionDenied) {
			t.Errorf("%s ListUsers must be denied: %v", name, err)
		}
		if _, err := s.ListGroups(ctx); !domain.IsCode(err, domain.CodePermissionDenied) {
			t.Errorf("%s ListGroups must be denied: %v", name, err)
		}
	}
}

func TestTokensAndPasswordChange(t *testing.T) {
	s := newService(t)
	ctx, ctxToken := login(t, s, adminEmail, adminPW)
	bg := context.Background()

	if _, err := s.CreateToken(ctx, domain.TokenCreate{Name: ""}); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("unnamed token: %v", err)
	}
	if _, err := s.CreateToken(ctx, domain.TokenCreate{Name: "ci", ExpiresInDays: 9999}); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("too long expiry: %v", err)
	}
	tok, err := s.CreateToken(ctx, domain.TokenCreate{Name: "ci"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Authenticate(bg, tok.Token)
	if err != nil || p == nil || !p.ViaToken {
		t.Fatalf("token must authenticate as an API token: %+v %v", p, err)
	}
	if err := s.RevokeToken(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Authenticate(bg, tok.Token); p != nil {
		t.Error("revoked token still authenticates")
	}

	if err := s.ChangePassword(ctx, domain.PasswordChange{Current: "wrong", New: "a brand new password"}); !domain.IsCode(err, domain.CodeUnauthenticated) {
		t.Errorf("wrong current password: %v", err)
	}
	if err := s.ChangePassword(ctx, domain.PasswordChange{Current: adminPW, New: "short"}); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("short new password: %v", err)
	}
	_, other := login(t, s, adminEmail, adminPW)
	if err := s.ChangePassword(ctx, domain.PasswordChange{Current: adminPW, New: "a brand new password"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Authenticate(bg, other); p != nil {
		t.Error("other session survived the password change")
	}
	if p, _ := s.Authenticate(bg, ctxToken); p == nil {
		t.Error("the caller's own session must survive")
	}
	if _, _, err := s.LoginLocal(bg, domain.LoginRequest{Email: adminEmail, Password: adminPW}, "", false); err == nil {
		t.Error("old password still works")
	}
	login(t, s, adminEmail, "a brand new password")
}

func TestDisabledUserCannotAuthenticate(t *testing.T) {
	s := newService(t)
	admin, _ := login(t, s, adminEmail, adminPW)
	pw := "another long password"
	u, err := s.CreateUser(admin, domain.UserCreate{Email: "d@example.com", Password: &pw})
	if err != nil {
		t.Fatal(err)
	}
	_, token := login(t, s, "d@example.com", pw)
	u, err = s.GetUser(admin, u.ID) // signing in bumped the revision
	if err != nil {
		t.Fatal(err)
	}
	off := domain.Optional[bool]{Set: true, Value: true}
	if _, err := s.UpdateUser(admin, u.ID, u.Revision, domain.UserUpdate{Disabled: off}); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Authenticate(context.Background(), token); p != nil {
		t.Error("a disabled user's session must stop working")
	}
	if _, _, err := s.LoginLocal(context.Background(), domain.LoginRequest{Email: "d@example.com", Password: pw}, "", false); !domain.IsCode(err, domain.CodeUnauthenticated) {
		t.Errorf("disabled user signed in: %v", err)
	}
}

func TestPasswordChangeThrottle(t *testing.T) {
	s := newService(t)
	ctx, _ := login(t, s, adminEmail, adminPW)
	for i := 0; i < loginMaxFailures; i++ {
		if err := s.ChangePassword(ctx, domain.PasswordChange{Current: "wrong", New: "a brand new password"}); !domain.IsCode(err, domain.CodeUnauthenticated) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if err := s.ChangePassword(ctx, domain.PasswordChange{Current: adminPW, New: "a brand new password"}); !domain.IsCode(err, domain.CodeTooManyRequests) {
		t.Errorf("want TOO_MANY_REQUESTS, got %v", err)
	}
}

func TestOIDCStateCap(t *testing.T) {
	s := newService(t)
	r := s.store.Read()
	bg := context.Background()
	if err := r.PutOIDCState(bg, "a", "local", "n", "v", "/", 1); err != nil {
		t.Fatal(err)
	}
	if err := r.PutOIDCState(bg, "b", "local", "n", "v", "/", 1); !domain.IsCode(err, domain.CodeTooManyRequests) {
		t.Errorf("want TOO_MANY_REQUESTS at the cap, got %v", err)
	}
}

func TestOIDCStateCapIgnoresExpired(t *testing.T) {
	pool := testdb.New(t)
	r := postgres.New(pool).Read()
	bg := context.Background()
	if err := r.PutOIDCState(bg, "old", "local", "n", "v", "/", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(bg, `UPDATE ipam.oidc_states SET created_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	if err := r.PutOIDCState(bg, "new", "local", "n", "v", "/", 1); err != nil {
		t.Errorf("expired states must not count against the cap: %v", err)
	}
}

func TestDashboardFollowsTheDeploymentDefault(t *testing.T) {
	s := newService(t)
	ctx, _ := login(t, s, adminEmail, adminPW)
	setDefault := func(l []domain.DashboardPanel) {
		t.Helper()
		r := s.store.Read()
		st, err := r.GetSettings(ctx, false)
		if err == nil {
			st.DashboardDefaultLayout = l
			err = r.UpdateSettings(ctx, st)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	old := []domain.DashboardPanel{{Panel: "Alerts", W: 12, H: 4}}
	later := []domain.DashboardPanel{{Panel: "Allocation map", W: 12, H: 9}}

	if l, def, err := s.Dashboard(ctx); err != nil || l != nil || def != nil {
		t.Fatalf("fresh: layout %v, default %v, %v; want both nil (built-in)", l, def, err)
	}
	setDefault(old)
	if l, def, _ := s.Dashboard(ctx); l != nil || !slices.Equal(def, old) {
		t.Fatalf("with a default: layout %v, default %v", l, def)
	}
	// A layout saved identical to the old default stays the user's own.
	if err := s.SetDashboard(ctx, old); err != nil {
		t.Fatal(err)
	}
	setDefault(later)
	if l, def, _ := s.Dashboard(ctx); !slices.Equal(l, old) || !slices.Equal(def, later) {
		t.Errorf("after the default changed: layout %v (want the saved one), default %v", l, def)
	}
	if err := s.SetDashboard(ctx, nil); err != nil { // the UI's "Reset layout"
		t.Fatal(err)
	}
	if l, def, _ := s.Dashboard(ctx); l != nil || !slices.Equal(def, later) {
		t.Errorf("after reset: layout %v, default %v; want the deployment default", l, def)
	}
}
