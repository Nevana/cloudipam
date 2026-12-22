package reqctx

import (
	"context"
	"errors"
	"testing"

	"github.com/Nevana/cloudipam/internal/domain"
)

func TestIdentity(t *testing.T) {
	ctx := context.Background()
	if RequestID(ctx) != "" || Actor(ctx) != "anonymous" || Principal(ctx) != nil {
		t.Fatal("empty context must have no identity")
	}
	ctx = WithRequestID(ctx, "r1")
	if RequestID(ctx) != "r1" {
		t.Error("request id lost")
	}
	p := &domain.Principal{Email: "a@example.com"}
	ctx = WithPrincipal(ctx, p)
	if Principal(ctx) != p || Actor(ctx) != "a@example.com" {
		t.Error("principal must set the audit actor")
	}
}

func TestMemo(t *testing.T) {
	calls := 0
	fn := func() (int, error) { calls++; return calls, nil }

	// No cache: every call computes.
	_, _ = Memo(context.Background(), "k", fn)
	_, _ = Memo(context.Background(), "k", fn)
	if calls != 2 {
		t.Fatalf("without a cache calls = %d, want 2", calls)
	}

	ctx := WithCache(context.Background())
	a, _ := Memo(ctx, "k", fn)
	b, _ := Memo(ctx, "k", fn)
	if a != b || calls != 3 {
		t.Errorf("cached: a=%d b=%d calls=%d, want one more call", a, b, calls)
	}

	// Errors are not cached.
	boom := errors.New("boom")
	tries := 0
	failing := func() (int, error) { tries++; return 0, boom }
	_, _ = Memo(ctx, "e", failing)
	if _, err := Memo(ctx, "e", failing); !errors.Is(err, boom) || tries != 2 {
		t.Errorf("error must not be cached: err=%v tries=%d", err, tries)
	}
}
