// Command fakeidp is a minimal OpenID Connect provider for end-to-end tests.
// It implements discovery, the authorization endpoint (auto-approving and
// taking the identity from query parameters), the token endpoint with PKCE
// S256 verification, and JWKS. Never use it outside tests.
//
//	go run ./test/fakeidp -addr 127.0.0.1:9999 -client ipam-test -secret s3cret
//
// /authorize accepts these test-only parameters to shape the ID token:
// login_hint (email), sub, name, groups (comma separated), hd, oid, email_verified.
package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"flag"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type pending struct {
	claims    map[string]any
	challenge string
	clientID  string
	redirect  string
}

func main() {
	addr := flag.String("addr", "127.0.0.1:9999", "listen address")
	clientID := flag.String("client", "ipam-test", "accepted client id")
	secret := flag.String("secret", "s3cret", "accepted client secret")
	flag.Parse()

	issuer := "http://" + *addr
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		log.Fatal(err)
	}
	var mu sync.Mutex
	codes := map[string]pending{}
	b64 := base64.RawURLEncoding

	http.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"issuer":                                issuer,
			"authorization_endpoint":                issuer + "/authorize",
			"token_endpoint":                        issuer + "/token",
			"jwks_uri":                              issuer + "/jwks",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
			"code_challenge_methods_supported":      []string{"S256"},
		})
	})

	http.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"keys": []map[string]any{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
			"n": b64.EncodeToString(key.N.Bytes()),
			"e": b64.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})

	http.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("client_id") != *clientID || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
			http.Error(w, "bad authorization request", http.StatusBadRequest)
			return
		}
		email := q.Get("login_hint")
		claims := map[string]any{
			"sub": orDefault(q.Get("sub"), "sub-"+email), "email": email, "name": q.Get("name"),
			"email_verified": q.Get("email_verified") != "false", "nonce": q.Get("nonce"),
		}
		if g := q.Get("groups"); g != "" {
			claims["groups"] = strings.Split(g, ",")
		}
		if hd := q.Get("hd"); hd != "" {
			claims["hd"] = hd
		}
		if oid := q.Get("oid"); oid != "" {
			claims["oid"] = oid
		}
		code := b64.EncodeToString(randBytes(16))
		mu.Lock()
		codes[code] = pending{claims: claims, challenge: q.Get("code_challenge"), clientID: q.Get("client_id"), redirect: q.Get("redirect_uri")}
		mu.Unlock()
		u, _ := url.Parse(q.Get("redirect_uri"))
		v := u.Query()
		v.Set("code", code)
		v.Set("state", q.Get("state"))
		u.RawQuery = v.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
	})

	http.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		id, sec, ok := r.BasicAuth()
		if !ok {
			id, sec = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
		}
		if id != *clientID || sec != *secret {
			w.WriteHeader(http.StatusUnauthorized)
			writeJSON(w, map[string]string{"error": "invalid_client"})
			return
		}
		mu.Lock()
		p, found := codes[r.PostForm.Get("code")]
		delete(codes, r.PostForm.Get("code"))
		mu.Unlock()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !found || b64.EncodeToString(sum[:]) != p.challenge || r.PostForm.Get("redirect_uri") != p.redirect {
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]string{"error": "invalid_grant"})
			return
		}
		now := time.Now()
		p.claims["iss"], p.claims["aud"] = issuer, p.clientID
		p.claims["iat"], p.claims["exp"] = now.Unix(), now.Add(5*time.Minute).Unix()
		header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1", "typ": "JWT"})
		payload, _ := json.Marshal(p.claims)
		signing := b64.EncodeToString(header) + "." + b64.EncodeToString(payload)
		digest := sha256.Sum256([]byte(signing))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{
			"access_token": b64.EncodeToString(randBytes(16)), "token_type": "Bearer", "expires_in": 300,
			"id_token": signing + "." + b64.EncodeToString(sig),
		})
	})

	log.Printf("fake OIDC provider at %s (client %s)", issuer, *clientID)
	log.Fatal(http.ListenAndServe(*addr, nil))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
