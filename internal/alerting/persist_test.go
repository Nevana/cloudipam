package alerting

import (
	"context"
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"
)

type memStore struct{ b []byte }

func (m *memStore) Evaluation(context.Context) ([]byte, error) { return m.b, nil }
func (m *memStore) SaveEvaluation(_ context.Context, _ time.Time, b []byte) error {
	m.b = b
	return nil
}

func TestFollowerServesStoredResult(t *testing.T) {
	ctx := context.Background()
	st := &memStore{}
	e := New(newSource(), st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), "", "r1", "host1")
	e.evaluate(ctx)
	f := NewFollower(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if f.Current().Version != 0 {
		t.Fatal("follower has a result before loading")
	}
	f.load(ctx)
	want, got := e.Current(), f.Current()
	if !reflect.DeepEqual(want.Alerts, got.Alerts) || len(got.Alerts) == 0 {
		t.Fatalf("alerts (with scope) differ:\n got %+v\nwant %+v", got.Alerts, want.Alerts)
	}
	if got.Version != 1 || got.Replica != "r1" || !got.EvaluatedAt.Equal(want.EvaluatedAt) || got.Interval != want.Interval ||
		got.Rows[0].Allocated.Cmp(want.Rows[0].Allocated) != 0 || !reflect.DeepEqual(got.Rows[0].Path, want.Rows[0].Path) {
		t.Fatalf("result differs: got %+v, want %+v", got, want)
	}
}

func TestResumeKeepsStartTimesNotIdentity(t *testing.T) {
	ctx := context.Background()
	st := &memStore{}
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	first := New(newSource(), st, nil, discard, "", "r1", "host1")
	first.evaluate(ctx)
	started := first.Current().Alerts[0].StartsAt

	second := New(newSource(), st, nil, discard, "", "r2", "host2")
	second.resume(ctx)
	second.evaluate(ctx)
	cur := second.Current()
	if cur.Version != 2 || cur.Replica != "r2" || cur.ReplicaName != "host2" || !cur.Alerts[0].StartsAt.Equal(started) {
		t.Fatalf("after resume: version %d, replica %s/%s, startsAt %v; want 2, r2/host2, %v",
			cur.Version, cur.Replica, cur.ReplicaName, cur.Alerts[0].StartsAt, started)
	}
}

func TestLatestPrefersNewer(t *testing.T) {
	ctx := context.Background()
	st := &memStore{}
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	standby := New(newSource(), st, nil, discard, "", "standby", "h1")
	leader := New(newSource(), st, nil, discard, "", "leader", "h2")
	f := NewFollower(st, discard)
	l := Latest{Local: standby, Stored: f}
	leader.evaluate(ctx)
	f.load(ctx)
	if got := l.Current().Replica; got != "leader" {
		t.Fatalf("standby serves %q, want the stored leader result", got)
	}
	time.Sleep(time.Millisecond)
	standby.evaluate(ctx) // it took over
	if got := l.Current().Replica; got != "standby" {
		t.Fatalf("new leader serves %q, want its own result", got)
	}
}
