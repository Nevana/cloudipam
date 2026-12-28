package service

import (
	"context"
	"fmt"

	"github.com/Nevana/cloudipam/internal/cidr"
	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

// ─── Hyperscalers ───────────────────────────────────────────────────────────

func (s *Service) ListHyperscalers(ctx context.Context, includeDisabled bool) ([]*domain.Hyperscaler, error) {
	return s.store.Read().ListHyperscalers(ctx, includeDisabled)
}

func (s *Service) GetHyperscaler(ctx context.Context, slug string) (*domain.Hyperscaler, error) {
	return s.store.Read().GetHyperscaler(ctx, slug, false)
}

func (s *Service) CreateHyperscaler(ctx context.Context, in domain.HyperscalerCreate) (*domain.Hyperscaler, error) {
	if err := s.authz.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	h := &domain.Hyperscaler{Slug: in.Slug, DisplayName: in.DisplayName, Description: in.Description, Enabled: true}
	if in.ReservedIPsPerSubnet != nil {
		h.ReservedIPsPerSubnet = *in.ReservedIPsPerSubnet
	}
	if in.Enabled != nil {
		h.Enabled = *in.Enabled
	}
	if err := validateHyperscaler(h); err != nil {
		return nil, err
	}
	var out *domain.Hyperscaler
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		if err := r.CreateHyperscaler(ctx, h); err != nil {
			return err
		}
		var err error
		out, err = r.GetHyperscaler(ctx, h.Slug, false)
		return err
	})
	return out, err
}

func (s *Service) UpdateHyperscaler(ctx context.Context, slug string, rev int64, in domain.HyperscalerUpdate) (*domain.Hyperscaler, error) {
	if err := s.authz.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	var f domain.FieldErrors
	domain.AnySet(&f, in.Slug.Set, in.DisplayName.Set, in.Description.Set, in.ReservedIPsPerSubnet.Set, in.Enabled.Set)
	domain.NotNull(&f, "slug", in.Slug)
	domain.NotNull(&f, "display_name", in.DisplayName)
	domain.NotNull(&f, "description", in.Description)
	domain.NotNull(&f, "reserved_ips_per_subnet", in.ReservedIPsPerSubnet)
	domain.NotNull(&f, "enabled", in.Enabled)
	if err := f.Err(); err != nil {
		return nil, err
	}
	var out *domain.Hyperscaler
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		cur, err := r.GetHyperscaler(ctx, slug, true)
		if err != nil {
			return err
		}
		if err := checkRevision(rev, cur.Revision); err != nil {
			return err
		}
		in.Slug.Apply(&cur.Slug)
		in.DisplayName.Apply(&cur.DisplayName)
		in.Description.Apply(&cur.Description)
		in.ReservedIPsPerSubnet.Apply(&cur.ReservedIPsPerSubnet)
		in.Enabled.Apply(&cur.Enabled)
		if err := validateHyperscaler(cur); err != nil {
			return err
		}
		if err := r.UpdateHyperscaler(ctx, slug, cur); err != nil {
			return err
		}
		out, err = r.GetHyperscaler(ctx, cur.Slug, false)
		return err
	})
	return out, err
}

func (s *Service) DeleteHyperscaler(ctx context.Context, slug string, rev int64) error {
	if err := s.authz.RequireSuperAdmin(ctx); err != nil {
		return err
	}
	return s.store.InTx(ctx, func(r *postgres.Repo) error {
		cur, err := r.GetHyperscaler(ctx, slug, true)
		if err != nil {
			return err
		}
		if err := checkRevision(rev, cur.Revision); err != nil {
			return err
		}
		if cur.OrgCount > 0 {
			return domain.Errorf(domain.CodeInUse, "hyperscaler %q is used by %d org(s)", slug, cur.OrgCount)
		}
		return r.DeleteHyperscaler(ctx, slug)
	})
}

func validateHyperscaler(h *domain.Hyperscaler) error {
	var f domain.FieldErrors
	f.Slug("slug", h.Slug)
	if f.Required("display_name", h.DisplayName) {
		f.MaxLen("display_name", h.DisplayName, maxDisplayName)
	}
	f.MaxLen("description", h.Description, maxDescription)
	f.Range("reserved_ips_per_subnet", h.ReservedIPsPerSubnet, 0, 256)
	return f.Err()
}

// ─── Stage types / subnet types ─────────────────────────────────────────────

func (s *Service) ListCatalog(ctx context.Context, kind domain.CatalogKind) ([]*domain.CatalogEntry, error) {
	return s.store.Read().ListCatalog(ctx, kind)
}

func (s *Service) GetCatalog(ctx context.Context, kind domain.CatalogKind, slug string) (*domain.CatalogEntry, error) {
	return s.store.Read().GetCatalog(ctx, kind, slug, false)
}

func (s *Service) CreateCatalog(ctx context.Context, kind domain.CatalogKind, in domain.CatalogCreate) (*domain.CatalogEntry, error) {
	if err := s.authz.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	c := &domain.CatalogEntry{Slug: in.Slug, DisplayName: in.DisplayName, Description: in.Description, SortOrder: 100}
	if in.SortOrder != nil {
		c.SortOrder = *in.SortOrder
	}
	if in.IsDefault != nil {
		c.IsDefault = *in.IsDefault
	}
	if err := validateCatalog(c); err != nil {
		return nil, err
	}
	var out *domain.CatalogEntry
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		if err := r.CreateCatalog(ctx, kind, c); err != nil {
			return err
		}
		var err error
		out, err = r.GetCatalog(ctx, kind, c.Slug, false)
		return err
	})
	return out, err
}

func (s *Service) UpdateCatalog(ctx context.Context, kind domain.CatalogKind, slug string, rev int64, in domain.CatalogUpdate) (*domain.CatalogEntry, error) {
	if err := s.authz.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	var f domain.FieldErrors
	domain.AnySet(&f, in.Slug.Set, in.DisplayName.Set, in.Description.Set, in.SortOrder.Set, in.IsDefault.Set)
	domain.NotNull(&f, "slug", in.Slug)
	domain.NotNull(&f, "display_name", in.DisplayName)
	domain.NotNull(&f, "description", in.Description)
	domain.NotNull(&f, "sort_order", in.SortOrder)
	domain.NotNull(&f, "is_default", in.IsDefault)
	if err := f.Err(); err != nil {
		return nil, err
	}
	var out *domain.CatalogEntry
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		cur, err := r.GetCatalog(ctx, kind, slug, true)
		if err != nil {
			return err
		}
		if err := checkRevision(rev, cur.Revision); err != nil {
			return err
		}
		in.Slug.Apply(&cur.Slug)
		in.DisplayName.Apply(&cur.DisplayName)
		in.Description.Apply(&cur.Description)
		in.SortOrder.Apply(&cur.SortOrder)
		in.IsDefault.Apply(&cur.IsDefault)
		if err := validateCatalog(cur); err != nil {
			return err
		}
		if err := r.UpdateCatalog(ctx, kind, slug, cur); err != nil {
			return err
		}
		out, err = r.GetCatalog(ctx, kind, cur.Slug, false)
		return err
	})
	return out, err
}

func (s *Service) DeleteCatalog(ctx context.Context, kind domain.CatalogKind, slug string, rev int64) error {
	if err := s.authz.RequireSuperAdmin(ctx); err != nil {
		return err
	}
	return s.store.InTx(ctx, func(r *postgres.Repo) error {
		cur, err := r.GetCatalog(ctx, kind, slug, true)
		if err != nil {
			return err
		}
		if err := checkRevision(rev, cur.Revision); err != nil {
			return err
		}
		if cur.UsageCount > 0 {
			return domain.Errorf(domain.CodeInUse, "%q is used by %d resource(s)", slug, cur.UsageCount)
		}
		return r.DeleteCatalog(ctx, kind, slug)
	})
}

func validateCatalog(c *domain.CatalogEntry) error {
	var f domain.FieldErrors
	f.Slug("slug", c.Slug)
	if f.Required("display_name", c.DisplayName) {
		f.MaxLen("display_name", c.DisplayName, maxDisplayName)
	}
	f.MaxLen("description", c.Description, maxDescription)
	f.Range("sort_order", c.SortOrder, 0, 10000)
	return f.Err()
}

// ─── Settings ───────────────────────────────────────────────────────────────

func (s *Service) GetSettings(ctx context.Context) (*domain.Settings, error) {
	r := s.store.Read()
	st, err := r.GetSettings(ctx, false)
	if err == nil {
		st.Webhooks, err = r.Webhooks(ctx)
		st.ManagedFields = s.managedFields()
	}
	return st, err
}

func (s *Service) UpdateSettings(ctx context.Context, rev int64, in domain.SettingsUpdate) (*domain.Settings, error) {
	if err := s.authz.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if err := checkSettingsUpdate(in); err != nil {
		return nil, err
	}
	var out *domain.Settings
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		cur, err := r.GetSettings(ctx, true)
		if err != nil {
			return err
		}
		if err := checkRevision(rev, cur.Revision); err != nil {
			return err
		}
		if err := loadWebhooks(ctx, r, cur, in); err != nil {
			return err
		}
		before := *cur
		mergeSettings(cur, in)
		if err := s.checkManaged(&before, cur); err != nil {
			return err
		}
		if err := validateSettings(cur); err != nil {
			return err
		}
		if err := r.UpdateSettings(ctx, cur); err != nil {
			return err
		}
		if in.Webhooks.Set {
			if err := r.SetWebhooks(ctx, in.Webhooks.Value); err != nil {
				return err
			}
		}
		if out, err = r.GetSettings(ctx, false); err != nil {
			return err
		}
		out.Webhooks, err = r.Webhooks(ctx)
		return err
	})
	if err == nil {
		out.ManagedFields = s.managedFields()
	}
	return out, err
}

// checkSettingsUpdate rejects an empty update and nulls in required fields.
func checkSettingsUpdate(in domain.SettingsUpdate) error {
	var f domain.FieldErrors
	domain.AnySet(&f, in.UtilizationWarningThreshold.Set, in.UtilizationCriticalThreshold.Set,
		in.AlertEvalIntervalSeconds.Set, in.AlertmanagerURL.Set, in.AuditRetentionDays.Set,
		in.ElasticURL.Set, in.ElasticIndex.Set, in.ElasticAPIKeyEnv.Set,
		in.SplunkHECURL.Set, in.SplunkIndex.Set, in.SplunkSourcetype.Set, in.SplunkTokenEnv.Set,
		in.LogExportBatchSize.Set, in.LogExportIntervalSeconds.Set, in.ProtectNewBlocks.Set, in.TrashRetentionDays.Set, in.RequireMFALocalAdmins.Set, in.CapacityExhaustionAlertDays.Set, in.InviteValidHours.Set, in.AcceptedOverlapRanges.Set, in.SecondaryRangeOverlap.Set, in.ReuseDelayDays.Set, in.WebhookAllowPrivateTargets.Set, in.Webhooks.Set, in.DashboardDefaultLayout.Set)
	domain.NotNull(&f, "audit_retention_days", in.AuditRetentionDays)
	domain.NotNull(&f, "elastic_index", in.ElasticIndex)
	domain.NotNull(&f, "splunk_sourcetype", in.SplunkSourcetype)
	domain.NotNull(&f, "log_export_batch_size", in.LogExportBatchSize)
	domain.NotNull(&f, "log_export_interval_seconds", in.LogExportIntervalSeconds)
	domain.NotNull(&f, "utilization_warning_threshold", in.UtilizationWarningThreshold)
	domain.NotNull(&f, "utilization_critical_threshold", in.UtilizationCriticalThreshold)
	domain.NotNull(&f, "alert_eval_interval_seconds", in.AlertEvalIntervalSeconds)
	domain.NotNull(&f, "protect_new_blocks", in.ProtectNewBlocks)
	domain.NotNull(&f, "trash_retention_days", in.TrashRetentionDays)
	domain.NotNull(&f, "require_mfa_local_admins", in.RequireMFALocalAdmins)
	domain.NotNull(&f, "capacity_exhaustion_alert_days", in.CapacityExhaustionAlertDays)
	domain.NotNull(&f, "invite_valid_hours", in.InviteValidHours)
	domain.NotNull(&f, "accepted_overlap_ranges", in.AcceptedOverlapRanges)
	domain.NotNull(&f, "secondary_range_overlap", in.SecondaryRangeOverlap)
	domain.NotNull(&f, "reuse_delay_days", in.ReuseDelayDays)
	domain.NotNull(&f, "webhook_allow_private_targets", in.WebhookAllowPrivateTargets)
	domain.NotNull(&f, "webhooks", in.Webhooks)
	checkWebhooks(&f, in.Webhooks)
	if in.DashboardDefaultLayout.Set && !in.DashboardDefaultLayout.Null {
		if msg := domain.CheckDefaultDashboard(in.DashboardDefaultLayout.Value); msg != "" {
			f.Add("dashboard_default_layout", domain.CodeValidation, "%s", msg)
		}
	}
	return f.Err()
}

// checkWebhooks validates a replacement list of webhook targets.
func checkWebhooks(f *domain.FieldErrors, in domain.Optional[[]domain.Webhook]) {
	if len(in.Value) > domain.MaxWebhooks {
		f.Add("webhooks", domain.CodeValidation, "at most %d targets", domain.MaxWebhooks)
	}
	seen := map[string]bool{}
	for i, w := range in.Value {
		w.Validate(f, fmt.Sprintf("webhooks[%d]", i))
		if seen[w.Name] {
			f.Add(fmt.Sprintf("webhooks[%d].name", i), domain.CodeValidation, "is used twice")
		}
		seen[w.Name] = true
	}
}

// mergeSettings applies the fields set in in to cur.
func mergeSettings(cur *domain.Settings, in domain.SettingsUpdate) {
	in.UtilizationWarningThreshold.Apply(&cur.UtilizationWarningThreshold)
	in.UtilizationCriticalThreshold.Apply(&cur.UtilizationCriticalThreshold)
	in.AlertEvalIntervalSeconds.Apply(&cur.AlertEvalIntervalSeconds)
	in.AlertmanagerURL.ApplyNullable(&cur.AlertmanagerURL)
	in.AuditRetentionDays.Apply(&cur.AuditRetentionDays)
	in.ElasticURL.ApplyNullable(&cur.ElasticURL)
	in.ElasticIndex.Apply(&cur.ElasticIndex)
	in.ElasticAPIKeyEnv.ApplyNullable(&cur.ElasticAPIKeyEnv)
	in.SplunkHECURL.ApplyNullable(&cur.SplunkHECURL)
	in.SplunkIndex.ApplyNullable(&cur.SplunkIndex)
	in.SplunkSourcetype.Apply(&cur.SplunkSourcetype)
	in.SplunkTokenEnv.ApplyNullable(&cur.SplunkTokenEnv)
	in.LogExportBatchSize.Apply(&cur.LogExportBatchSize)
	in.LogExportIntervalSeconds.Apply(&cur.LogExportIntervalSeconds)
	in.ProtectNewBlocks.Apply(&cur.ProtectNewBlocks)
	in.TrashRetentionDays.Apply(&cur.TrashRetentionDays)
	in.RequireMFALocalAdmins.Apply(&cur.RequireMFALocalAdmins)
	in.CapacityExhaustionAlertDays.Apply(&cur.CapacityExhaustionAlertDays)
	in.InviteValidHours.Apply(&cur.InviteValidHours)
	in.AcceptedOverlapRanges.Apply(&cur.AcceptedOverlapRanges)
	in.SecondaryRangeOverlap.Apply(&cur.SecondaryRangeOverlap)
	in.ReuseDelayDays.Apply(&cur.ReuseDelayDays)
	in.WebhookAllowPrivateTargets.Apply(&cur.WebhookAllowPrivateTargets)
	if in.Webhooks.Set {
		cur.Webhooks = normWebhooks(in.Webhooks.Value)
	}
	if in.DashboardDefaultLayout.Set { // null: Value is nil, the built-in layout
		cur.DashboardDefaultLayout = in.DashboardDefaultLayout.Value
	}
}

const maxAcceptedRanges = 100

func checkAcceptedRanges(f *domain.FieldErrors, ranges []string) {
	const field = "accepted_overlap_ranges"
	if len(ranges) > maxAcceptedRanges {
		f.Add(field, domain.CodeValidation, "at most %d ranges", maxAcceptedRanges)
	}
	seen := map[string]bool{}
	for _, raw := range ranges {
		p, canonical, err := cidr.Parse(raw)
		switch {
		case err != nil:
			f.Add(field, domain.CodeCIDRInvalid, "%q is not a valid CIDR", raw)
		case !canonical:
			f.Add(field, domain.CodeCIDRNotCanonical, "%s has host bits set; did you mean %s?", raw, p)
		case seen[p.String()]:
			f.Add(field, domain.CodeValidation, "%s is listed twice", raw)
		}
		seen[p.String()] = true
	}
}

// validateSettings checks the merged settings as a whole, so rules that tie
// fields together (warning below critical, HEC needs a token) see both.
func validateSettings(cur *domain.Settings) error {
	var f domain.FieldErrors
	if w := cur.UtilizationWarningThreshold; w <= 0 || w >= 1 {
		f.Add("utilization_warning_threshold", domain.CodeValidation, "must be greater than 0 and less than 1")
	}
	if c := cur.UtilizationCriticalThreshold; c <= 0 || c > 1 {
		f.Add("utilization_critical_threshold", domain.CodeValidation, "must be greater than 0 and at most 1")
	}
	if cur.UtilizationWarningThreshold >= cur.UtilizationCriticalThreshold {
		f.Add("utilization_critical_threshold", domain.CodeValidation, "must be greater than the warning threshold")
	}
	f.Range("alert_eval_interval_seconds", cur.AlertEvalIntervalSeconds, 10, 3600)
	f.Range("audit_retention_days", cur.AuditRetentionDays, 0, 3650)
	f.Range("trash_retention_days", cur.TrashRetentionDays, 0, 3650)
	f.Range("reuse_delay_days", cur.ReuseDelayDays, 0, 365)
	f.Range("capacity_exhaustion_alert_days", cur.CapacityExhaustionAlertDays, 0, 3650)
	f.Range("invite_valid_hours", cur.InviteValidHours, 1, 720)
	checkAcceptedRanges(&f, cur.AcceptedOverlapRanges)
	if m := cur.SecondaryRangeOverlap; m != domain.OverlapWarn && m != domain.OverlapReject {
		f.Add("secondary_range_overlap", domain.CodeValidation, "must be warn or reject")
	}
	if cur.AlertmanagerURL != nil {
		f.URL("alertmanager_url", *cur.AlertmanagerURL)
	}
	if cur.ElasticURL != nil {
		f.URL("elastic_url", *cur.ElasticURL)
	}
	f.ElasticIndex("elastic_index", cur.ElasticIndex)
	if cur.ElasticAPIKeyEnv != nil {
		f.ExportEnv("elastic_api_key_env", *cur.ElasticAPIKeyEnv)
	}
	if cur.SplunkHECURL != nil {
		f.URL("splunk_hec_url", *cur.SplunkHECURL)
		if cur.SplunkTokenEnv == nil {
			f.Add("splunk_token_env", domain.CodeValidation, "is required while splunk_hec_url is set")
		}
	}
	if cur.SplunkIndex != nil {
		f.SplunkIndex("splunk_index", *cur.SplunkIndex)
	}
	f.SplunkSourcetype("splunk_sourcetype", cur.SplunkSourcetype)
	if cur.SplunkTokenEnv != nil {
		f.ExportEnv("splunk_token_env", *cur.SplunkTokenEnv)
	}
	f.Range("log_export_batch_size", cur.LogExportBatchSize, 1, 5000)
	f.Range("log_export_interval_seconds", cur.LogExportIntervalSeconds, 1, 3600)
	return f.Err()
}

// LogExportStatus reports each log export sink's configuration and progress.
func (s *Service) LogExportStatus(ctx context.Context) ([]domain.LogExportStatus, error) {
	if err := s.authz.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	r := s.store.Read()
	settings, err := r.GetSettings(ctx, false)
	if err != nil {
		return nil, err
	}
	cursors, err := r.LogExportCursors(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.LogExportStatus, 0, len(cursors))
	for _, c := range cursors {
		cfg := settings.LogSink(c.Sink)
		out = append(out, domain.LogExportStatus{
			Enabled:         cfg.Enabled(),
			URL:             emptyNil(cfg.URL),
			TokenEnv:        emptyNil(cfg.TokenEnv),
			TokenConfigured: cfg.TokenConfigured(),
			LogExportCursor: c,
		})
	}
	return out, nil
}

func emptyNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
