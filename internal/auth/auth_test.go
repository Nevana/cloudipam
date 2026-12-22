package auth

import (
	"strings"
	"testing"

	"github.com/Nevana/cloudIPAM/internal/domain"
)

func TestPasswordRoundTrip(t *testing.T) {
	h, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$") {
		t.Fatalf("unexpected hash format %q", h)
	}
	if !VerifyPassword(h, "correct horse battery staple") {
		t.Error("right password rejected")
	}
	if VerifyPassword(h, "wrong") || VerifyPassword("", "") || VerifyPassword("$bcrypt$x", "x") {
		t.Error("wrong password or bad hash accepted")
	}
	h2, _ := HashPassword("correct horse battery staple")
	if h == h2 {
		t.Error("hashes must be salted")
	}
}

func TestTokens(t *testing.T) {
	tok, hash, err := NewToken("ipam_t_")
	if err != nil || !strings.HasPrefix(tok, "ipam_t_") || len(tok) < 40 {
		t.Fatalf("token %q err %v", tok, err)
	}
	if string(HashToken(tok)) != string(hash) {
		t.Error("hash must be deterministic")
	}
}

func ptr(s string) *string { return &s }

func TestEntraClaims(t *testing.T) {
	p := &domain.IdentityProvider{Kind: "entra", TenantID: ptr("tid")}
	id := identityFromClaims(p, "per-app-sub", map[string]any{
		"oid": "object-id", "preferred_username": "Ann@Contoso.com", "name": "Ann",
		"groups": []any{"g1", "g2"},
	})
	if id.Subject != "object-id" || id.Email != "Ann@Contoso.com" || !id.EmailVerified || len(id.Groups) != 2 {
		t.Errorf("entra mapping: %+v", id)
	}
	over := identityFromClaims(p, "s", map[string]any{"oid": "o", "_claim_names": map[string]any{"groups": "src1"}})
	if !over.GroupsOverage {
		t.Error("groups overage not detected")
	}
	if got := Issuer(p); got != "https://login.microsoftonline.com/tid/v2.0" {
		t.Errorf("entra issuer %s", got)
	}
}

func TestEntraLinksByEmailOnlyForMembers(t *testing.T) {
	p := &domain.IdentityProvider{Kind: "entra", TenantID: ptr("tid")}
	claims := func(extra map[string]any) map[string]any {
		c := map[string]any{"oid": "o", "email": "alice@corp"}
		for k, v := range extra {
			c[k] = v
		}
		return c
	}
	for name, c := range map[string]map[string]any{
		"guest":         claims(map[string]any{"acct": float64(1)}),
		"no acct claim": claims(nil),
	} {
		if identityFromClaims(p, "s", c).LinkByEmail {
			t.Errorf("%s may be linked by email", name)
		}
	}
	if !identityFromClaims(p, "s", claims(map[string]any{"acct": float64(0)})).LinkByEmail {
		t.Error("member cannot be linked by email")
	}
	g := &domain.IdentityProvider{Kind: "google"}
	if !identityFromClaims(g, "s", map[string]any{"email": "a@b.c", "email_verified": true}).LinkByEmail {
		t.Error("google user cannot be linked by email")
	}
}

func TestGoogleDomainCheck(t *testing.T) {
	p := &domain.IdentityProvider{Kind: "google", AllowedDomains: []string{"Acme.com"}}
	ok := identityFromClaims(p, "1", map[string]any{"email": "a@acme.com", "email_verified": true, "hd": "acme.com"})
	if err := checkIdentity(p, ok); err != nil {
		t.Errorf("workspace user rejected: %v", err)
	}
	consumer := identityFromClaims(p, "2", map[string]any{"email": "a@acme.com", "email_verified": true})
	if checkIdentity(p, consumer) == nil {
		t.Error("google account without hd must not pass a domain allow-list")
	}
	unverified := identityFromClaims(p, "3", map[string]any{"email": "a@acme.com", "hd": "acme.com"})
	if checkIdentity(p, unverified) == nil {
		t.Error("unverified email accepted")
	}
	if Issuer(p) != "https://accounts.google.com" {
		t.Error("google issuer")
	}
}

func TestIssuerURL(t *testing.T) {
	for in, want := range map[string]bool{
		"https://idp.example.com": true, "http://127.0.0.1:9999": true, "http://localhost": true,
		"http://idp.example.com": false, "ftp://x": false, "not a url": false,
	} {
		if ValidIssuerURL(in) != want {
			t.Errorf("ValidIssuerURL(%q) != %v", in, want)
		}
	}
}
