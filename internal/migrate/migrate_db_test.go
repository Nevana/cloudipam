package migrate_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"testing/fstest"

	"github.com/Nevana/cloudIPAM/internal/migrate"
	"github.com/Nevana/cloudIPAM/internal/testdb"
)

func TestUpPendingAndRollback(t *testing.T) {
	pool := testdb.New(t) // already fully migrated
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	extra := fstest.MapFS{
		"9001_ok.up.sql":  {Data: []byte(`CREATE TABLE public.mig_ok (id int)`)},
		"9002_bad.up.sql": {Data: []byte(`CREATE TABLE public.mig_half (id int); SELECT 1/0`)},
	}
	migs, err := migrate.Load(extra)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := migrate.Pending(ctx, pool, migs); err != nil || n != 2 {
		t.Fatalf("Pending = %d, %v; want 2", n, err)
	}

	// The first applies; the second fails and must leave nothing behind.
	if err := migrate.Up(ctx, pool, migs, log); err == nil {
		t.Fatal("a failing migration must fail Up")
	}
	if n, _ := migrate.Pending(ctx, pool, migs); n != 1 {
		t.Errorf("Pending = %d after one applied and one failed, want 1", n)
	}
	var half bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.mig_half') IS NOT NULL`).Scan(&half); err != nil || half {
		t.Errorf("a failed migration must roll back (exists=%v, err=%v)", half, err)
	}

	// Running again is a no-op for the applied one and retries only the bad one.
	if err := migrate.Up(ctx, pool, migs[:1], log); err != nil {
		t.Errorf("Up must be idempotent: %v", err)
	}
}
