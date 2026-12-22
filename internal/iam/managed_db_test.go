package iam

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
	"github.com/Nevana/cloudipam/internal/testdb"
)

const managedIAM = `{
  "identity_providers": [{"id": "corp", "kind": "keycloak", "display_name": "Corp SSO", "issuer": "https://sso.example.com/realms/corp",
                          "client_id": "ipam", "client_secret_env": "IPAM_OIDC_CORP_SECRET", "allowed_domains": ["Example.com"]}],
  "groups": [{"name": "netops", "display_name": "Network ops", "mappings": [{"provider": "corp", "external_group": "netops"}],
              "roles": ["roles/ipam.editor"]}],
  "service_accounts": [{"name": "sa-backup", "roles": ["ipam.viewer"], "token_env": "IPAM_TEST_BACKUP_TOKEN"}]
}`

func auditCount(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM ipam.audit_log`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestManagedIAMIsAppliedOnceAndReadOnly(t *testing.T) {
	const token = "ipam_t_managed-backup-token-0123456789abcdef" //nolint:gosec // test credential
	t.Setenv("IPAM_TEST_BACKUP_TOKEN", token)
	pool := testdb.New(t)
	s := New(postgres.New(pool), slog.New(slog.NewTextHandler(io.Discard, nil)), "https://ipam.example.com")
	bg := context.Background()
	if err := s.Bootstrap(bg, adminEmail, adminPW); err != nil {
		t.Fatal(err)
	}
	if err := s.ManageIAM(bg, managedIAM); err != nil {
		t.Fatal(err)
	}
	after := auditCount(t, pool)
	if err := s.ManageIAM(bg, managedIAM); err != nil { // another replica, or a restart
		t.Fatal(err)
	}
	if n := auditCount(t, pool); n != after {
		t.Errorf("applying the same IAM again wrote %d audit events", n-after)
	}

	ctx, _ := login(t, s, adminEmail, adminPW)
	p, err := s.GetProvider(ctx, "corp")
	if err != nil || !p.Managed || p.AllowedDomains[0] != "example.com" {
		t.Fatalf("managed provider: %+v, %v", p, err)
	}
	gs, err := s.ListGroups(ctx)
	if err != nil || len(gs) != 1 || !gs[0].Managed || len(gs[0].Mappings) != 1 {
		t.Fatalf("managed group: %+v, %v", gs, err)
	}
	pol, err := s.GetPolicy(ctx, domain.ResourceRef{Kind: domain.LevelRoot})
	if err != nil || len(pol.Bindings) != 2 {
		t.Fatalf("root bindings of the managed group and account: %+v, %v", pol, err)
	}

	denied := func(what string, err error) {
		t.Helper()
		if !domain.IsCode(err, domain.CodePermissionDenied) {
			t.Errorf("%s: %v, want PERMISSION_DENIED", what, err)
		}
	}
	_, err = s.UpdateProvider(ctx, "corp", 0, domain.ProviderUpdate{DisplayName: domain.Optional[string]{Set: true, Value: "x"}})
	denied("update managed provider", err)
	denied("delete managed provider", s.DeleteProvider(ctx, "corp"))
	_, err = s.UpdateGroup(ctx, gs[0].ID, 0, domain.GroupUpdate{Description: domain.Optional[string]{Set: true, Value: "x"}})
	denied("update managed group", err)
	denied("delete managed group", s.DeleteGroup(ctx, gs[0].ID))
	_, err = s.SetPolicy(ctx, domain.PolicyUpdate{Resource: domain.ResourceRef{Kind: domain.LevelRoot}, Bindings: []domain.Binding{}})
	denied("drop managed root bindings", err)
	if _, err := s.SetPolicy(ctx, domain.PolicyUpdate{Resource: domain.ResourceRef{Kind: domain.LevelRoot}, Bindings: pol.Bindings}); err != nil {
		t.Errorf("a root policy that keeps the managed bindings: %v", err)
	}

	sas, err := s.ListServiceAccounts(ctx, domain.PageRequest{Limit: 10})
	if err != nil || len(sas.Items) != 1 || !sas.Items[0].Managed {
		t.Fatalf("managed service account: %+v, %v", sas, err)
	}
	denied("delete managed service account", s.DeleteServiceAccount(ctx, sas.Items[0].ID))
	sa, err := s.Authenticate(bg, token)
	if err != nil || sa == nil || sa.UserID != sas.Items[0].ID {
		t.Fatalf("the token from the Secret signs the account in: %+v, %v", sa, err)
	}

	// A rotated Secret replaces the token.
	t.Setenv("IPAM_TEST_BACKUP_TOKEN", token+"-rotated")
	if err := s.ManageIAM(bg, managedIAM); err != nil {
		t.Fatal(err)
	}
	if old, _ := s.Authenticate(bg, token); old != nil {
		t.Error("the old token still works after the Secret changed")
	}
	if p, _ := s.Authenticate(bg, token+"-rotated"); p == nil {
		t.Error("the rotated token does not work")
	}

	for name, bad := range map[string]string{ //nolint:gosec // test inputs, no credentials
		"unknown field":    `{"groups": [{"name": "x", "rolez": []}]}`,
		"unknown role":     `{"groups": [{"name": "x", "roles": ["roles/nope"]}]}`,
		"unknown provider": `{"groups": [{"name": "x", "mappings": [{"provider": "nope", "external_group": "g"}]}]}`,
		"bad provider":     `{"identity_providers": [{"id": "x", "kind": "oidc", "display_name": "X"}]}`,
		"local provider":   `{"identity_providers": [{"id": "local", "kind": "local", "display_name": "L"}]}`,
		"short token":      `{"service_accounts": [{"name": "sa-x", "token_env": "IPAM_TEST_SHORT"}]}`,
	} {
		t.Setenv("IPAM_TEST_SHORT", "short")
		if err := s.ManageIAM(bg, bad); err == nil {
			t.Errorf("%s: accepted, want an error that stops startup", name)
		}
	}
}
