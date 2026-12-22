package postgres

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Nevana/cloudipam/internal/domain"
)

// exportSelect reads the events after a cursor, in (txid, id) order, that
// belong to transactions older than every running one. Those can no longer
// gain events, so the cursor never passes an event that commits later.
var exportSelect = strings.Replace(auditSelect, "SELECT ", "SELECT a.txid::text, ", 1) + `
	WHERE (a.txid, a.id) > ($1::text::xid8, $2)
	  AND a.txid < pg_snapshot_xmin(pg_current_snapshot())
	ORDER BY a.txid, a.id
	LIMIT $3`

// prefixRow scans one extra leading column into first, then the rest as usual.
type prefixRow struct {
	pgx.Row
	first any
}

func (p prefixRow) Scan(dest ...any) error {
	return p.Row.Scan(append([]any{p.first}, dest...)...)
}

// ErrExportBusy means another replica holds the sink's cursor right now.
var ErrExportBusy = errors.New("log export: cursor held by another replica")

// SkippedError is what send returns when it delivered the batch except for
// events the sink refused for good. ExportRound moves the cursor past the
// batch and keeps Msg in last_error.
type SkippedError struct {
	Count int
	Msg   string
}

func (e *SkippedError) Error() string { return e.Msg }

// ExportRound sends the next batch of up to limit events to sink. It locks
// the sink's cursor for the round, so replicas never send the same batch
// twice; when another replica holds it, it returns ErrExportBusy. The cursor
// moves past the batch only when send succeeds. Otherwise the error is
// recorded on the cursor and returned. n is the number of events sent.
func (s *Store) ExportRound(ctx context.Context, sink string, limit int, send func([]*domain.AuditEvent) error) (n int, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, mapErr(err)
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck

	var txid string
	var id int64
	err = tx.QueryRow(ctx, `SELECT last_txid::text, last_id FROM ipam.log_export_cursors
		WHERE sink = $1 FOR UPDATE SKIP LOCKED`, sink).Scan(&txid, &id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrExportBusy
	}
	if err != nil {
		return 0, mapErr(err)
	}

	rows, err := tx.Query(ctx, exportSelect, txid, id, limit)
	if err != nil {
		return 0, mapErr(err)
	}
	var lastTxid string
	var events []*domain.AuditEvent
	for rows.Next() {
		e, err := scanAudit(prefixRow{Row: rows, first: &lastTxid})
		if err != nil {
			rows.Close()
			return 0, mapErr(err)
		}
		events = append(events, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, mapErr(err)
	}
	if len(events) == 0 {
		return 0, nil
	}

	sendErr := send(events)
	var skipped *SkippedError
	if errors.As(sendErr, &skipped) {
		if _, err := tx.Exec(ctx, `UPDATE ipam.log_export_cursors
			SET last_txid = $2::text::xid8, last_id = $3, exported_total = exported_total + $4,
			    skipped_total = skipped_total + $6,
			    last_attempt_at = now(), last_success_at = now(), last_error = $5, last_error_at = now(),
			    consecutive_failures = 0
			WHERE sink = $1`, sink, lastTxid, events[len(events)-1].ID, len(events)-skipped.Count, skipped.Msg, skipped.Count); err != nil {
			return 0, mapErr(err)
		}
		return len(events), mapErr(tx.Commit(ctx))
	}
	if sendErr != nil {
		if _, err := tx.Exec(ctx, `UPDATE ipam.log_export_cursors
			SET last_attempt_at = now(), last_error = $2, last_error_at = now(),
			    consecutive_failures = consecutive_failures + 1
			WHERE sink = $1`, sink, sendErr.Error()); err != nil {
			return 0, mapErr(err)
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, mapErr(err)
		}
		return 0, sendErr
	}
	if _, err := tx.Exec(ctx, `UPDATE ipam.log_export_cursors
		SET last_txid = $2::text::xid8, last_id = $3, exported_total = exported_total + $4,
		    last_attempt_at = now(), last_success_at = now(), last_error = NULL, consecutive_failures = 0
		WHERE sink = $1`, sink, lastTxid, events[len(events)-1].ID, len(events)); err != nil {
		return 0, mapErr(err)
	}
	return len(events), mapErr(tx.Commit(ctx))
}

// RecordExportError notes a failure that happened before anything was sent,
// such as a missing token.
func (s *Store) RecordExportError(ctx context.Context, sink, msg string) error {
	_, err := s.pool.Exec(ctx, `UPDATE ipam.log_export_cursors
		SET last_attempt_at = now(), last_error = $2, last_error_at = now(),
		    consecutive_failures = consecutive_failures + 1
		WHERE sink = $1`, sink, msg)
	return mapErr(err)
}

// LogExportCursors returns every sink's progress, with its backlog counted
// up to domain.MaxPendingCount.
func (r *Repo) LogExportCursors(ctx context.Context) ([]domain.LogExportCursor, error) {
	rows, err := r.q.Query(ctx, `
		SELECT c.sink, c.last_id, c.exported_total, c.skipped_total, c.last_attempt_at, c.last_success_at,
		       c.last_error, c.last_error_at, c.consecutive_failures,
		       (SELECT count(*) FROM (SELECT 1 FROM ipam.audit_log a
		         WHERE (a.txid, a.id) > (c.last_txid, c.last_id) LIMIT $1) p)
		FROM ipam.log_export_cursors c
		WHERE c.sink IN ('elastic', 'splunk')
		ORDER BY c.sink`, domain.MaxPendingCount)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []domain.LogExportCursor
	for rows.Next() {
		var c domain.LogExportCursor
		if err := rows.Scan(&c.Sink, &c.ExportedThroughID, &c.ExportedTotal, &c.SkippedTotal, &c.LastAttemptAt, &c.LastSuccessAt,
			&c.LastError, &c.LastErrorAt, &c.ConsecutiveFailures, &c.Pending); err != nil {
			return nil, mapErr(err)
		}
		out = append(out, c)
	}
	return out, mapErr(rows.Err())
}
