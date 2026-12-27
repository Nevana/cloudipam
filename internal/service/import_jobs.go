package service

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
	"github.com/Nevana/cloudipam/internal/reqctx"
	"github.com/Nevana/cloudipam/internal/transfer"
)

// DirectImport is the largest import that a request waits for. More resources
// could take longer than the 30 s write timeout on a slow machine.
const DirectImport = 1000

// importHeartbeat is how often a running job reports its progress. A job is
// given up after a minute without one (FailLostImportJobs).
const importHeartbeat = 2 * time.Second

// StartImport runs Import in the background and returns the job to follow. The
// job outlives the request; it ends with this server, and then writes nothing.
func (s *Service) StartImport(ctx context.Context, format string, items []transfer.Item, opt domain.ImportOptions) (*domain.ImportJob, error) {
	if _, err := s.authz.Visibility(ctx); err != nil {
		return nil, err
	}
	r := s.store.Read()
	if err := r.FailLostImportJobs(ctx); err != nil {
		return nil, err
	}
	var userID string
	if p := reqctx.Principal(ctx); p != nil {
		userID = p.UserID
	}
	id, err := r.CreateImportJob(ctx, userID, opt.DryRun, len(items))
	if err != nil {
		return nil, err
	}
	job, err := r.GetImportJob(ctx, id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	unlink := context.AfterFunc(s.background, cancel)
	s.jobs.Go(func() {
		defer unlink()
		defer cancel()
		s.runImport(ctx, id, format, items, opt)
	})
	return job, nil
}

func (s *Service) runImport(ctx context.Context, id, format string, items []transfer.Item, opt domain.ImportOptions) {
	r := s.store.Read()
	var done atomic.Int64
	beat, stop := context.WithCancel(ctx)
	beating := make(chan struct{})
	go func() {
		defer close(beating)
		for {
			select {
			case <-beat.Done():
				return
			case <-time.After(importHeartbeat):
				_ = r.ImportJobProgress(beat, id, int(done.Load())) // the next one tries again
			}
		}
	}()
	res, err := s.importItems(ctx, format, items, opt, func() { done.Add(1) }, func(tx *postgres.Repo, res *domain.ImportResult) error {
		// In the same transaction, so a job never claims an import that was not committed.
		return tx.FinishImportJob(ctx, id, true, res, "")
	})
	stop()
	<-beating
	if err == nil && res.Applied {
		return
	}
	reason := ""
	if err != nil {
		res, reason = nil, "the import failed; nothing was written"
		if ctx.Err() != nil {
			reason = "the server stopped during the import; nothing was written"
		} else if e, ok := domain.AsError(err); ok {
			reason = e.Detail + "; nothing was written"
		} else {
			slog.ErrorContext(ctx, "background import", "err", err, "import", id)
		}
	}
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	// If this fails as well, the job is given up when its heartbeat gets old.
	_ = r.FinishImportJob(end, id, err == nil && opt.DryRun, res, reason)
}

// ImportJob returns a job to the user who started it, and to super admins.
func (s *Service) ImportJob(ctx context.Context, id string) (*domain.ImportJob, error) {
	r := s.store.Read()
	if err := r.FailLostImportJobs(ctx); err != nil {
		return nil, err
	}
	j, err := r.GetImportJob(ctx, id)
	if err != nil {
		return nil, err
	}
	if p := reqctx.Principal(ctx); p != nil && !p.SuperAdmin && p.UserID != j.UserID {
		return nil, domain.NotFound("import", id)
	}
	return j, nil
}

// StopImports ends the running background import without writing anything and
// waits for it. Call it on shutdown, before the database pool closes.
func (s *Service) StopImports() {
	s.stopBackground()
	s.jobs.Wait()
}

// PurgeImportJobs removes the reports of old imports.
func (s *Service) PurgeImportJobs(ctx context.Context) error {
	return s.store.Read().PurgeImportJobs(ctx)
}
