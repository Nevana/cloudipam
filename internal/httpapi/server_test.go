package httpapi

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Nevana/cloudipam/internal/metrics"
)

func TestUIRoutesServeTheAppShell(t *testing.T) {
	web := fstest.MapFS{"index.html": {Data: []byte("<!doctype html>shell")}, "app.js": {Data: []byte("js")}}
	h := New(Config{Web: web, Metrics: metrics.New(nil), Log: slog.New(slog.DiscardHandler)})
	for _, path := range []string{"/dashboard", "/explorer/org/1b4e28ba-2fa1-11d2-883f-0016d3cca427", "/admin/users", "/api/schema/Org", "/activity?action=create", "/app.js"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		want := "shell"
		if path == "/app.js" {
			want = "js"
		}
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("GET %s: %d %q", path, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nope", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /nope: %d, want 404", rec.Code)
	}
}

func TestHSTSOnlyWithSecureCookies(t *testing.T) {
	web := fstest.MapFS{"index.html": {Data: []byte("shell")}}
	for secure, want := range map[bool]string{true: "max-age=31536000", false: ""} {
		h := New(Config{Web: web, Metrics: metrics.New(nil), Log: slog.New(slog.DiscardHandler), SecureCookies: secure})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if got := rec.Header().Get("Strict-Transport-Security"); got != want {
			t.Errorf("secure=%v: HSTS %q, want %q", secure, got, want)
		}
	}
}

func TestRequestLogShowsTheClientIP(t *testing.T) {
	web := fstest.MapFS{"index.html": {Data: []byte("shell")}}
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h := New(Config{Web: web, Metrics: metrics.New(nil), Log: log,
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}})
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "192.0.2.1:5555"
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	h.ServeHTTP(httptest.NewRecorder(), r)
	if !strings.Contains(buf.String(), `"remote":"203.0.113.9"`) {
		t.Errorf("log does not name the client: %s", buf.String())
	}
}
