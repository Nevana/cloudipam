// Package reqctx carries per-request identity (request id, actor) through
// context so the repository can stamp it on audit rows.
package reqctx

import (
	"context"
	"sync"

	"github.com/Nevana/cloudIPAM/internal/domain"
)

type key int

const (
	requestIDKey key = iota
	actorKey
	principalKey
	cacheKey
)

func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}

func RequestID(ctx context.Context) string {
	s, _ := ctx.Value(requestIDKey).(string)
	return s
}

func WithActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey, actor)
}

// Actor returns the caller identity, or "anonymous" while auth is disabled.
func Actor(ctx context.Context) string {
	if s, _ := ctx.Value(actorKey).(string); s != "" {
		return s
	}
	return "anonymous"
}

// WithPrincipal attaches the authenticated caller; it also sets the audit actor.
func WithPrincipal(ctx context.Context, p *domain.Principal) context.Context {
	ctx = context.WithValue(ctx, principalKey, p)
	return WithActor(ctx, p.Email)
}

// Principal returns the authenticated caller, or nil.
func Principal(ctx context.Context) *domain.Principal {
	p, _ := ctx.Value(principalKey).(*domain.Principal)
	return p
}

// Cache is a per-request memo (e.g. the caller's resolved IAM bindings).
type Cache struct {
	mu   sync.Mutex
	vals map[string]any
}

func WithCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, cacheKey, &Cache{vals: map[string]any{}})
}

// Memo returns the cached value for key, computing it once per request.
// Without a cache on the context it simply calls fn.
func Memo[T any](ctx context.Context, key string, fn func() (T, error)) (T, error) {
	c, _ := ctx.Value(cacheKey).(*Cache)
	if c == nil {
		return fn()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.vals[key]; ok {
		return v.(T), nil
	}
	v, err := fn()
	if err == nil {
		c.vals[key] = v
	}
	return v, err
}
