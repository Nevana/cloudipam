package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/reqctx"
)

func TestSameOrigin(t *testing.T) {
	a := &api{Config: Config{PublicURL: "https://ipam.example.com"}}
	tests := []struct {
		name, origin string
		want         bool
	}{
		{"no origin (API client)", "", true},
		{"same host", "http://app.local", true},
		{"public url", "https://ipam.example.com", true},
		{"public host, other scheme", "http://ipam.example.com", false},
		{"other site", "https://evil.example", false},
		{"unparsable", "http://[::1", false},
	}
	for _, tc := range tests {
		r := httptest.NewRequest(http.MethodPost, "http://app.local/v1/orgs", nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if got := a.sameOrigin(r); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
	// With no public URL configured, a "null" origin (sandboxed frame) must not match the empty host.
	r := httptest.NewRequest(http.MethodPost, "http://app.local/v1/orgs", nil)
	r.Header.Set("Origin", "null")
	if (&api{}).sameOrigin(r) {
		t.Error("Origin: null accepted when no public URL is set")
	}
	if !safeMethod("GET") || !safeMethod("HEAD") || safeMethod("POST") || safeMethod("DELETE") {
		t.Error("safeMethod")
	}
}

func TestBearer(t *testing.T) {
	for h, want := range map[string]string{"Bearer tok": "tok", "bearer  tok ": "tok", "Basic x": "", "Bearer": "", "": ""} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", h)
		if got := bearer(r); got != want {
			t.Errorf("%q: got %q, want %q", h, got, want)
		}
	}
}

func TestSessionCookies(t *testing.T) {
	w := httptest.NewRecorder()
	setSessionCookie(w, "tok", true, time.Hour)
	c := w.Result().Cookies()[0]
	if c.Value != "tok" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 3600 {
		t.Errorf("session cookie: %+v", c)
	}
	w = httptest.NewRecorder()
	clearSessionCookie(w, false)
	if c := w.Result().Cookies()[0]; c.MaxAge >= 0 || c.Value != "" || !c.HttpOnly {
		t.Errorf("clear cookie: %+v", c)
	}
}

func TestIfMatch(t *testing.T) {
	for h, want := range map[string]int64{"": 0, "*": 0, `"7"`: 7, `W/"7"`: 7} {
		r := httptest.NewRequest("PUT", "/", nil)
		r.Header.Set("If-Match", h)
		if got, err := ifMatch(r); err != nil || got != want {
			t.Errorf("%q: got %d, %v; want %d", h, got, err, want)
		}
	}
	for _, h := range []string{`"x"`, `"0"`, `"-3"`} {
		r := httptest.NewRequest("PUT", "/", nil)
		r.Header.Set("If-Match", h)
		if _, err := ifMatch(r); !domain.IsCode(err, domain.CodeMalformed) {
			t.Errorf("%q: want MALFORMED_REQUEST, got %v", h, err)
		}
	}
}

func TestQueryParams(t *testing.T) {
	req := func(q string) *http.Request { return httptest.NewRequest("GET", "/?"+q, nil) }
	if n, err := intParam(req(""), "limit", 50, 1, 500); n != 50 || err != nil {
		t.Errorf("default: %d %v", n, err)
	}
	for _, q := range []string{"limit=0", "limit=501", "limit=x"} {
		if _, err := intParam(req(q), "limit", 50, 1, 500); err == nil {
			t.Errorf("%s accepted", q)
		}
	}
	if b, err := boolParam(req("x=true"), "x"); !b || err != nil {
		t.Error("boolParam true")
	}
	if _, err := boolParam(req("x=maybe"), "x"); err == nil {
		t.Error("boolParam must reject maybe")
	}
	p, err := pageParams(req("limit=10&q=ab&cursor=c"))
	if err != nil || p.Limit != 10 || p.Query != "ab" || p.Cursor != "c" {
		t.Errorf("pageParams: %+v %v", p, err)
	}
	if _, err := pageParams(req("q=" + strings.Repeat("a", 129))); err == nil {
		t.Error("long q accepted")
	}
}

func TestAuditQuery(t *testing.T) {
	q, err := auditQuery(httptest.NewRequest("GET",
		"/?kind=org,block&kind=stage&action=create&since=2026-01-02T03:04:05Z&descendants=false&resource_id=ABC", nil))
	if err != nil || len(q.Kinds) != 3 || q.Descendants || q.Since == nil || q.Until != nil || q.ResourceID != "abc" || q.Limit != 50 {
		t.Errorf("got %+v, %v", q, err)
	}
	for _, bad := range []string{"since=yesterday", "until=x", "descendants=maybe", "limit=9999"} {
		if _, err := auditQuery(httptest.NewRequest("GET", "/?"+bad, nil)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestAuditStreamOutlivesWriteTimeout(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = streamAudit(w, func(emit func(*domain.AuditEvent) error) error {
			for range 3 {
				if err := emit(&domain.AuditEvent{}); err != nil {
					return err
				}
				w.(http.Flusher).Flush()
				time.Sleep(150 * time.Millisecond)
			}
			return nil
		})
	}))
	srv.Config.WriteTimeout = 200 * time.Millisecond
	srv.Start()
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if n := strings.Count(string(body), "\n"); err != nil || n != 4 { // 3 events and the status line
		t.Fatalf("stream cut off: %d lines, err %v", n, err)
	}
}

func TestDecodeIsStrict(t *testing.T) {
	var v struct{ A int }
	body := func(s string) *http.Request { return httptest.NewRequest("POST", "/", strings.NewReader(s)) }
	if err := decode(httptest.NewRecorder(), body(`{"A":1}`), &v); err != nil || v.A != 1 {
		t.Fatalf("valid body: %v", err)
	}
	for _, s := range []string{`{"B":1}`, `{"A":1}{"A":2}`, `{`, ``} {
		if err := decode(httptest.NewRecorder(), body(s), &v); !domain.IsCode(err, domain.CodeMalformed) {
			t.Errorf("%q: want MALFORMED_REQUEST, got %v", s, err)
		}
	}
}

func TestPathID(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.SetPathValue("id", "123E4567-E89B-12D3-A456-426614174000")
	if id, err := pathID(r, "id", domain.LevelOrg); err != nil || id != "123e4567-e89b-12d3-a456-426614174000" {
		t.Errorf("got %q %v", id, err)
	}
	r.SetPathValue("id", "nope")
	if _, err := pathID(r, "id", domain.LevelOrg); !domain.IsCode(err, domain.CodeNotFound) {
		t.Errorf("non-UUID must be 404, got %v", err)
	}
}

func TestWriteProblem(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := httptest.NewRequest("GET", "/v1/orgs/x", nil).WithContext(reqctx.WithRequestID(t.Context(), "req-1"))
	for _, tc := range []struct {
		err    error
		status int
		code   domain.Code
	}{
		{domain.NotFound(domain.LevelOrg, "x"), http.StatusNotFound, domain.CodeNotFound},
		{domain.Errorf(domain.CodePermissionDenied, "no"), http.StatusForbidden, domain.CodePermissionDenied},
		{io.ErrUnexpectedEOF, http.StatusInternalServerError, domain.CodeInternal}, // must not leak the cause
	} {
		w := httptest.NewRecorder()
		writeProblem(w, r, log, tc.err)
		var p Problem
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		if w.Code != tc.status || p.Code != tc.code || p.RequestID != "req-1" || p.Instance != "/v1/orgs/x" ||
			w.Header().Get("Content-Type") != "application/problem+json" || strings.Contains(p.Detail, "EOF") {
			t.Errorf("%v: status %d body %+v", tc.err, w.Code, p)
		}
	}
}

func TestSetETag(t *testing.T) {
	w := httptest.NewRecorder()
	setETag(w, domain.Meta{Revision: 4})
	if w.Header().Get("ETag") != `"4"` {
		t.Errorf("ETag = %q", w.Header().Get("ETag"))
	}
	w = httptest.NewRecorder()
	setETag(w, struct{}{})
	if w.Header().Get("ETag") != "" {
		t.Error("no Rev, no ETag")
	}
}
