package httpapi

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/reqctx"
)

// Rate is a token bucket: PerSec tokens refill per second up to Burst.
type Rate struct {
	PerSec float64
	Burst  int
}

// RateLimit holds the per-principal and per-client-IP limits for /v1 routes.
// A nil *RateLimit turns limiting off.
type RateLimit struct {
	Principal, IP Rate
}

// ParseRate reads "20/s,100": requests per second, then the burst.
func ParseRate(s string) (Rate, error) {
	per, burst, ok := strings.Cut(s, ",")
	per = strings.TrimSuffix(strings.TrimSpace(per), "/s")
	var r Rate
	var err1, err2 error
	r.PerSec, err1 = strconv.ParseFloat(per, 64)
	r.Burst, err2 = strconv.Atoi(strings.TrimSpace(burst))
	if !ok || err1 != nil || err2 != nil || r.PerSec <= 0 || r.Burst < 1 {
		return r, fmt.Errorf("%q must look like 20/s,100", s)
	}
	return r, nil
}

type bucket struct {
	tokens float64
	last   time.Time
}

// limiter keeps one bucket per key in memory (per replica). Buckets that have
// refilled completely hold no state worth keeping and are swept out.
type limiter struct {
	rate  Rate
	mu    sync.Mutex
	m     map[string]*bucket
	sweep time.Time
}

func newLimiter(r Rate) *limiter { return &limiter{rate: r, m: map[string]*bucket{}} }

// take spends cost tokens for key. It returns whether it worked, the whole
// tokens left, and how long until the cost (when refused) or a full bucket (when allowed) is available.
func (l *limiter) take(key string, cost float64, now time.Time) (ok bool, left int, wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.sweep) > time.Minute {
		l.sweep = now
		for k, b := range l.m {
			if b.tokens+now.Sub(b.last).Seconds()*l.rate.PerSec >= float64(l.rate.Burst) {
				delete(l.m, k)
			}
		}
	}
	b := l.m[key]
	if b == nil {
		b = &bucket{tokens: float64(l.rate.Burst), last: now}
		l.m[key] = b
	}
	b.tokens = math.Min(float64(l.rate.Burst), b.tokens+now.Sub(b.last).Seconds()*l.rate.PerSec)
	b.last = now
	if b.tokens < cost {
		return false, int(b.tokens), secs((cost - b.tokens) / l.rate.PerSec)
	}
	b.tokens -= cost
	return true, int(b.tokens), secs((float64(l.rate.Burst) - b.tokens) / l.rate.PerSec)
}

func secs(f float64) time.Duration { return time.Duration(f * float64(time.Second)) }

// rateLimiter returns the two middlewares: byIP runs before authentication, so
// it also covers bad tokens and sign-ins; byPrincipal runs after it. A request
// must pass both. Only /v1 routes count; probes and the UI are never limited.
func (a *api) rateLimiter() (byIP, byPrincipal func(http.Handler) http.Handler) {
	rl := a.RateLimit
	if rl == nil {
		id := func(h http.Handler) http.Handler { return h }
		return id, id
	}
	ips, principals := newLimiter(rl.IP), newLimiter(rl.Principal)
	mw := func(l *limiter, kind string, key func(*http.Request) string) func(http.Handler) http.Handler {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				k := ""
				if strings.HasPrefix(r.URL.Path, "/v1/") {
					k = key(r)
				}
				if k == "" {
					next.ServeHTTP(w, r)
					return
				}
				cost := 1.0
				if !safeMethod(r.Method) {
					cost = 5
				}
				ok, left, wait := l.take(k, cost, time.Now())
				h := w.Header()
				h.Set("RateLimit-Limit", strconv.Itoa(l.rate.Burst))
				h.Set("RateLimit-Remaining", strconv.Itoa(left))
				h.Set("RateLimit-Reset", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
				if !ok {
					a.Metrics.RateLimited.WithLabelValues(kind).Inc()
					h.Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
					writeProblem(w, r, a.Log, domain.Errorf(domain.CodeTooManyRequests, "rate limit exceeded, retry later"))
					return
				}
				next.ServeHTTP(w, r)
			})
		}
	}
	return mw(ips, "ip", func(r *http.Request) string { return clientIP(r, a.TrustedProxies) }),
		mw(principals, "principal", func(r *http.Request) string {
			p := reqctx.Principal(r.Context())
			switch {
			case p == nil:
				return ""
			case p.ViaToken:
				return "t:" + p.SessionID
			}
			if p.Demo { // visitors share the account, so one must not use up the others' requests
				return "s:" + p.SessionID
			}
			return "u:" + p.UserID
		})
}
