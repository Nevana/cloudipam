package alerting

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
)

// Store keeps the latest result in the database, so replicas that do not
// evaluate (IPAM_ROLE=web) serve the same alerts and status.
type Store interface {
	Evaluation(ctx context.Context) ([]byte, error)
	SaveEvaluation(ctx context.Context, evaluatedAt time.Time, result []byte) error
}

// storedResult is the JSON form of a result. Alert.Scope is never sent to
// clients, so it is kept here explicitly: API replicas need it for IAM.
type storedResult struct {
	*domain.EvaluationResult
	Alerts []storedAlert
}

type storedAlert struct {
	domain.Alert
	Scope domain.AlertScope
}

func encode(res *domain.EvaluationResult) ([]byte, error) {
	s := storedResult{EvaluationResult: res, Alerts: make([]storedAlert, len(res.Alerts))}
	for i, a := range res.Alerts {
		s.Alerts[i] = storedAlert{Alert: a, Scope: a.Scope}
	}
	return json.Marshal(s)
}

func decode(b []byte) (*domain.EvaluationResult, error) {
	s := storedResult{EvaluationResult: &domain.EvaluationResult{}}
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	res := s.EvaluationResult
	res.Alerts = make([]domain.Alert, 0, len(s.Alerts))
	for _, a := range s.Alerts {
		// Up to 0.1.0-alpha.5 every pair of blocks was its own alert, without
		// Nodes. The next evaluation replaces them, without an event for each.
		if a.Labels["alertname"] == domain.AlertCrossOrgOverlap && a.Scope.Nodes == nil {
			continue
		}
		a.Alert.Scope = a.Scope
		res.Alerts = append(res.Alerts, a.Alert)
	}
	return res, nil
}

func (e *Evaluator) save(ctx context.Context, res *domain.EvaluationResult) {
	if e.store == nil {
		return
	}
	b, err := encode(res)
	if err == nil {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		err = e.store.SaveEvaluation(ctx, res.EvaluatedAt, b)
	}
	if err != nil {
		e.log.Warn("alert evaluation: store result", "err", err)
	}
}

// resume starts from the stored result, so a restarted worker keeps the
// alerts' start times and the version count. The identity stays its own.
func (e *Evaluator) resume(ctx context.Context) {
	if e.store == nil {
		return
	}
	b, err := e.store.Evaluation(ctx)
	if err != nil || b == nil {
		if err != nil {
			e.log.Warn("alert evaluation: load stored result", "err", err)
		}
		return
	}
	res, err := decode(b)
	if err != nil {
		e.log.Warn("alert evaluation: decode stored result", "err", err)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	res.Replica, res.ReplicaName = e.current.Replica, e.current.ReplicaName
	e.current = res
}

// Follower serves the result another replica stored. API replicas run it
// instead of an Evaluator; it implements the same Current.
type Follower struct {
	store Store
	log   *slog.Logger
	every time.Duration

	mu      sync.RWMutex
	current *domain.EvaluationResult
}

func NewFollower(store Store, log *slog.Logger) *Follower {
	return &Follower{store: store, log: log, every: 5 * time.Second,
		current: &domain.EvaluationResult{Interval: defaultInterval, Alerts: []domain.Alert{}}}
}

// Run reloads the stored result every few seconds until ctx ends.
func (f *Follower) Run(ctx context.Context) {
	for {
		f.load(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(f.every):
		}
	}
}

func (f *Follower) load(ctx context.Context) {
	b, err := f.store.Evaluation(ctx)
	if err != nil || b == nil {
		if err != nil && ctx.Err() == nil {
			f.log.Warn("load stored alert evaluation", "err", err)
		}
		return
	}
	res, err := decode(b)
	if err != nil {
		f.log.Warn("decode stored alert evaluation", "err", err)
		return
	}
	f.mu.Lock()
	f.current = res
	f.mu.Unlock()
}

// Current returns the latest loaded result. Callers must not change it.
func (f *Follower) Current() *domain.EvaluationResult {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.current
}

// Latest serves whichever result is newer: this replica's own while it leads
// the workers, the stored one while another replica does (IPAM_ROLE=all
// with several replicas).
type Latest struct {
	Local  *Evaluator
	Stored *Follower
}

func (l Latest) Current() *domain.EvaluationResult {
	local, stored := l.Local.Current(), l.Stored.Current()
	if stored.EvaluatedAt.After(local.EvaluatedAt) {
		return stored
	}
	return local
}
