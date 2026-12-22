package postgres

import (
	"context"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
)

// Forecasts returns the forecast of each given block or stage that has
// enough history, keyed by id.
func (r *Repo) Forecasts(ctx context.Context, ids []string) (map[string]*domain.Forecast, error) {
	rows, err := r.q.Query(ctx, `
		SELECT node_id::text, exhausts_at::text, per_day, based_on_days
		FROM ipam.capacity_forecast WHERE node_id = ANY($1::text[]::uuid[])`, nonEmpty(ids))
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := map[string]*domain.Forecast{}
	for rows.Next() {
		var id string
		var f domain.Forecast
		if err := rows.Scan(&id, &f.ExhaustsAt, &f.PerDay, &f.BasedOnDays); err != nil {
			return nil, mapErr(err)
		}
		out[id] = &f
	}
	return out, mapErr(rows.Err())
}

// CapacityHistory returns one node's daily points between from and to
// (UTC dates, either may be nil), oldest first.
func (r *Repo) CapacityHistory(ctx context.Context, id string, from, to *time.Time) (*domain.CapacityHistory, error) {
	h := &domain.CapacityHistory{Points: []domain.CapacityPoint{}}
	if err := r.q.QueryRow(ctx, `
		SELECT CASE family(cidr) WHEN 4 THEN 'ipv4' ELSE 'ipv6' END
		FROM (SELECT cidr FROM ipam.ip_blocks WHERE id = $1::uuid UNION ALL SELECT cidr FROM ipam.stages WHERE id = $1::uuid) n`,
		id).Scan(&h.Family); err != nil {
		return nil, mapErr(err)
	}
	rows, err := r.q.Query(ctx, `
		SELECT day::text, allocated::text, total::text FROM ipam.capacity_history
		WHERE node_id = $1::uuid AND ($2::date IS NULL OR day >= $2) AND ($3::date IS NULL OR day <= $3)
		ORDER BY day`, id, from, to)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var p domain.CapacityPoint
		if err := rows.Scan(&p.Day, &p.Allocated, &p.Total); err != nil {
			return nil, mapErr(err)
		}
		h.Points = append(h.Points, p)
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	f, err := r.Forecasts(ctx, []string{id})
	h.Forecast = f[id]
	return h, err
}

// RecordCapacityHistory writes today's capacity rows and applies retention.
func (r *Repo) RecordCapacityHistory(ctx context.Context) error {
	_, err := r.q.Exec(ctx, `SELECT ipam.record_capacity_history()`)
	return mapErr(err)
}
