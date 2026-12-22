package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Nevana/cloudIPAM/internal/domain"
)

// fakeIdP serves discovery, JWKS and a token endpoint that returns an ID token
// with the claims in idp.claims (plus iss, aud, exp and the nonce).
type fakeIdP struct {
	*httptest.Server
	key    *rsa.PrivateKey
	claims map[string]any
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIdP{key: key}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": f.URL, "authorization_endpoint": f.URL + "/authorize", "token_endpoint": f.URL + "/token",
			"jwks_uri": f.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
			"n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": f.sign()})
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (f *fakeIdP) sign() string {
	claims := map[string]any{"iss": f.URL, "aud": "client-1", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()}
	for k, v := range f.claims {
		claims[k] = v
	}
	hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1", "typ": "JWT"})
	body, _ := json.Marshal(claims)
	signing := b64(hdr) + "." + b64(body)
	sum := sha256.Sum256([]byte(signing))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum[:])
	return signing + "." + b64(sig)
}

func provider(f *fakeIdP, t *testing.T) *domain.IdentityProvider {
	t.Helper()
	t.Setenv("IPAM_OIDC_TEST_SECRET", "s3cret")
	return &domain.IdentityProvider{ID: "corp", Kind: "oidc", Issuer: &f.URL, ClientID: ptr("client-1"),
		ClientSecretEnv: ptr("IPAM_OIDC_TEST_SECRET"), GroupsClaim: "groups"}
}

func TestAuthURL(t *testing.T) {
	f := newFakeIdP(t)
	o := NewOIDC("https://ipam.example.com/")
	p := provider(f, t)
	got, err := o.AuthURL(context.Background(), p, "st", "no", "verifier-verifier-verifier-verifier-1234")
	if err != nil {
		t.Fatal(err)
	}
	q, _ := url.Parse(got)
	v := q.Query()
	if v.Get("state") != "st" || v.Get("nonce") != "no" || v.Get("code_challenge_method") != "S256" || v.Get("code_challenge") == "" ||
		v.Get("client_id") != "client-1" || v.Get("redirect_uri") != "https://ipam.example.com/v1/auth/oidc/corp/callback" {
		t.Errorf("authorization URL missing a parameter: %s", got)
	}
	if v.Get("hd") != "" {
		t.Error("hd is a Google-only hint")
	}
	if o.RedirectURI("corp") != v.Get("redirect_uri") {
		t.Error("RedirectURI must match the one in the request")
	}
}

func TestExchange(t *testing.T) {
	f := newFakeIdP(t)
	o := NewOIDC("https://ipam.example.com")
	p := provider(f, t)
	ctx := context.Background()
	const verifier = "verifier-verifier-verifier-verifier-1234"
	good := func() map[string]any {
		return map[string]any{"sub": "u1", "nonce": "n1", "email": "a@corp.example", "email_verified": true,
			"name": "Ann", "groups": []string{"ops", "dev"}}
	}

	f.claims = good()
	id, err := o.Exchange(ctx, p, "code", verifier, "n1")
	if err != nil || id.Email != "a@corp.example" || id.Subject != "u1" || len(id.Groups) != 2 {
		t.Fatalf("valid login: %+v %v", id, err)
	}

	for name, tc := range map[string]struct {
		mut   func(map[string]any)
		nonce string
		prov  func(*domain.IdentityProvider)
	}{
		"nonce mismatch":   {nonce: "other"},
		"unverified email": {mut: func(c map[string]any) { c["email_verified"] = false }, nonce: "n1"},
		"no email":         {mut: func(c map[string]any) { delete(c, "email") }, nonce: "n1"},
		"wrong audience":   {mut: func(c map[string]any) { c["aud"] = "someone-else" }, nonce: "n1"},
		"expired":          {mut: func(c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() }, nonce: "n1"},
		"domain not allowed": {nonce: "n1", prov: func(p *domain.IdentityProvider) {
			p.AllowedDomains = []string{"other.example"}
		}},
	} {
		f.claims = good()
		if tc.mut != nil {
			tc.mut(f.claims)
		}
		pp := *p
		if tc.prov != nil {
			tc.prov(&pp)
		}
		if id, err := o.Exchange(ctx, &pp, "code", verifier, tc.nonce); err == nil {
			t.Errorf("%s: accepted %+v", name, id)
		}
	}

	f.claims = good()
	pp := *p
	pp.AllowedDomains = []string{"CORP.example"}
	if _, err := o.Exchange(ctx, &pp, "code", verifier, "n1"); err != nil {
		t.Errorf("the domain check must ignore case: %v", err)
	}
}

func TestExchangeNeedsAConfiguredProvider(t *testing.T) {
	f := newFakeIdP(t)
	p := provider(f, t)
	t.Setenv("IPAM_OIDC_TEST_SECRET", "")
	if _, err := NewOIDC("https://x").AuthURL(context.Background(), p, "s", "n", "v"); err == nil || !strings.Contains(err.Error(), "not fully configured") {
		t.Errorf("missing secret: %v", err)
	}
}

func TestRandomString(t *testing.T) {
	a, b := RandomString(32), RandomString(32)
	if a == b || len(a) < 40 {
		t.Errorf("RandomString must be long and unique: %q %q", a, b)
	}
}
