package httpapi

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Nevana/cloudipam/internal/metrics"
)

func TestParseRate(t *testing.T) {
	if r, err := ParseRate("20/s,100"); err != nil || r != (Rate{20, 100}) {
		t.Errorf("got %v, %v", r, err)
	}
	for _, bad := range []string{"", "20", "20/s", "0/s,1", "x/s,1", "1/s,0"} {
		if _, err := ParseRate(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestLimiterRefillsAndEvicts(t *testing.T) {
	l := newLimiter(Rate{PerSec: 1, Burst: 5})
	now := time.Unix(1000, 0)
	if ok, left, _ := l.take("a", 5, now); !ok || left != 0 {
		t.Fatalf("first take: %v %d", ok, left)
	}
	ok, _, wait := l.take("a", 1, now)
	if ok || wait != time.Second {
		t.Fatalf("empty bucket: ok=%v wait=%v", ok, wait)
	}
	if ok, _, _ := l.take("a", 1, now.Add(time.Second)); !ok {
		t.Error("no token after a second")
	}
	l.take("b", 1, now.Add(2*time.Minute)) // sweeps "a", which has refilled
	if _, ok := l.m["a"]; ok || len(l.m) != 1 {
		t.Errorf("idle bucket kept: %v", l.m)
	}
}

func TestRateLimitByClientIP(t *testing.T) {
	web := fstest.MapFS{"index.html": {Data: []byte("shell")}}
	h := New(Config{Web: web, Metrics: metrics.New(nil), Log: slog.New(slog.DiscardHandler),
		RateLimit:      &RateLimit{IP: Rate{1, 2}, Principal: Rate{1, 2}},
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}})
	do := func(path, remote, xff string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	// An untrusted peer cannot change its bucket with X-Forwarded-For.
	for i, xff := range []string{"1.1.1.1", "2.2.2.2", "3.3.3.3"} {
		rec := do("/v1/nope", "198.51.100.7:1", xff)
		if want := map[bool]int{true: 429, false: 404}[i == 2]; rec.Code != want {
			t.Fatalf("request %d: %d, want %d", i, rec.Code, want)
		}
		if i == 2 && (rec.Header().Get("Retry-After") == "" || rec.Header().Get("Content-Type") != "application/problem+json") {
			t.Errorf("429 headers: %v", rec.Header())
		}
	}
	// Behind a trusted proxy each forwarded client has its own bucket.
	for _, xff := range []string{"1.1.1.1", "2.2.2.2"} {
		if rec := do("/v1/nope", "192.0.2.1:1", xff); rec.Code != 404 || rec.Header().Get("RateLimit-Limit") != "2" {
			t.Errorf("client %s: %d %v", xff, rec.Code, rec.Header())
		}
	}
	// Probes and the UI are never limited.
	for range 5 {
		for _, p := range []string{"/healthz", "/"} {
			if rec := do(p, "198.51.100.7:1", ""); rec.Code != 200 {
				t.Fatalf("GET %s: %d", p, rec.Code)
			}
		}
	}
}
