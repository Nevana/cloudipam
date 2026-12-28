package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Nevana/cloudipam/internal/domain"
)

// ─── Hyperscalers ───────────────────────────────────────────────────────────

const hyperscalerSelect = `
	SELECT h.slug::text, h.display_name, h.description, h.reserved_ips_per_subnet, h.enabled,
	       (SELECT count(*) FROM ipam.orgs o WHERE o.hyperscaler = h.slug),
	       h.revision, h.created_at, h.updated_at
	FROM ipam.hyperscalers h`

func scanHyperscaler(row pgx.Row) (*domain.Hyperscaler, error) {
	var h domain.Hyperscaler
	err := row.Scan(&h.Slug, &h.DisplayName, &h.Description, &h.ReservedIPsPerSubnet, &h.Enabled,
		&h.OrgCount, &h.Revision, &h.CreatedAt, &h.UpdatedAt)
	return &h, err
}

func (r *Repo) ListHyperscalers(ctx context.Context, includeDisabled bool) ([]*domain.Hyperscaler, error) {
	rows, err := r.q.Query(ctx, hyperscalerSelect+` WHERE h.enabled OR $1 ORDER BY h.slug`, includeDisabled)
	return collect(rows, err, scanHyperscaler)
}

// GetHyperscaler loads one hyperscaler; forUpdate locks the row.
func (r *Repo) GetHyperscaler(ctx context.Context, slug string, forUpdate bool) (*domain.Hyperscaler, error) {
	if forUpdate {
		if err := r.lockSlug(ctx, "ipam.hyperscalers", slug); err != nil {
			return nil, err
		}
	}
	h, err := scanHyperscaler(r.q.QueryRow(ctx, hyperscalerSelect+` WHERE h.slug = $1`, slug))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.Errorf(domain.CodeNotFound, "hyperscaler %q not found", slug)
	}
	return h, mapErr(err)
}

func (r *Repo) CreateHyperscaler(ctx context.Context, h *domain.Hyperscaler) error {
	_, err := r.q.Exec(ctx, `
		INSERT INTO ipam.hyperscalers (slug, display_name, description, reserved_ips_per_subnet, enabled)
		VALUES ($1, $2, $3, $4, $5)`,
		h.Slug, h.DisplayName, h.Description, h.ReservedIPsPerSubnet, h.Enabled)
	return mapErr(err)
}

func (r *Repo) UpdateHyperscaler(ctx context.Context, oldSlug string, h *domain.Hyperscaler) error {
	_, err := r.q.Exec(ctx, `
		UPDATE ipam.hyperscalers
		SET slug = $2, display_name = $3, description = $4, reserved_ips_per_subnet = $5, enabled = $6
		WHERE slug = $1`,
		oldSlug, h.Slug, h.DisplayName, h.Description, h.ReservedIPsPerSubnet, h.Enabled)
	return mapErr(err)
}

func (r *Repo) DeleteHyperscaler(ctx context.Context, slug string) error {
	_, err := r.q.Exec(ctx, `DELETE FROM ipam.hyperscalers WHERE slug = $1`, slug)
	return mapErr(err)
}

// ─── Stage types / subnet types ─────────────────────────────────────────────

var catalogUsage = map[domain.CatalogKind][2]string{
	domain.CatalogStageTypes:  {"ipam.stages", "stage_type"},
	domain.CatalogSubnetTypes: {"ipam.subnetworks", "subnet_type"},
}

func catalogSelect(kind domain.CatalogKind) string {
	u := catalogUsage[kind]
	return fmt.Sprintf(`
		SELECT c.slug::text, c.display_name, c.description, c.sort_order, c.is_default,
		       (SELECT count(*) FROM %s x WHERE x.%s = c.slug),
		       c.revision, c.created_at, c.updated_at
		FROM ipam.%s c`, u[0], u[1], kind)
}

func scanCatalog(row pgx.Row) (*domain.CatalogEntry, error) {
	var c domain.CatalogEntry
	err := row.Scan(&c.Slug, &c.DisplayName, &c.Description, &c.SortOrder, &c.IsDefault,
		&c.UsageCount, &c.Revision, &c.CreatedAt, &c.UpdatedAt)
	return &c, err
}

func (r *Repo) ListCatalog(ctx context.Context, kind domain.CatalogKind) ([]*domain.CatalogEntry, error) {
	rows, err := r.q.Query(ctx, catalogSelect(kind)+` ORDER BY c.sort_order, c.slug`)
	return collect(rows, err, scanCatalog)
}

func (r *Repo) GetCatalog(ctx context.Context, kind domain.CatalogKind, slug string, forUpdate bool) (*domain.CatalogEntry, error) {
	if forUpdate {
		if err := r.lockSlug(ctx, "ipam."+string(kind), slug); err != nil {
			return nil, err
		}
	}
	c, err := scanCatalog(r.q.QueryRow(ctx, catalogSelect(kind)+` WHERE c.slug = $1`, slug))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.Errorf(domain.CodeNotFound, "%s entry %q not found", kind, slug)
	}
	return c, mapErr(err)
}

func (r *Repo) CreateCatalog(ctx context.Context, kind domain.CatalogKind, c *domain.CatalogEntry) error {
	_, err := r.q.Exec(ctx, fmt.Sprintf(`
		INSERT INTO ipam.%s (slug, display_name, description, sort_order, is_default)
		VALUES ($1, $2, $3, $4, $5)`, kind),
		c.Slug, c.DisplayName, c.Description, c.SortOrder, c.IsDefault)
	return mapErr(err)
}

func (r *Repo) UpdateCatalog(ctx context.Context, kind domain.CatalogKind, oldSlug string, c *domain.CatalogEntry) error {
	_, err := r.q.Exec(ctx, fmt.Sprintf(`
		UPDATE ipam.%s SET slug = $2, display_name = $3, description = $4, sort_order = $5, is_default = $6
		WHERE slug = $1`, kind),
		oldSlug, c.Slug, c.DisplayName, c.Description, c.SortOrder, c.IsDefault)
	return mapErr(err)
}

func (r *Repo) DeleteCatalog(ctx context.Context, kind domain.CatalogKind, slug string) error {
	_, err := r.q.Exec(ctx, fmt.Sprintf(`DELETE FROM ipam.%s WHERE slug = $1`, kind), slug)
	return mapErr(err)
}

// HyperscalerUsable reports whether slug names an existing, enabled hyperscaler.
func (r *Repo) HyperscalerUsable(ctx context.Context, slug string) (bool, error) {
	var ok bool
	err := r.q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ipam.hyperscalers WHERE slug = $1 AND enabled)`, slug).Scan(&ok)
	return ok, mapErr(err)
}

func (r *Repo) lockSlug(ctx context.Context, table, slug string) error {
	var one int
	err := r.q.QueryRow(ctx, fmt.Sprintf(`SELECT 1 FROM %s WHERE slug = $1 FOR UPDATE`, table), slug).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Errorf(domain.CodeNotFound, "%q not found", slug)
	}
	return mapErr(err)
}

// ─── Settings ───────────────────────────────────────────────────────────────

func (r *Repo) GetSettings(ctx context.Context, forUpdate bool) (*domain.Settings, error) {
	q := `SELECT utilization_warning_threshold::float8, utilization_critical_threshold::float8,
	             alert_eval_interval_seconds, alertmanager_url, audit_retention_days,
	             elastic_url, elastic_index, elastic_api_key_env,
	             splunk_hec_url, splunk_index, splunk_sourcetype, splunk_token_env,
	             log_export_batch_size, log_export_interval_seconds, protect_new_blocks, trash_retention_days, require_mfa_local_admins, capacity_exhaustion_alert_days, webhook_allow_private_targets, invite_valid_hours, accepted_overlap_ranges, secondary_range_overlap, reuse_delay_days, dashboard_default_layout, revision, updated_at
	      FROM ipam.settings WHERE id`
	if forUpdate {
		q += ` FOR UPDATE`
	}
	var s domain.Settings
	var dash []byte
	err := r.q.QueryRow(ctx, q).Scan(&s.UtilizationWarningThreshold, &s.UtilizationCriticalThreshold,
		&s.AlertEvalIntervalSeconds, &s.AlertmanagerURL, &s.AuditRetentionDays,
		&s.ElasticURL, &s.ElasticIndex, &s.ElasticAPIKeyEnv,
		&s.SplunkHECURL, &s.SplunkIndex, &s.SplunkSourcetype, &s.SplunkTokenEnv,
		&s.LogExportBatchSize, &s.LogExportIntervalSeconds, &s.ProtectNewBlocks, &s.TrashRetentionDays, &s.RequireMFALocalAdmins, &s.CapacityExhaustionAlertDays, &s.WebhookAllowPrivateTargets, &s.InviteValidHours, &s.AcceptedOverlapRanges, &s.SecondaryRangeOverlap, &s.ReuseDelayDays, &dash, &s.Revision, &s.UpdatedAt)
	if err == nil && dash != nil {
		err = json.Unmarshal(dash, &s.DashboardDefaultLayout)
	}
	return &s, mapErr(err)
}

func (r *Repo) UpdateSettings(ctx context.Context, s *domain.Settings) error {
	var dash []byte // NULL: the built-in layout
	if s.DashboardDefaultLayout != nil {
		var err error
		if dash, err = json.Marshal(s.DashboardDefaultLayout); err != nil {
			return err
		}
	}
	_, err := r.q.Exec(ctx, `
		UPDATE ipam.settings
		SET utilization_warning_threshold = $1, utilization_critical_threshold = $2,
		    alert_eval_interval_seconds = $3, alertmanager_url = $4, audit_retention_days = $5,
		    elastic_url = $6, elastic_index = $7, elastic_api_key_env = $8,
		    splunk_hec_url = $9, splunk_index = $10, splunk_sourcetype = $11, splunk_token_env = $12,
		    log_export_batch_size = $13, log_export_interval_seconds = $14, protect_new_blocks = $15, trash_retention_days = $16, require_mfa_local_admins = $17, capacity_exhaustion_alert_days = $18, webhook_allow_private_targets = $19,
		    dashboard_default_layout = $20, invite_valid_hours = $21, accepted_overlap_ranges = $22, secondary_range_overlap = $23, reuse_delay_days = $24
		WHERE id`,
		s.UtilizationWarningThreshold, s.UtilizationCriticalThreshold, s.AlertEvalIntervalSeconds, s.AlertmanagerURL, s.AuditRetentionDays,
		s.ElasticURL, s.ElasticIndex, s.ElasticAPIKeyEnv,
		s.SplunkHECURL, s.SplunkIndex, s.SplunkSourcetype, s.SplunkTokenEnv,
		s.LogExportBatchSize, s.LogExportIntervalSeconds, s.ProtectNewBlocks, s.TrashRetentionDays, s.RequireMFALocalAdmins, s.CapacityExhaustionAlertDays, s.WebhookAllowPrivateTargets,
		dash, s.InviteValidHours, s.AcceptedOverlapRanges, s.SecondaryRangeOverlap, s.ReuseDelayDays)
	return mapErr(err)
}

// collect scans every row with scan, mapping errors on the way.
func collect[T any](rows pgx.Rows, err error, scan func(pgx.Row) (*T, error)) ([]*T, error) {
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []*T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, mapErr(err)
		}
		out = append(out, v)
	}
	return out, mapErr(rows.Err())
}
