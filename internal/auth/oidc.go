package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/Nevana/cloudIPAM/internal/domain"
)

// Identity is what a federated sign-in tells us about the user.
type Identity struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	HostedDomain  string
	Groups        []string
	// LinkByEmail: an unlinked pre-created account may be bound to this sign-in
	// by email. False for Entra unless the token says the user is a tenant member.
	LinkByEmail   bool
	GroupsOverage bool // Entra sends a Graph link instead of groups when there are too many
}

// OIDC is a relying party for any number of configured providers. Discovery
// documents and JWKS are cached per provider revision.
type OIDC struct {
	publicURL string
	client    *http.Client

	mu      sync.Mutex
	entries map[string]*oidcEntry
}

type oidcEntry struct {
	revision int64
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
}

func NewOIDC(publicURL string) *OIDC {
	return &OIDC{
		publicURL: strings.TrimRight(publicURL, "/"),
		client:    &http.Client{Timeout: 10 * time.Second},
		entries:   map[string]*oidcEntry{},
	}
}

// Issuer returns the OIDC issuer for a provider: Google's is fixed, Entra's is
// derived from the tenant, generic providers configure it explicitly.
func Issuer(p *domain.IdentityProvider) string {
	if p.Issuer != nil && *p.Issuer != "" {
		return strings.TrimRight(*p.Issuer, "/")
	}
	switch p.Kind {
	case "google":
		return "https://accounts.google.com"
	case "entra":
		if p.TenantID != nil {
			return "https://login.microsoftonline.com/" + *p.TenantID + "/v2.0"
		}
	case "gitlab":
		return "https://gitlab.com"
	}
	return ""
}

// RedirectURI is the callback URL to register at the IdP.
func (o *OIDC) RedirectURI(providerID string) string {
	return o.publicURL + "/v1/auth/oidc/" + providerID + "/callback"
}

// SecretConfigured reports whether the provider's client secret env var is set.
func SecretConfigured(p *domain.IdentityProvider) bool {
	return p.ClientSecretEnv != nil && os.Getenv(*p.ClientSecretEnv) != ""
}

func (o *OIDC) entry(ctx context.Context, p *domain.IdentityProvider) (*oidcEntry, error) {
	o.mu.Lock()
	e, ok := o.entries[p.ID]
	o.mu.Unlock()
	if ok && e.revision == p.Revision {
		return e, nil
	}
	if p.ClientID == nil || !SecretConfigured(p) {
		return nil, fmt.Errorf("provider %s is not fully configured (client id or secret env %s missing)", p.ID, deref(p.ClientSecretEnv))
	}
	issuer := Issuer(p)
	if issuer == "" {
		return nil, fmt.Errorf("provider %s has no issuer", p.ID)
	}
	prov, err := oidc.NewProvider(oidc.ClientContext(ctx, o.client), issuer)
	if err != nil {
		return nil, fmt.Errorf("discover %s: %w", issuer, err)
	}
	e = &oidcEntry{
		revision: p.Revision,
		oauth: oauth2.Config{
			ClientID:     *p.ClientID,
			ClientSecret: os.Getenv(*p.ClientSecretEnv),
			Endpoint:     prov.Endpoint(),
			RedirectURL:  o.RedirectURI(p.ID),
			Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
		},
		verifier: prov.Verifier(&oidc.Config{ClientID: *p.ClientID}),
	}
	o.mu.Lock()
	o.entries[p.ID] = e
	o.mu.Unlock()
	return e, nil
}

// AuthURL builds the authorization request (code flow + PKCE S256 + nonce).
func (o *OIDC) AuthURL(ctx context.Context, p *domain.IdentityProvider, state, nonce, verifier string) (string, error) {
	e, err := o.entry(ctx, p)
	if err != nil {
		return "", err
	}
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce),
		oauth2.SetAuthURLParam("prompt", "select_account")}
	if p.Kind == "google" && len(p.AllowedDomains) == 1 {
		opts = append(opts, oauth2.SetAuthURLParam("hd", p.AllowedDomains[0]))
	}
	return e.oauth.AuthCodeURL(state, opts...), nil
}

// Exchange redeems the code, verifies the ID token and extracts the identity.
func (o *OIDC) Exchange(ctx context.Context, p *domain.IdentityProvider, code, verifier, nonce string) (*Identity, error) {
	e, err := o.entry(ctx, p)
	if err != nil {
		return nil, err
	}
	ctx = oidc.ClientContext(ctx, o.client)
	tok, err := e.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("code exchange: %w", err)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return nil, errors.New("token response has no id_token")
	}
	idt, err := e.verifier.Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("verify id_token: %w", err)
	}
	if idt.Nonce != nonce {
		return nil, errors.New("id_token nonce mismatch")
	}
	var claims map[string]any
	if err := idt.Claims(&claims); err != nil {
		return nil, err
	}
	id := identityFromClaims(p, idt.Subject, claims)
	if err := checkIdentity(p, id); err != nil {
		return nil, err
	}
	return id, nil
}

// identityFromClaims applies provider-specific claim conventions.
func identityFromClaims(p *domain.IdentityProvider, sub string, c map[string]any) *Identity {
	str := func(k string) string { s, _ := c[k].(string); return s }
	id := &Identity{Subject: sub, Email: str("email"), Name: str("name"), HostedDomain: str("hd")}
	if v, ok := c["email_verified"].(bool); ok {
		id.EmailVerified = v
	}
	id.LinkByEmail = true
	switch p.Kind {
	case "entra":
		// oid is the stable user id within the tenant; sub is per application.
		if oid := str("oid"); oid != "" {
			id.Subject = oid
		}
		if id.Email == "" {
			id.Email = str("preferred_username")
		}
		// Entra does not verify the email claim, and a guest can carry any
		// address. Only a member (optional claim acct = 0) may be linked by email;
		// otherwise an admin pre-creates the user with the oid as external_subject.
		id.EmailVerified = true
		acct, ok := c["acct"].(float64)
		id.LinkByEmail = ok && acct == 0
		if names, ok := c["_claim_names"].(map[string]any); ok {
			_, id.GroupsOverage = names["groups"]
		}
	}
	claim := p.GroupsClaim
	if claim == "" {
		claim = "groups"
	}
	switch v := c[claim].(type) {
	case []any:
		for _, g := range v {
			if s, ok := g.(string); ok && s != "" {
				id.Groups = append(id.Groups, s)
			}
		}
	case string:
		id.Groups = []string{v}
	}
	return id
}

// checkIdentity enforces e-mail verification and the domain allow-list.
func checkIdentity(p *domain.IdentityProvider, id *Identity) error {
	if id.Subject == "" || id.Email == "" {
		return errors.New("identity provider did not return a subject and email")
	}
	if !id.EmailVerified {
		return errors.New("email address is not verified at the identity provider")
	}
	if len(p.AllowedDomains) == 0 {
		return nil
	}
	domainOf := strings.ToLower(id.Email[strings.LastIndex(id.Email, "@")+1:])
	if p.Kind == "google" {
		// For Google Workspace the hd claim is authoritative; consumer
		// accounts have none.
		domainOf = strings.ToLower(id.HostedDomain)
	}
	if !slices.Contains(lowerAll(p.AllowedDomains), domainOf) {
		return fmt.Errorf("domain %q is not allowed for this provider", domainOf)
	}
	return nil
}

// ValidIssuerURL requires https, except for localhost (development and tests).
func ValidIssuerURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return false
	}
	host := u.Hostname()
	return u.Scheme == "https" || (u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1"))
}

func lowerAll(ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = strings.ToLower(s)
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
