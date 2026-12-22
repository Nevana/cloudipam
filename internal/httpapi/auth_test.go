package httpapi

import (
	"errors"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/Nevana/cloudipam/internal/domain"
)

func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	for _, c := range []struct{ remote, xff, want string }{
		{"10.1.1.1:5", "203.0.113.9", "203.0.113.9"},
		{"10.1.1.1:5", "6.6.6.6, 203.0.113.9, 10.2.2.2", "203.0.113.9"}, // a forged left entry is ignored
		{"198.51.100.7:5", "6.6.6.6", "198.51.100.7"},                   // not from a proxy: header ignored
		{"10.1.1.1:5", "", "10.1.1.1"},
		{"10.1.1.1:5", "garbage", "10.1.1.1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := clientIP(r, trusted); got != c.want {
			t.Errorf("%s xff=%q: got %s, want %s", c.remote, c.xff, got, c.want)
		}
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.1.1.1:5"
	r.Header.Set("X-Forwarded-For", "6.6.6.6")
	if got := clientIP(r, nil); got != "10.1.1.1" {
		t.Errorf("no trusted proxies: got %s", got)
	}
}

func TestAuditExportMarksFailure(t *testing.T) {
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		err  error
		last string
	}{
		"complete": {nil, `{"export":"complete"}`},
		"failed":   {boom, `{"error":"stream interrupted","export":"failed"}`},
	} {
		w := httptest.NewRecorder()
		err := streamAudit(w, func(emit func(*domain.AuditEvent) error) error {
			if e := emit(&domain.AuditEvent{}); e != nil {
				return e
			}
			return tc.err
		})
		lines := strings.Split(strings.TrimSpace(w.Body.String()), "\n")
		if err != nil || len(lines) != 2 || lines[1] != tc.last {
			t.Errorf("%s: err=%v lines=%q", name, err, lines)
		}
	}
	w := httptest.NewRecorder()
	if err := streamAudit(w, func(func(*domain.AuditEvent) error) error { return errors.New("x") }); err == nil || w.Body.Len() != 0 {
		t.Errorf("failure before the first event must stay an error response: %v %q", err, w.Body)
	}
}
