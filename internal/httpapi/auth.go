package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/iam"
	"github.com/Nevana/cloudipam/internal/reqctx"
)

const sessionCookie = "ipam_session"

// authenticate resolves the caller from "Authorization: Bearer <token>" or the
// session cookie. It never rejects by itself, except a bad bearer token
// (401) and cross-origin writes made with the cookie (403); routes decide
// whether a principal is required.
func (a *api) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, orig *http.Request) {
		if orig.URL.Path == "/metrics" { // its bearer token is IPAM_METRICS_TOKEN, see metricsAuth
			next.ServeHTTP(w, orig)
			return
		}
		ctx := reqctx.WithCache(orig.Context())
		r := orig.WithContext(ctx)
		// ServeMux records the matched pattern on the request it receives;
		// hand it back to the outer middleware for the route metric label.
		defer func() { orig.Pattern = r.Pattern }()

		token, viaCookie := bearer(r), false
		if token == "" {
			if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
				token, viaCookie = c.Value, true
			}
		}
		if token == "" {
			next.ServeHTTP(w, r)
			return
		}
		p, err := a.IAM.Authenticate(ctx, token)
		if err != nil {
			writeProblem(w, r, a.Log, err)
			return
		}
		if p == nil {
			if viaCookie {
				clearSessionCookie(w, a.SecureCookies)
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			writeProblem(w, r, a.Log, domain.Errorf(domain.CodeUnauthenticated, "token is invalid, expired or revoked"))
			return
		}
		if viaCookie && !safeMethod(r.Method) && !a.sameOrigin(r) {
			writeProblem(w, r, a.Log, domain.Errorf(domain.CodePermissionDenied, "cross-origin request rejected"))
			return
		}
		if p.MFASetupRequired && !strings.HasPrefix(r.URL.Path, "/v1/auth/") {
			writeProblem(w, r, a.Log, domain.Errorf(domain.CodeMFARequired, "set up two-factor sign-in under /v1/auth/mfa/totp first"))
			return
		}
		if p.Demo && !demoAllows(r) {
			writeProblem(w, r, a.Log, domain.Errorf(domain.CodeDemoRestricted, "the demo account is read-only"))
			return
		}
		r = r.WithContext(reqctx.WithPrincipal(ctx, p))
		next.ServeHTTP(w, r)
	})
}

// demoAllows lists what the shared demo account may send besides reads: signing
// in and out, checks that change nothing, and its own short-lived API tokens.
// Everything else is refused here, so a new endpoint is closed by default.
func demoAllows(r *http.Request) bool {
	if safeMethod(r.Method) {
		return true
	}
	switch r.Method + " " + r.URL.Path {
	case "POST /v1/auth/demo", "POST /v1/auth/login", "POST /v1/auth/login/mfa", "POST /v1/auth/logout",
		"POST /v1/iam/test-permissions", "POST /v1/validate/cidr", "POST /v1/iam/tokens":
		return true
	}
	return r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/iam/tokens/")
}

// startSession sets the cookie for a finished sign-in and answers with the user.
func (a *api) startSession(w http.ResponseWriter, res *iam.LoginResult, remember bool) error {
	ttl := iam.SessionTTL
	if remember {
		ttl = iam.RememberTTL
	}
	setSessionCookie(w, res.Token, a.SecureCookies, ttl)
	return writeJSON(w, http.StatusOK, domain.Me{User: res.User, AuthMethod: "session", Demo: res.Demo})
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// sameOrigin accepts requests without an Origin header (non-browser clients)
// and browser requests from this host or the configured public URL.
func (a *api) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Host == r.Host {
		return true
	}
	pub, err := url.Parse(a.PublicURL)
	return err == nil && pub.Host != "" && pub.Host == u.Host && pub.Scheme == u.Scheme
}

// requireAuth turns a handler into one that needs a principal.
func requireAuth(fn apiFunc) apiFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		if reqctx.Principal(r.Context()) == nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="cloudipam"`)
			return domain.Errorf(domain.CodeUnauthenticated, "sign in or send an API token")
		}
		return fn(w, r)
	}
}

//nolint:gosec // Secure is taken from config; SameSite and HttpOnly are always set
func setSessionCookie(w http.ResponseWriter, token string, secure bool, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, Secure: secure,
		SameSite: http.SameSiteLaxMode, MaxAge: int(ttl / time.Second),
	})
}

//nolint:gosec // Secure is taken from config; SameSite and HttpOnly are always set
func clearSessionCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: secure,
		SameSite: http.SameSiteLaxMode, MaxAge: -1})
}

// clientIP is the caller's address. X-Forwarded-For is believed only when the
// connection comes from a trusted proxy; then the rightmost entry that is not
// itself a trusted proxy wins, since a client can only add entries on the left.
func clientIP(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	isTrusted := func(s string) bool {
		ip, err := netip.ParseAddr(strings.TrimSpace(s))
		return err == nil && slices.ContainsFunc(trusted, func(p netip.Prefix) bool { return p.Contains(ip.Unmap()) })
	}
	if !isTrusted(host) {
		return host
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		if h := strings.TrimSpace(hops[i]); h != "" && !isTrusted(h) {
			if _, err := netip.ParseAddr(h); err == nil {
				return h
			}
			break
		}
	}
	return host
}

// metricsAuth optionally protects /metrics with a static bearer token.
func metricsAuth(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(bearer(r)), []byte(token)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ─── Routes ─────────────────────────────────────────────────────────────────

func (a *api) routeAuth(pub, h func(string, apiFunc)) {
	s := a.IAM
	pub("GET /v1/auth/providers", func(w http.ResponseWriter, r *http.Request) error {
		ps, err := s.PublicProviders(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, map[string]any{"items": ps})
	})
	pub("POST /v1/auth/login", func(w http.ResponseWriter, r *http.Request) error {
		var in domain.LoginRequest
		if err := decode(w, r, &in); err != nil {
			return err
		}
		res, err := s.Login(r.Context(), in, clientIP(r, a.TrustedProxies), len(a.TrustedProxies) > 0)
		if err != nil {
			return err
		}
		if res.Challenge != "" {
			return writeJSON(w, http.StatusOK, map[string]any{"mfa_required": true, "challenge": res.Challenge})
		}
		return a.startSession(w, res, in.Remember)
	})
	pub("POST /v1/auth/login/mfa", func(w http.ResponseWriter, r *http.Request) error {
		var in domain.MFALoginRequest
		if err := decode(w, r, &in); err != nil {
			return err
		}
		res, err := s.LoginMFA(r.Context(), in, clientIP(r, a.TrustedProxies), len(a.TrustedProxies) > 0)
		if err != nil {
			return err
		}
		return a.startSession(w, res, in.Remember)
	})
	// The answer never tells whether the account exists.
	pub("POST /v1/auth/password-reset", func(w http.ResponseWriter, r *http.Request) error {
		var in domain.PasswordResetRequest
		if err := decode(w, r, &in); err != nil {
			return err
		}
		if err := s.RequestPasswordReset(r.Context(), in, clientIP(r, a.TrustedProxies)); err != nil {
			return err
		}
		w.WriteHeader(http.StatusAccepted)
		return nil
	})
	pub("POST /v1/auth/password-reset/confirm", func(w http.ResponseWriter, r *http.Request) error {
		var in domain.PasswordResetConfirm
		if err := decode(w, r, &in); err != nil {
			return err
		}
		if err := s.ConfirmPasswordReset(r.Context(), in, clientIP(r, a.TrustedProxies), len(a.TrustedProxies) > 0); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	pub("POST /v1/auth/demo", func(w http.ResponseWriter, r *http.Request) error {
		res, err := s.DemoLogin(r.Context(), clientIP(r, a.TrustedProxies))
		if err != nil {
			return err
		}
		return a.startSession(w, res, false)
	})
	h("GET /v1/auth/mfa", func(w http.ResponseWriter, r *http.Request) error {
		st, err := s.MFAStatus(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, st)
	})
	h("POST /v1/auth/mfa/totp", func(w http.ResponseWriter, r *http.Request) error {
		setup, err := s.BeginTOTP(r.Context())
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		return writeJSON(w, http.StatusOK, setup)
	})
	h("POST /v1/auth/mfa/totp/confirm", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Code string `json:"code"`
		}
		if err := decode(w, r, &in); err != nil {
			return err
		}
		codes, err := s.ConfirmTOTP(r.Context(), in.Code)
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		return writeJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
	})
	h("POST /v1/auth/logout", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.Logout(r.Context()); err != nil {
			return err
		}
		clearSessionCookie(w, a.SecureCookies)
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	// /v1/auth/session is /v1/auth/me for a page that may not be signed in
	// yet: 204 instead of a 401 that the browser logs as an error.
	pub("GET /v1/auth/session", func(w http.ResponseWriter, r *http.Request) error {
		if reqctx.Principal(r.Context()) == nil {
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		me, err := s.Me(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, me)
	})
	h("GET /v1/auth/me", func(w http.ResponseWriter, r *http.Request) error {
		me, err := s.Me(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, me)
	})
	// The caller's own dashboard layout; no IAM binding applies, it is per user.
	h("GET /v1/auth/dashboard", func(w http.ResponseWriter, r *http.Request) error {
		l, def, err := s.Dashboard(r.Context())
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "private, no-store")
		return writeJSON(w, http.StatusOK, map[string]any{"layout": l, "default": def})
	})
	h("PUT /v1/auth/dashboard", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Layout []domain.DashboardPanel `json:"layout"`
		}
		if err := decode(w, r, &in); err != nil {
			return err
		}
		if err := s.SetDashboard(r.Context(), in.Layout); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	h("POST /v1/auth/password", func(w http.ResponseWriter, r *http.Request) error {
		var in domain.PasswordChange
		if err := decode(w, r, &in); err != nil {
			return err
		}
		if err := s.ChangePassword(r.Context(), in); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	pub("GET /v1/auth/oidc/{providerId}/login", func(w http.ResponseWriter, r *http.Request) error {
		u, err := s.BeginOIDC(r.Context(), r.PathValue("providerId"), r.URL.Query().Get("redirect"))
		if err != nil {
			http.Redirect(w, r, "/?login_error="+url.QueryEscape(errText(err)), http.StatusFound)
			return nil
		}
		http.Redirect(w, r, u, http.StatusFound) //nolint:gosec // u is the configured IdP authorize URL
		return nil
	})
	pub("GET /v1/auth/oidc/{providerId}/callback", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		if e := q.Get("error"); e != "" {
			msg := e
			if d := q.Get("error_description"); d != "" {
				msg += ": " + d
			}
			http.Redirect(w, r, "/?login_error="+url.QueryEscape("identity provider: "+msg), http.StatusFound)
			return nil
		}
		token, redirect, err := s.CompleteOIDC(r.Context(), r.PathValue("providerId"), q.Get("state"), q.Get("code"))
		if err != nil {
			http.Redirect(w, r, "/?login_error="+url.QueryEscape(errText(err)), http.StatusFound)
			return nil
		}
		setSessionCookie(w, token, a.SecureCookies, iam.SessionTTL)
		http.Redirect(w, r, redirect, http.StatusFound) //nolint:gosec // redirect went through SafeRedirect in BeginOIDC
		return nil
	})
}

func errText(err error) string {
	if e, ok := domain.AsError(err); ok {
		return e.Detail
	}
	return "sign-in failed"
}

func (a *api) routeIAM(h func(string, apiFunc)) {
	s := a.IAM
	// Tokens (always the caller's own)
	h("GET /v1/iam/tokens", func(w http.ResponseWriter, r *http.Request) error {
		ts, err := s.ListTokens(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, map[string]any{"items": ts})
	})
	h("POST /v1/iam/tokens", create(func(ctx context.Context, _ string, in domain.TokenCreate) (*domain.APIToken, error) {
		return s.CreateToken(ctx, in)
	}, "", "", func(t *domain.APIToken) string { return "/v1/iam/tokens/" + t.ID }))
	h("DELETE /v1/iam/tokens/{tokenId}", func(w http.ResponseWriter, r *http.Request) error {
		id := r.PathValue("tokenId")
		if !domain.IsUUID(id) {
			return domain.Errorf(domain.CodeNotFound, "token %q not found", id)
		}
		if err := s.RevokeToken(r.Context(), id); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})

	// Service accounts (super admins only)
	h("GET /v1/iam/service-accounts", func(w http.ResponseWriter, r *http.Request) error {
		p, err := pageParams(r)
		if err != nil {
			return err
		}
		page, err := s.ListServiceAccounts(r.Context(), p)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, page)
	})
	h("POST /v1/iam/service-accounts", create(func(ctx context.Context, _ string, in domain.ServiceAccountCreate) (*domain.ServiceAccount, error) {
		return s.CreateServiceAccount(ctx, in)
	}, "", "", func(a *domain.ServiceAccount) string { return "/v1/iam/service-accounts/" + a.ID }))
	h("GET /v1/iam/service-accounts/{accountId}", get("accountId", "service account", s.GetServiceAccount))
	h("PATCH /v1/iam/service-accounts/{accountId}", update("accountId", "service account", s.UpdateServiceAccount))
	h("DELETE /v1/iam/service-accounts/{accountId}", remove("accountId", "service account", func(ctx context.Context, id string, _ int64, _ bool) error {
		return s.DeleteServiceAccount(ctx, id)
	}))
	h("GET /v1/iam/service-accounts/{accountId}/tokens", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "accountId", "service account")
		if err != nil {
			return err
		}
		ts, err := s.ListServiceAccountTokens(r.Context(), id)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, map[string]any{"items": ts})
	})
	h("POST /v1/iam/service-accounts/{accountId}/tokens", create(s.CreateServiceAccountToken, "accountId", "service account",
		func(t *domain.APIToken) string { return "/v1/iam/tokens/" + t.ID }))
	h("DELETE /v1/iam/service-accounts/{accountId}/tokens/{tokenId}", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "accountId", "service account")
		if err != nil {
			return err
		}
		tid := r.PathValue("tokenId")
		if !domain.IsUUID(tid) {
			return domain.Errorf(domain.CodeNotFound, "token %q not found", tid)
		}
		if err := s.RevokeServiceAccountToken(r.Context(), id, tid); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})

	// Users
	h("GET /v1/iam/users", func(w http.ResponseWriter, r *http.Request) error {
		p, err := pageParams(r)
		if err != nil {
			return err
		}
		page, err := s.ListUsers(r.Context(), p, r.URL.Query().Get("provider"))
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, page)
	})
	h("POST /v1/iam/users", create(func(ctx context.Context, _ string, in domain.UserCreate) (*domain.User, error) {
		return s.CreateUser(ctx, in)
	}, "", "", func(u *domain.User) string { return "/v1/iam/users/" + u.ID }))
	h("GET /v1/iam/users/{userId}", get("userId", "user", s.GetUser))
	h("PATCH /v1/iam/users/{userId}", update("userId", "user", s.UpdateUser))
	h("POST /v1/iam/users/{userId}/invite", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "userId", "user")
		if err != nil {
			return err
		}
		u, err := s.InviteUser(r.Context(), id)
		if err != nil {
			return err
		}
		setETag(w, u)
		return writeJSON(w, http.StatusOK, u)
	})
	h("DELETE /v1/iam/users/{userId}/mfa", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "userId", "user")
		if err != nil {
			return err
		}
		if err := s.ResetMFA(r.Context(), id); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	h("DELETE /v1/iam/users/{userId}", remove("userId", "user", func(ctx context.Context, id string, _ int64, _ bool) error {
		return s.DeleteUser(ctx, id)
	}))

	// Groups
	h("GET /v1/iam/groups", func(w http.ResponseWriter, r *http.Request) error {
		gs, err := s.ListGroups(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, map[string]any{"items": gs})
	})
	h("POST /v1/iam/groups", create(func(ctx context.Context, _ string, in domain.GroupCreate) (*domain.Group, error) {
		return s.CreateGroup(ctx, in)
	}, "", "", func(g *domain.Group) string { return "/v1/iam/groups/" + g.ID }))
	h("GET /v1/iam/groups/{groupId}", get("groupId", "group", s.GetGroup))
	h("PATCH /v1/iam/groups/{groupId}", update("groupId", "group", s.UpdateGroup))
	h("DELETE /v1/iam/groups/{groupId}", remove("groupId", "group", func(ctx context.Context, id string, _ int64, _ bool) error {
		return s.DeleteGroup(ctx, id)
	}))

	// Identity providers
	h("GET /v1/iam/identity-providers", func(w http.ResponseWriter, r *http.Request) error {
		ps, err := s.ListProviders(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, map[string]any{"items": ps})
	})
	h("POST /v1/iam/identity-providers", create(func(ctx context.Context, _ string, in domain.ProviderCreate) (*domain.IdentityProvider, error) {
		return s.CreateProvider(ctx, in)
	}, "", "", func(p *domain.IdentityProvider) string { return "/v1/iam/identity-providers/" + p.ID }))
	h("GET /v1/iam/identity-providers/{providerId}", func(w http.ResponseWriter, r *http.Request) error {
		p, err := s.GetProvider(r.Context(), r.PathValue("providerId"))
		if err != nil {
			return err
		}
		setETag(w, p)
		return writeJSON(w, http.StatusOK, p)
	})
	h("PATCH /v1/iam/identity-providers/{providerId}", slugUpdate("providerId", s.UpdateProvider))
	h("DELETE /v1/iam/identity-providers/{providerId}", slugDelete("providerId", func(ctx context.Context, id string, _ int64) error {
		return s.DeleteProvider(ctx, id)
	}))

	// Roles, policies, permission checks
	h("GET /v1/iam/roles", func(w http.ResponseWriter, r *http.Request) error {
		rs, err := s.ListRoles(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, map[string]any{"items": rs})
	})
	h("POST /v1/iam/roles", func(w http.ResponseWriter, r *http.Request) error {
		var in domain.RoleCreate
		if err := decode(w, r, &in); err != nil {
			return err
		}
		role, err := s.CreateRole(r.Context(), in)
		if err != nil {
			return err
		}
		w.Header().Set("Location", "/v1/iam/roles/"+role.ID)
		return writeJSON(w, http.StatusCreated, role)
	})
	h("GET /v1/iam/roles/{roleId}", func(w http.ResponseWriter, r *http.Request) error {
		role, err := s.GetRole(r.Context(), r.PathValue("roleId"))
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, role)
	})
	h("PATCH /v1/iam/roles/{roleId}", func(w http.ResponseWriter, r *http.Request) error {
		var in domain.RoleUpdate
		if err := decode(w, r, &in); err != nil {
			return err
		}
		role, err := s.UpdateRole(r.Context(), r.PathValue("roleId"), in)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, role)
	})
	h("DELETE /v1/iam/roles/{roleId}", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.DeleteRole(r.Context(), r.PathValue("roleId")); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	h("GET /v1/iam/permissions", func(w http.ResponseWriter, r *http.Request) error {
		ps, err := s.ListPermissions(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, map[string]any{"items": ps})
	})
	h("GET /v1/iam/policy", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		pol, err := s.GetPolicy(r.Context(), domain.ResourceRef{Kind: domain.Level(q.Get("resource_kind")), ID: q.Get("resource_id")})
		if err != nil {
			return err
		}
		w.Header().Set("ETag", `"`+pol.Etag+`"`)
		return writeJSON(w, http.StatusOK, pol)
	})
	h("PUT /v1/iam/policy", func(w http.ResponseWriter, r *http.Request) error {
		var in domain.PolicyUpdate
		if err := decode(w, r, &in); err != nil {
			return err
		}
		pol, err := s.SetPolicy(r.Context(), in)
		if err != nil {
			return err
		}
		w.Header().Set("ETag", `"`+pol.Etag+`"`)
		return writeJSON(w, http.StatusOK, pol)
	})
	h("POST /v1/iam/test-permissions", func(w http.ResponseWriter, r *http.Request) error {
		var in domain.TestPermissionsRequest
		if err := decode(w, r, &in); err != nil {
			return err
		}
		res, err := s.TestPermissions(r.Context(), in)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, res)
	})
}

// ─── Audit history ──────────────────────────────────────────────────────────

func auditQuery(r *http.Request) (domain.AuditQuery, error) {
	q := r.URL.Query()
	limit, err := intParam(r, "limit", 50, 1, 500)
	if err != nil {
		return domain.AuditQuery{}, err
	}
	desc := true
	if v := q.Get("descendants"); v != "" {
		if desc, err = strconv.ParseBool(v); err != nil {
			return domain.AuditQuery{}, malformed("descendants must be true or false")
		}
	}
	list := func(name string) []string {
		var out []string
		for _, v := range q[name] {
			for _, p := range strings.Split(v, ",") {
				if p = strings.TrimSpace(p); p != "" {
					out = append(out, p)
				}
			}
		}
		return out
	}
	when := func(name string) (*time.Time, error) {
		v := q.Get(name)
		if v == "" {
			return nil, nil
		}
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return nil, malformed("%s must be an RFC 3339 timestamp", name)
		}
		return &t, nil
	}
	out := domain.AuditQuery{
		ResourceKind: q.Get("resource_kind"), ResourceID: strings.ToLower(q.Get("resource_id")), Descendants: desc,
		Kinds: list("kind"), Actions: list("action"), Actor: q.Get("actor"), RequestID: q.Get("request_id"),
		Query: q.Get("q"), Limit: limit, Cursor: q.Get("cursor"),
	}
	if out.Since, err = when("since"); err != nil {
		return out, err
	}
	out.Until, err = when("until")
	return out, err
}

// streamAudit writes events as NDJSON and ends with one status line, so a client
// can tell a cut file from a complete one. The server's write timeout is lifted
// for this response. A failure before the first event is a normal error response.
func streamAudit(w http.ResponseWriter, run func(emit func(*domain.AuditEvent) error) error) error {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="ipam-audit.ndjson"`)
	enc := json.NewEncoder(w)
	started := false
	err := run(func(e *domain.AuditEvent) error {
		started = true
		return enc.Encode(e)
	})
	if err != nil && !started {
		w.Header().Del("Content-Disposition")
		return err
	}
	if err != nil {
		return enc.Encode(map[string]string{"export": "failed", "error": "stream interrupted"})
	}
	return enc.Encode(map[string]string{"export": "complete"})
}

func (a *api) routeAudit(h func(string, apiFunc)) {
	s := a.Service
	h("GET /v1/audit", func(w http.ResponseWriter, r *http.Request) error {
		q, err := auditQuery(r)
		if err != nil {
			return err
		}
		page, err := s.ListAudit(r.Context(), q)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, page)
	})
	h("GET /v1/audit/export", func(w http.ResponseWriter, r *http.Request) error {
		q, err := auditQuery(r)
		if err != nil {
			return err
		}
		return streamAudit(w, func(emit func(*domain.AuditEvent) error) error {
			return s.ExportAudit(r.Context(), q, emit)
		})
	})
	h("GET /v1/audit/{eventId}", func(w http.ResponseWriter, r *http.Request) error {
		id, err := strconv.ParseInt(r.PathValue("eventId"), 10, 64)
		if err != nil || id < 1 {
			return domain.Errorf(domain.CodeNotFound, "audit event %q not found", r.PathValue("eventId"))
		}
		e, err := s.GetAudit(r.Context(), id)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, e)
	})
}
