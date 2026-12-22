// Package leader runs work on one replica at a time, elected through a
// session-level PostgreSQL advisory lock. The lock lives as long as the
// connection that took it, so a crashed or partitioned leader loses it when
// its session ends and a standby takes over.
package leader

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// LockID is the advisory lock key of the background workers. It differs from
// the migration lock (internal/migrate).
const LockID = 0x1BAA_0002

// Every is how often a standby retries and a leader checks its session.
const Every = 5 * time.Second

// Run calls lead whenever this process holds the lock, with a context that
// ends when the lock's connection fails or ctx ends; lead must return then.
// Run returns when ctx ends. A transaction-mode pooler breaks session locks,
// so pool must connect to PostgreSQL directly.
func Run(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger, lead func(context.Context)) {
	for ctx.Err() == nil {
		hold(ctx, pool, log, lead)
		select {
		case <-ctx.Done():
		case <-time.After(Every):
		}
	}
}

func hold(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger, lead func(context.Context)) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Warn("leader election: acquire connection", "err", err)
		}
		return
	}
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, LockID).Scan(&got); err != nil || !got {
		if err != nil && ctx.Err() == nil {
			log.Warn("leader election: try lock", "err", err)
		}
		conn.Release()
		return
	}
	log.Info("leading the background workers")
	lctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); lead(lctx) }()
	for lctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-done:
			cancel()
		case <-time.After(Every):
			pctx, pcancel := context.WithTimeout(ctx, Every)
			if err := conn.Ping(pctx); err != nil && ctx.Err() == nil {
				log.Warn("leader election: lost the lock's session; standing by", "err", err)
				cancel()
			}
			pcancel()
		}
	}
	cancel()
	<-done
	// Closing the session releases the lock; the connection never returns to the pool.
	_ = conn.Hijack().Close(context.Background())
}
