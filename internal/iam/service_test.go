package iam

import (
	"strings"
	"testing"

	"github.com/Nevana/cloudipam/internal/domain"
)

func TestCheckDashboard(t *testing.T) {
	ok := domain.DashboardPanel{Panel: "a", X: 0, Y: 0, W: 12, H: 1}
	tests := []struct {
		name string
		in   []domain.DashboardPanel
		bad  bool
	}{
		{"empty is the default layout", nil, false},
		{"valid", []domain.DashboardPanel{ok}, false},
		{"no name", []domain.DashboardPanel{{W: 1, H: 1}}, true},
		{"duplicate", []domain.DashboardPanel{ok, ok}, true},
		{"overflows the grid", []domain.DashboardPanel{{Panel: "a", X: 8, W: 5, H: 1}}, true},
		{"zero height", []domain.DashboardPanel{{Panel: "a", W: 1}}, true},
		{"too tall", []domain.DashboardPanel{{Panel: "a", W: 1, H: 101}}, true},
		{"too many", make([]domain.DashboardPanel, 33), true},
	}
	for _, tc := range tests {
		if got := domain.CheckDashboard(tc.in) != ""; got != tc.bad {
			t.Errorf("%s: invalid = %v, want %v", tc.name, got, tc.bad)
		}
	}
}

func TestValidResource(t *testing.T) {
	const id = "123e4567-e89b-12d3-a456-426614174000"
	tests := []struct {
		r   domain.ResourceRef
		bad bool
	}{
		{domain.ResourceRef{Kind: domain.LevelRoot}, false},
		{domain.ResourceRef{Kind: domain.LevelRoot, ID: id}, true},
		{domain.ResourceRef{Kind: domain.LevelOrg, ID: id}, false},
		{domain.ResourceRef{Kind: domain.LevelOrg, ID: "x"}, true},
		{domain.ResourceRef{Kind: "bogus", ID: id}, true},
	}
	for _, tc := range tests {
		if got := validResource(tc.r) != nil; got != tc.bad {
			t.Errorf("%+v: invalid = %v, want %v", tc.r, got, tc.bad)
		}
	}
}

func sp(s string) *string { return &s }

func TestValidateProvider(t *testing.T) {
	good := func() *domain.IdentityProvider {
		return &domain.IdentityProvider{ID: "corp", Kind: "oidc", DisplayName: "Corp",
			ClientID: sp("c"), ClientSecretEnv: sp("IPAM_OIDC_CORP_SECRET"), Issuer: sp("https://idp.example.com")}
	}
	if err := validateProvider(good()); err != nil {
		t.Fatalf("valid provider rejected: %v", err)
	}
	gitlab := good()
	gitlab.Kind, gitlab.Issuer = "gitlab", nil
	if err := validateProvider(gitlab); err != nil {
		t.Errorf("gitlab without issuer (gitlab.com) rejected: %v", err)
	}
	p := good()
	_ = validateProvider(p)
	if p.GroupsClaim != "groups" {
		t.Error("groups claim must default to groups")
	}
	for name, mut := range map[string]func(*domain.IdentityProvider){
		"bad kind":        func(p *domain.IdentityProvider) { p.Kind = "saml" },
		"no client id":    func(p *domain.IdentityProvider) { p.ClientID = nil },
		"secret not env":  func(p *domain.IdentityProvider) { p.ClientSecretEnv = sp("not an env name") },
		"oidc no issuer":  func(p *domain.IdentityProvider) { p.Issuer = nil },
		"http issuer":     func(p *domain.IdentityProvider) { p.Issuer = sp("http://idp.example.com") },
		"entra no tenant": func(p *domain.IdentityProvider) { p.Kind, p.Issuer = "entra", nil },
		"okta no issuer":  func(p *domain.IdentityProvider) { p.Kind, p.Issuer = "okta", nil },
		"bad domain":      func(p *domain.IdentityProvider) { p.AllowedDomains = []string{"not a domain"} },
		"missing display": func(p *domain.IdentityProvider) { p.DisplayName = " " },
	} {
		p := good()
		mut(p)
		if validateProvider(p) == nil {
			t.Errorf("%s: want error", name)
		}
	}
	p = good()
	p.AllowedDomains = []string{"  Example.COM "}
	if err := validateProvider(p); err != nil || p.AllowedDomains[0] != "example.com" {
		t.Errorf("domains must be normalised: %v %v", err, p.AllowedDomains)
	}
}

func TestValidateEmailAndGroup(t *testing.T) {
	var f domain.FieldErrors
	validateEmail(&f, "email", "a@example.com")
	if len(f) != 0 {
		t.Error("valid email rejected")
	}
	for _, e := range []string{"", "a@b", "a b@c.d", strings.Repeat("a", 320) + "@x.io"} {
		var f domain.FieldErrors
		if validateEmail(&f, "email", e); len(f) == 0 {
			t.Errorf("%q accepted", e)
		}
	}
	var g domain.FieldErrors
	validateGroup(&g, &domain.Group{Name: "ops"}, []string{"123e4567-e89b-12d3-a456-426614174000"},
		[]domain.GroupMapping{{Provider: "corp", ExternalGroup: "ops"}})
	if len(g) != 0 {
		t.Errorf("valid group rejected: %v", g)
	}
	validateGroup(&g, &domain.Group{Name: "Bad Name"}, []string{"nope"}, []domain.GroupMapping{{Provider: "corp"}})
	if len(g) != 3 {
		t.Errorf("want name, members and mappings errors, got %v", g)
	}
}

func TestEtagOf(t *testing.T) {
	a := []domain.Binding{{Role: "r", Members: []domain.Member{{Type: "user", ID: "1"}, {Type: "user", ID: "2"}}}}
	b := []domain.Binding{{Role: "r", Members: []domain.Member{{Type: "user", ID: "2"}, {Type: "user", ID: "1"}}}}
	c := []domain.Binding{{Role: "r", Members: []domain.Member{{Type: "user", ID: "1"}}}}
	if etagOf(a) != etagOf(b) {
		t.Error("etag must not depend on member order")
	}
	if etagOf(a) == etagOf(c) {
		t.Error("etag must change with membership")
	}
}

func TestSmallHelpers(t *testing.T) {
	if emptyNil(nil) != nil || emptyNil(sp("  ")) != nil || *emptyNil(sp(" x ")) != "x" {
		t.Error("emptyNil")
	}
	if nonNil(nil) == nil || len(nonNil([]string{"a"})) != 1 {
		t.Error("nonNil")
	}
	if errText(domain.Errorf(domain.CodeNotFound, "gone")) != "gone" {
		t.Error("errText must prefer the domain detail")
	}
}
