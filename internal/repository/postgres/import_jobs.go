package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Nevana/cloudipam/internal/domain"
)

// CreateImportJob registers a running import. Only one can run at a time.
func (r *Repo) CreateImportJob(ctx context.Context, userID string, dryRun bool, total int) (string, error) {
	var id string
	err := r.q.QueryRow(ctx, `
		INSERT INTO ipam.import_jobs (user_id, dry_run, total) VALUES ($1::uuid, $2, $3) RETURNING id::text`,
		nilIfEmpty(userID), dryRun, total).Scan(&id)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "import_jobs_one_running" {
		return "", domain.Errorf(domain.CodeInUse, "another large import is running; try again when it has finished")
	}
	return id, mapErr(err)
}

// GetImportJob returns a job, its report included.
func (r *Repo) GetImportJob(ctx context.Context, id string) (*domain.ImportJob, error) {
	j := domain.ImportJob{ID: id}
	var result []byte
	err := r.q.QueryRow(ctx, `
		SELECT coalesce(user_id::text, ''), status, dry_run, total, done, result, error, created_at, finished_at
		FROM ipam.import_jobs WHERE id = $1::uuid`, id).
		Scan(&j.UserID, &j.Status, &j.DryRun, &j.Total, &j.Done, &result, &j.Error, &j.CreatedAt, &j.FinishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.NotFound("import", id)
	}
	j.Result = json.RawMessage(result)
	return &j, mapErr(err)
}

// ImportJobProgress records how far a job is, and that its server is alive.
func (r *Repo) ImportJobProgress(ctx context.Context, id string, done int) error {
	_, err := r.q.Exec(ctx, `
		UPDATE ipam.import_jobs SET done = $2, heartbeat_at = now() WHERE id = $1::uuid AND status = 'running'`, id, done)
	return mapErr(err)
}

// FinishImportJob ends a running job with its report, or with the reason why
// there is none. It fails when the job was given up in the meantime.
func (r *Repo) FinishImportJob(ctx context.Context, id string, ok bool, result *domain.ImportResult, reason string) error {
	var report []byte
	if result != nil {
		var err error
		if report, err = json.Marshal(result); err != nil {
			return err
		}
	}
	status := domain.ImportFailed
	if ok {
		status = domain.ImportSucceeded
	}
	tag, err := r.q.Exec(ctx, `
		UPDATE ipam.import_jobs
		SET status = $2, result = $3::json, error = $4, finished_at = clock_timestamp(),
		    done = CASE WHEN $3::json IS NULL THEN done ELSE total END
		WHERE id = $1::uuid AND status = 'running'`, id, status, report, nilIfEmpty(reason))
	if err == nil && tag.RowsAffected() == 0 {
		return domain.Errorf(domain.CodeInUse, "import %s is no longer running", id)
	}
	return mapErr(err)
}

// FailLostImportJobs gives up the jobs whose server stopped without ending
// them. Their transaction ended with the connection, so nothing was written.
func (r *Repo) FailLostImportJobs(ctx context.Context) error {
	_, err := r.q.Exec(ctx, `
		UPDATE ipam.import_jobs
		SET status = 'failed', error = 'the server stopped during the import; nothing was written', finished_at = now()
		WHERE status = 'running' AND heartbeat_at < now() - interval '1 minute'`)
	return mapErr(err)
}

// PurgeImportJobs deletes the jobs that finished more than a day ago.
func (r *Repo) PurgeImportJobs(ctx context.Context) error {
	_, err := r.q.Exec(ctx, `DELETE FROM ipam.import_jobs WHERE finished_at < now() - interval '1 day'`)
	return mapErr(err)
}
