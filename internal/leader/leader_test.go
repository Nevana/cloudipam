package leader

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Nevana/cloudipam/internal/testdb"
)

func TestOnlyOneLeaderAndHandover(t *testing.T) {
	if testing.Short() {
		t.Skip("takes several seconds: a standby retries every leader.Every")
	}
	pool := testdb.New(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	var running, maxRunning, started atomic.Int32
	lead := func(ctx context.Context) {
		started.Add(1)
		n := running.Add(1)
		for {
			if m := maxRunning.Load(); n <= m || maxRunning.CompareAndSwap(m, n) {
				break
			}
		}
		<-ctx.Done()
		running.Add(-1)
	}

	ctxA, stopA := context.WithCancel(context.Background())
	ctxB, stopB := context.WithCancel(context.Background())
	defer stopB()
	doneA, doneB := make(chan struct{}), make(chan struct{})
	go func() { Run(ctxA, pool, log, lead); close(doneA) }()
	waitFor(t, "first leader", func() bool { return started.Load() == 1 })
	go func() { Run(ctxB, pool, log, lead); close(doneB) }()

	time.Sleep(time.Second) // B has tried once and must have been refused
	if started.Load() != 1 {
		t.Fatal("a standby must not lead while the lock is held")
	}

	stopA()
	<-doneA
	waitFor(t, "handover to the standby", func() bool { return started.Load() == 2 })
	if maxRunning.Load() != 1 {
		t.Errorf("two leaders ran at once: max %d", maxRunning.Load())
	}
	stopB()
	<-doneB
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2*Every + time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}
