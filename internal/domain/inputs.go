package domain

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

// Optional distinguishes an absent JSON field (Set=false) from an explicit
// null (Set=true, Null=true) and a value. Used for merge-patch bodies.
type Optional[T any] struct {
	Set   bool
	Null  bool
	Value T
}

func (o *Optional[T]) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Null = true
		return nil
	}
	return json.Unmarshal(b, &o.Value)
}

// Apply overwrites *dst when the field was sent with a value.
func (o Optional[T]) Apply(dst *T) {
	if o.Set && !o.Null {
		*dst = o.Value
	}
}

// ApplyNullable overwrites a nullable *dst, clearing it on explicit null.
func (o Optional[T]) ApplyNullable(dst **T) {
	switch {
	case !o.Set:
	case o.Null:
		*dst = nil
	default:
		v := o.Value
		*dst = &v
	}
}

// ─── Inputs ─────────────────────────────────────────────────────────────────

type HyperscalerCreate struct {
	Slug                 string `json:"slug"`
	DisplayName          string `json:"display_name"`
	Description          string `json:"description"`
	ReservedIPsPerSubnet *int   `json:"reserved_ips_per_subnet"`
	Enabled              *bool  `json:"enabled"`
}

type HyperscalerUpdate struct {
	Slug                 Optional[string] `json:"slug"`
	DisplayName          Optional[string] `json:"display_name"`
	Description          Optional[string] `json:"description"`
	ReservedIPsPerSubnet Optional[int]    `json:"reserved_ips_per_subnet"`
	Enabled              Optional[bool]   `json:"enabled"`
}

type CatalogCreate struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
	SortOrder   *int   `json:"sort_order"`
	IsDefault   *bool  `json:"is_default"`
}

type CatalogUpdate struct {
	Slug        Optional[string] `json:"slug"`
	DisplayName Optional[string] `json:"display_name"`
	Description Optional[string] `json:"description"`
	SortOrder   Optional[int]    `json:"sort_order"`
	IsDefault   Optional[bool]   `json:"is_default"`
}

type SettingsUpdate struct {
	UtilizationWarningThreshold  Optional[float64]          `json:"utilization_warning_threshold"`
	UtilizationCriticalThreshold Optional[float64]          `json:"utilization_critical_threshold"`
	AlertEvalIntervalSeconds     Optional[int]              `json:"alert_eval_interval_seconds"`
	AlertmanagerURL              Optional[string]           `json:"alertmanager_url"`
	AuditRetentionDays           Optional[int]              `json:"audit_retention_days"`
	ElasticURL                   Optional[string]           `json:"elastic_url"`
	ElasticIndex                 Optional[string]           `json:"elastic_index"`
	ElasticAPIKeyEnv             Optional[string]           `json:"elastic_api_key_env"`
	SplunkHECURL                 Optional[string]           `json:"splunk_hec_url"`
	SplunkIndex                  Optional[string]           `json:"splunk_index"`
	SplunkSourcetype             Optional[string]           `json:"splunk_sourcetype"`
	SplunkTokenEnv               Optional[string]           `json:"splunk_token_env"`
	LogExportBatchSize           Optional[int]              `json:"log_export_batch_size"`
	LogExportIntervalSeconds     Optional[int]              `json:"log_export_interval_seconds"`
	ProtectNewBlocks             Optional[bool]             `json:"protect_new_blocks"`
	TrashRetentionDays           Optional[int]              `json:"trash_retention_days"`
	RequireMFALocalAdmins        Optional[bool]             `json:"require_mfa_local_admins"`
	CapacityExhaustionAlertDays  Optional[int]              `json:"capacity_exhaustion_alert_days"`
	InviteValidHours             Optional[int]              `json:"invite_valid_hours"`
	AcceptedOverlapRanges        Optional[[]string]         `json:"accepted_overlap_ranges"`
	SecondaryRangeOverlap        Optional[string]           `json:"secondary_range_overlap"`
	ReuseDelayDays               Optional[int]              `json:"reuse_delay_days"`
	WebhookAllowPrivateTargets   Optional[bool]             `json:"webhook_allow_private_targets"`
	Webhooks                     Optional[[]Webhook]        `json:"webhooks"`
	DashboardDefaultLayout       Optional[[]DashboardPanel] `json:"dashboard_default_layout"`
}

type OrgCreate struct {
	Name               string `json:"name"`
	DisplayName        string `json:"display_name"`
	Description        string `json:"description"`
	Hyperscaler        string `json:"hyperscaler"`
	Labels             Labels `json:"labels"`
	DeletionProtection bool   `json:"deletion_protection"`
}

type OrgUpdate struct {
	Name               Optional[string] `json:"name"`
	DisplayName        Optional[string] `json:"display_name"`
	Description        Optional[string] `json:"description"`
	Hyperscaler        Optional[string] `json:"hyperscaler"`
	Labels             Optional[Labels] `json:"labels"`
	DeletionProtection Optional[bool]   `json:"deletion_protection"`
}

type BlockCreate struct {
	Name        string `json:"name"`
	CIDR        string `json:"cidr"`
	Description string `json:"description"`
	Labels      Labels `json:"labels"`
	// DeletionProtection nil takes the protect_new_blocks setting.
	DeletionProtection *bool `json:"deletion_protection"`
}

type BlockUpdate struct {
	Name               Optional[string] `json:"name"`
	CIDR               Optional[string] `json:"cidr"`
	Description        Optional[string] `json:"description"`
	Labels             Optional[Labels] `json:"labels"`
	DeletionProtection Optional[bool]   `json:"deletion_protection"`
}

type StageCreate struct {
	Name               string `json:"name"` // empty: the stage type, or type-2, type-3 … when taken
	StageType          string `json:"stage_type"`
	CIDR               string `json:"cidr"`
	PrefixLength       *int   `json:"prefix_length"`
	Description        string `json:"description"`
	Labels             Labels `json:"labels"`
	DeletionProtection bool   `json:"deletion_protection"`
}

type StageUpdate struct {
	Name               Optional[string] `json:"name"`
	StageType          Optional[string] `json:"stage_type"`
	CIDR               Optional[string] `json:"cidr"`
	Description        Optional[string] `json:"description"`
	Labels             Optional[Labels] `json:"labels"`
	DeletionProtection Optional[bool]   `json:"deletion_protection"`
}

type SubnetworkCreate struct {
	Name         string  `json:"name"`
	SubnetType   string  `json:"subnet_type"`
	CIDR         string  `json:"cidr"`
	PrefixLength *int    `json:"prefix_length"`
	Region       *string `json:"region"`
	CloudRef     *string `json:"cloud_ref"`
	Description  string  `json:"description"`
	Labels       Labels  `json:"labels"`
}

type SubnetworkUpdate struct {
	Name        Optional[string] `json:"name"`
	SubnetType  Optional[string] `json:"subnet_type"`
	CIDR        Optional[string] `json:"cidr"`
	Region      Optional[string] `json:"region"`
	CloudRef    Optional[string] `json:"cloud_ref"`
	Description Optional[string] `json:"description"`
	Labels      Optional[Labels] `json:"labels"`
}

type SecondaryRangeCreate struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	CIDR        string `json:"cidr"`
	Description string `json:"description"`
	Labels      Labels `json:"labels"`
}

type SecondaryRangeUpdate struct {
	Name        Optional[string] `json:"name"`
	Kind        Optional[string] `json:"kind"`
	CIDR        Optional[string] `json:"cidr"`
	Description Optional[string] `json:"description"`
	Labels      Optional[Labels] `json:"labels"`
}

// ─── Field validation (mirrors the spec and the SQL domains) ────────────────

var (
	slugRe  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	dnsRe   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	uuidRe  = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	kindSet = map[string]bool{"pods": true, "services": true}

	// Log export options, as checked by ipam.settings.
	exportEnvRe     = regexp.MustCompile(`^IPAM_LOG_EXPORT_[A-Z0-9_]{1,111}$`)
	elasticIndexRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,254}$`)
	splunkIndexRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,79}$`)
	splunkSourcesRe = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
)

func IsUUID(s string) bool { return uuidRe.MatchString(s) }

func (f *FieldErrors) Slug(field, v string) {
	if !slugRe.MatchString(v) {
		f.Add(field, CodeValidation, "must be a lower-case slug (a-z, 0-9, '-'; 1-63 chars)")
	}
}

func (f *FieldErrors) DNSName(field, v string) {
	if len(v) > 253 || !dnsRe.MatchString(v) {
		f.Add(field, CodeValidation, "must be a lower-case DNS name such as corp.internal")
	}
}

func (f *FieldErrors) MaxLen(field, v string, max int) {
	if len(v) > max {
		f.Add(field, CodeValidation, "must be at most %d characters", max)
	}
}

func (f *FieldErrors) Required(field, v string) bool {
	if strings.TrimSpace(v) == "" {
		f.Add(field, CodeValidation, "is required")
		return false
	}
	return true
}

func (f *FieldErrors) Range(field string, v, min, max int) {
	if v < min || v > max {
		f.Add(field, CodeValidation, "must be between %d and %d", min, max)
	}
}

func (f *FieldErrors) Labels(field string, l Labels) {
	if len(l) > 64 {
		f.Add(field, CodeValidation, "at most 64 labels are allowed")
	}
	for k, v := range l {
		if k == "" || len(k) > 63 {
			f.Add(field+"."+k, CodeValidation, "label keys must be 1-63 characters")
		}
		if len(v) > 256 {
			f.Add(field+"."+k, CodeValidation, "label values must be at most 256 characters")
		}
	}
}

func (f *FieldErrors) Kind(field, v string) {
	if !kindSet[v] {
		f.Add(field, CodeValidation, "must be one of pods, services")
	}
}

func (f *FieldErrors) URL(field, v string) {
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		f.Add(field, CodeValidation, "must be an absolute http(s) URL")
	}
}

// ExportEnv checks the name of the variable holding a log export token. The
// prefix keeps a settings change from sending any other server variable out.
func (f *FieldErrors) ExportEnv(field, v string) {
	if !exportEnvRe.MatchString(v) {
		f.Add(field, CodeValidation, "must name an environment variable starting with IPAM_LOG_EXPORT_, e.g. IPAM_LOG_EXPORT_SPLUNK_TOKEN")
	}
}

func (f *FieldErrors) ElasticIndex(field, v string) {
	if !elasticIndexRe.MatchString(v) {
		f.Add(field, CodeValidation, "must be a lower-case index or data stream name (a-z, 0-9, '.', '_', '-')")
	}
}

func (f *FieldErrors) SplunkIndex(field, v string) {
	if !splunkIndexRe.MatchString(v) {
		f.Add(field, CodeValidation, "must be a lower-case Splunk index name (a-z, 0-9, '_', '-'; 1-80 chars)")
	}
}

func (f *FieldErrors) SplunkSourcetype(field, v string) {
	if !splunkSourcesRe.MatchString(v) {
		f.Add(field, CodeValidation, "must be 1-128 characters of A-Z, a-z, 0-9, '_', '.', ':', '-'")
	}
}

// NotNull rejects explicit nulls for non-nullable patch fields.
func NotNull[T any](f *FieldErrors, field string, o Optional[T]) {
	if o.Set && o.Null {
		f.Add(field, CodeValidation, "must not be null")
	}
}

// AnySet implements minProperties: 1 for patch bodies.
func AnySet(f *FieldErrors, set ...bool) {
	for _, s := range set {
		if s {
			return
		}
	}
	f.Add("", CodeValidation, "at least one field must be provided")
}
