// Package service implements the IPAM business rules on top of the repository.
//
// Every rule that the database also enforces (containment, non-overlap) is
// checked here first, inside the same transaction as the write, so callers get
// precise errors with conflict details. The database constraints remain the
// final guard against races.
package service

import (
	"context"
	"sync"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/mail"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

// Observer receives business events for metrics. The metrics package
// implements it; a nil Observer is replaced with a no-op.
type Observer interface {
	AllocationOp(level domain.Level, op string)
	Rejection(level domain.Level, code domain.Code)
}

// Evaluations is the alert evaluator's output the service scopes per
// caller; package alerting implements it. /v1/alerts and /v1/status read the
// same result, so they agree.
type Evaluations interface {
	Current() *domain.EvaluationResult
}

type Service struct {
	store *postgres.Store
	obs   Observer
	authz Authorizer
	evals Evaluations

	mailer  *mail.Mailer // for the test mail of an email target; nil: mail is off
	managed []string     // settings fields owned by the deployment; set once at startup

	jobs           sync.WaitGroup  // running background imports
	background     context.Context // ends on StopImports
	stopBackground context.CancelFunc
}

// New wires the service. A nil Observer counts nothing; a nil Authorizer
// allows everything (tests, tooling); a nil Evaluations reports no alerts.
func New(store *postgres.Store, obs Observer, authz Authorizer, evals Evaluations) *Service {
	if obs == nil {
		obs = noopObserver{}
	}
	if authz == nil {
		authz = AllowAll{}
	}
	ctx, stop := context.WithCancel(context.Background())
	return &Service{store: store, obs: obs, authz: authz, evals: evals, background: ctx, stopBackground: stop}
}

// SetMailer lets the test button of email targets work.
func (s *Service) SetMailer(m *mail.Mailer) { s.mailer = m }

type noopObserver struct{}

func (noopObserver) AllocationOp(domain.Level, string)   {}
func (noopObserver) Rejection(domain.Level, domain.Code) {}

// observe counts a successful mutation or a rejected one, and returns err.
func (s *Service) observe(level domain.Level, op string, err error) error {
	if err == nil {
		s.obs.AllocationOp(level, op)
		return nil
	}
	if e, ok := domain.AsError(err); ok {
		switch e.Code {
		case domain.CodeInternal, domain.CodeUnavailable:
		default:
			s.obs.Rejection(level, e.Code)
		}
	}
	return err
}

// checkRevision implements If-Match. want == 0 means the header was absent.
func checkRevision(want, have int64) error {
	if want != 0 && want != have {
		return domain.Errorf(domain.CodeRevisionMismatch, "resource is at revision %d, not %d", have, want)
	}
	return nil
}

// deleteNode deletes a hierarchy node after revision and child checks.
// childLevel is empty for leaves.
func (s *Service) deleteNode(ctx context.Context, level, childLevel domain.Level, id string, rev int64, recursive bool,
	revision func(*postgres.Repo) (int64, error)) error {
	return s.observe(level, "delete", s.store.InTx(ctx, func(r *postgres.Repo) error {
		if err := r.Lock(ctx, level, id); err != nil {
			return err
		}
		have, err := revision(r)
		if err != nil {
			return err
		}
		if err := checkRevision(rev, have); err != nil {
			return err
		}
		if childLevel != "" && !recursive {
			kids, err := r.Children(ctx, childLevel, []string{id})
			if err != nil {
				return err
			}
			if n := len(kids[id]); n > 0 {
				return domain.Errorf(domain.CodeHasChildren,
					"%s has %d %s child(ren); pass recursive=true to delete the whole subtree", level, n, childLevel)
			}
		}
		if level == domain.LevelOrg || level == domain.LevelBlock || level == domain.LevelStage {
			if err := r.TrashSubtree(ctx, level, id); err != nil {
				return err
			}
		}
		return r.Delete(ctx, level, id)
	}))
}
