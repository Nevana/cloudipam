package postgres

import (
	"context"
	"encoding/json"

	"github.com/Nevana/cloudipam/internal/domain"
)

// Webhooks returns every target with its delivery progress, by name.
func (r *Repo) Webhooks(ctx context.Context) ([]domain.Webhook, error) {
	rows, err := r.q.Query(ctx, `
		SELECT t.name, t.kind, t.url_env, t.secret_env, t.recipients, t.digest, t.events, t.enabled,
		       coalesce(c.skipped_total, 0), c.last_success_at,
		       c.last_error, c.last_error_at, coalesce(c.consecutive_failures, 0)
		FROM ipam.webhook_targets t
		LEFT JOIN ipam.log_export_cursors c ON c.sink = 'webhook:' || t.name
		ORDER BY t.name`)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []domain.Webhook{}
	for rows.Next() {
		var w domain.Webhook
		var st domain.WebhookStatus
		if err := rows.Scan(&w.Name, &w.Kind, &w.URLEnv, &w.SecretEnv, &w.Recipients, &w.Digest, &w.Events, &w.Enabled,
			&st.FailedTotal, &st.LastSuccessAt, &st.LastError, &st.LastErrorAt, &st.ConsecutiveFailures); err != nil {
			return nil, mapErr(err)
		}
		st.URLConfigured = w.Configured()
		st.SecretConfigured = w.SecretEnv == nil || w.Secret() != ""
		w.Status = &st
		if w.Events == nil {
			w.Events = []string{}
		}
		out = append(out, w)
	}
	return out, mapErr(rows.Err())
}

// SetWebhooks makes the stored targets equal to list: it updates the ones
// that exist (keeping their cursor), adds new ones and deletes the rest.
func (r *Repo) SetWebhooks(ctx context.Context, list []domain.Webhook) error {
	names := make([]string, len(list))
	for i, w := range list {
		names[i] = w.Name
	}
	if _, err := r.q.Exec(ctx, `DELETE FROM ipam.webhook_targets WHERE NOT (name = ANY($1::text[]))`, nonEmpty(names)); err != nil {
		return mapErr(err)
	}
	for _, w := range list {
		events := w.Events
		if events == nil {
			events = []string{}
		}
		recipients := w.Recipients
		if recipients == nil {
			recipients = []string{}
		}
		if _, err := r.q.Exec(ctx, `
			INSERT INTO ipam.webhook_targets (name, kind, url_env, secret_env, events, enabled, recipients, digest)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (name) DO UPDATE SET kind = $2, url_env = $3, secret_env = $4, events = $5, enabled = $6, recipients = $7, digest = $8
			WHERE (ipam.webhook_targets.kind, ipam.webhook_targets.url_env, ipam.webhook_targets.secret_env,
			       ipam.webhook_targets.events, ipam.webhook_targets.enabled, ipam.webhook_targets.recipients, ipam.webhook_targets.digest)
			      IS DISTINCT FROM ($2, $3, $4, $5::text[], $6, $7::text[], $8)`,
			w.Name, w.Kind, w.URLEnv, w.SecretEnv, events, w.Enabled, recipients, w.Digest); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

// RecordAlertEvents writes the alert transitions of one evaluation to the
// audit log, where webhooks and the log export read them. They share one
// transaction, so a reader never sees half of an evaluation.
func (s *Store) RecordAlertEvents(ctx context.Context, events []domain.AlertEvent) error {
	n := len(events)
	ops, keys, details, names := make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	for i, e := range events {
		detail, err := json.Marshal(map[string]any{"labels": e.Alert.Labels, "annotations": e.Alert.Annotations})
		if err != nil {
			return err
		}
		ops[i], keys[i], details[i], names[i] = e.Op, e.Alert.Fingerprint(), string(detail), e.Alert.Labels["alertname"]
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO ipam.audit_log (actor, table_name, op, row_key, new_row, resource_kind, resource_name)
		SELECT 'system', 'alert', e.op, e.key, e.detail::jsonb, 'alert', e.name
		FROM unnest($1::text[], $2::text[], $3::text[], $4::text[]) WITH ORDINALITY AS e (op, key, detail, name, n)
		ORDER BY e.n`, ops, keys, details, names)
	return mapErr(err)
}

// Webhooks lists the targets with their progress, for the delivery loop.
func (s *Store) Webhooks(ctx context.Context) ([]domain.Webhook, error) {
	return s.Read().Webhooks(ctx)
}
