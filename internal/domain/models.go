// Package domain holds the IPAM entities, request inputs and error model.
// JSON tags follow api/openapi.yaml, so these types double as the wire format.
package domain

import (
	"encoding/json"
	"math/big"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/Nevana/cloudipam/internal/cidr"
)

// Level identifies a node kind in the hierarchy (NodeKind in the spec).
type Level string

const (
	LevelOrg            Level = "org"
	LevelBlock          Level = "block"
	LevelStage          Level = "stage"
	LevelSubnetwork     Level = "subnetwork"
	LevelSecondaryRange Level = "secondary_range"
)

// Meta is shared by every stored resource.
type Meta struct {
	Revision  int64     `json:"revision"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Rev returns the resource revision, used for the ETag header.
func (m Meta) Rev() int64 { return m.Revision }

// Labels are free-form string key/value pairs.
type Labels map[string]string

// ─── Admin catalogs ─────────────────────────────────────────────────────────

type Hyperscaler struct {
	Slug                 string `json:"slug"`
	DisplayName          string `json:"display_name"`
	Description          string `json:"description"`
	ReservedIPsPerSubnet int    `json:"reserved_ips_per_subnet"`
	Enabled              bool   `json:"enabled"`
	OrgCount             int    `json:"org_count"`
	Meta
}

// CatalogKind selects one of the slug catalogs with identical shape.
type CatalogKind string

const (
	CatalogStageTypes  CatalogKind = "stage_types"
	CatalogSubnetTypes CatalogKind = "subnet_types"
)

type CatalogEntry struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
	SortOrder   int    `json:"sort_order"`
	IsDefault   bool   `json:"is_default"`
	UsageCount  int    `json:"usage_count"`
	Meta
}

type Settings struct {
	UtilizationWarningThreshold  float64 `json:"utilization_warning_threshold"`
	UtilizationCriticalThreshold float64 `json:"utilization_critical_threshold"`
	AlertEvalIntervalSeconds     int     `json:"alert_eval_interval_seconds"`
	AlertmanagerURL              *string `json:"alertmanager_url"`
	AuditRetentionDays           int     `json:"audit_retention_days"`
	ElasticURL                   *string `json:"elastic_url"`
	ElasticIndex                 string  `json:"elastic_index"`
	ElasticAPIKeyEnv             *string `json:"elastic_api_key_env"`
	SplunkHECURL                 *string `json:"splunk_hec_url"`
	SplunkIndex                  *string `json:"splunk_index"`
	SplunkSourcetype             string  `json:"splunk_sourcetype"`
	SplunkTokenEnv               *string `json:"splunk_token_env"`
	LogExportBatchSize           int     `json:"log_export_batch_size"`
	LogExportIntervalSeconds     int     `json:"log_export_interval_seconds"`
	ProtectNewBlocks             bool    `json:"protect_new_blocks"`
	TrashRetentionDays           int     `json:"trash_retention_days"`
	RequireMFALocalAdmins        bool    `json:"require_mfa_local_admins"`
	// CapacityExhaustionAlertDays raises IpamCapacityExhaustionSoon when a forecast ends within this many days; 0 is off.
	CapacityExhaustionAlertDays int `json:"capacity_exhaustion_alert_days"`
	// InviteValidHours is how long a mailed invitation works.
	InviteValidHours int `json:"invite_valid_hours"`
	// AcceptedOverlapRanges are CIDRs whose overlaps raise no alert.
	AcceptedOverlapRanges []string `json:"accepted_overlap_ranges"`
	// SecondaryRangeOverlap is OverlapWarn or OverlapReject.
	SecondaryRangeOverlap string `json:"secondary_range_overlap"`
	// ReuseDelayDays keeps auto-allocation off the ranges of deleted subnetworks.
	ReuseDelayDays int `json:"reuse_delay_days"`
	// WebhookAllowPrivateTargets lets webhooks reach private, loopback and link-local addresses.
	WebhookAllowPrivateTargets bool      `json:"webhook_allow_private_targets"`
	Webhooks                   []Webhook `json:"webhooks"`
	// DashboardDefaultLayout is the dashboard of users without their own layout; nil is the UI's built-in one.
	DashboardDefaultLayout []DashboardPanel `json:"dashboard_default_layout"`
	Revision               int64            `json:"revision"`
	UpdatedAt              time.Time        `json:"updated_at"`
	// ManagedFields are set by the deployment (IPAM_MANAGED_SETTINGS) and read-only here.
	ManagedFields []string `json:"managed_fields"`
}

func (s Settings) Rev() int64 { return s.Revision }

// SettingsClientView is the subset of Settings returned to signed-in users who
// are not super admins. It holds only what the UI needs for every user — the
// utilization thresholds, the new-block protection default and the trash
// retention window — and none of the deployment configuration (alerting, log
// export, webhooks, MFA policy, …). The three fields the Settings schema
// requires (revision, updated_at, managed_fields) are kept so the response
// still validates against that schema.
type SettingsClientView struct {
	UtilizationWarningThreshold  float64   `json:"utilization_warning_threshold"`
	UtilizationCriticalThreshold float64   `json:"utilization_critical_threshold"`
	ProtectNewBlocks             bool      `json:"protect_new_blocks"`
	TrashRetentionDays           int       `json:"trash_retention_days"`
	Revision                     int64     `json:"revision"`
	UpdatedAt                    time.Time `json:"updated_at"`
	ManagedFields                []string  `json:"managed_fields"`
}

func (s SettingsClientView) Rev() int64 { return s.Revision }

// ClientView reduces full settings to the fields a non-admin may see.
func (s *Settings) ClientView() *SettingsClientView {
	return &SettingsClientView{
		UtilizationWarningThreshold:  s.UtilizationWarningThreshold,
		UtilizationCriticalThreshold: s.UtilizationCriticalThreshold,
		ProtectNewBlocks:             s.ProtectNewBlocks,
		TrashRetentionDays:           s.TrashRetentionDays,
		Revision:                     s.Revision,
		UpdatedAt:                    s.UpdatedAt,
		ManagedFields:                []string{},
	}
}

// TrashEntry is a deleted org, block or stage (with its subtree) that can still be restored.
type TrashEntry struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"` // org, block, stage or subnetwork
	NodeID    string    `json:"node_id"`
	ParentID  *string   `json:"parent_id"`
	Parent    *string   `json:"parent"` // names from the org down; nil for an org or when the parent is gone
	Name      string    `json:"name"`
	CIDR      *string   `json:"cidr"`
	DeletedAt time.Time `json:"deleted_at"`
	DeletedBy string    `json:"deleted_by"`
	ExpiresAt time.Time `json:"expires_at"`
}

// ─── Hierarchy ──────────────────────────────────────────────────────────────

type Org struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
	Hyperscaler string `json:"hyperscaler"`
	Labels      Labels `json:"labels"`
	BlockCount  int    `json:"block_count"`
	// DeletionProtection makes the database refuse to delete the row, also when a parent's delete cascades to it.
	DeletionProtection bool `json:"deletion_protection"`
	Limited            bool `json:"limited,omitempty"` // visible only as an ancestor of a grant
	// CapacityByFamily is nil unless the caller may read every block.
	CapacityByFamily *FamilyCapacity `json:"capacity_by_family,omitempty"`
	Meta
}

type Block struct {
	ID                 string       `json:"id"`
	OrgID              string       `json:"org_id"`
	Name               string       `json:"name"`
	CIDR               netip.Prefix `json:"cidr"`
	Description        string       `json:"description"`
	Labels             Labels       `json:"labels"`
	Limited            bool         `json:"limited,omitempty"`
	Capacity           *Capacity    `json:"capacity,omitempty"`
	DeletionProtection bool         `json:"deletion_protection"`
	Meta
}

type Stage struct {
	ID                 string       `json:"id"`
	BlockID            string       `json:"block_id"`
	Name               string       `json:"name"`
	StageType          string       `json:"stage_type"`
	CIDR               netip.Prefix `json:"cidr"`
	Description        string       `json:"description"`
	Labels             Labels       `json:"labels"`
	Limited            bool         `json:"limited,omitempty"`
	Capacity           *Capacity    `json:"capacity,omitempty"`
	DeletionProtection bool         `json:"deletion_protection"`
	Meta
}

type Subnetwork struct {
	ID                  string       `json:"id"`
	StageID             string       `json:"stage_id"`
	Name                string       `json:"name"`
	SubnetType          string       `json:"subnet_type"`
	CIDR                netip.Prefix `json:"cidr"`
	Region              *string      `json:"region"`
	CloudRef            *string      `json:"cloud_ref"`
	Description         string       `json:"description"`
	Labels              Labels       `json:"labels"`
	TotalAddresses      string       `json:"total_addresses"`
	UsableAddresses     string       `json:"usable_addresses"`
	SecondaryRangeCount int          `json:"secondary_range_count"`
	Meta
}

type SecondaryRange struct {
	ID             string       `json:"id"`
	SubnetworkID   string       `json:"subnetwork_id"`
	Name           string       `json:"name"`
	Kind           string       `json:"kind"`
	CIDR           netip.Prefix `json:"cidr"`
	Description    string       `json:"description"`
	Labels         Labels       `json:"labels"`
	TotalAddresses string       `json:"total_addresses"`
	Meta
}

// ─── Capacity ───────────────────────────────────────────────────────────────

type Capacity struct {
	Family            string      `json:"family"` // "ipv4" or "ipv6"
	Total             string      `json:"total"`
	Allocated         string      `json:"allocated"`
	Available         string      `json:"available"`
	Utilization       float64     `json:"utilization"`
	LargestFreePrefix NullableInt `json:"largest_free_prefix,omitzero"`
	// Forecast is set on blocks and stages with enough history.
	Forecast *Forecast `json:"forecast,omitempty"`
	// Waiting is set on stages with ranges that wait out reuse_delay_days.
	// They count as available.
	Waiting *Waiting `json:"waiting,omitempty"`
}

// Waiting sums up the ranges of deleted subnetworks that auto-allocation
// leaves alone for now.
type Waiting struct {
	Addresses string         `json:"addresses"`
	Ranges    []WaitingRange `json:"ranges"` // the first MaxWaitingRanges
}

type WaitingRange struct {
	CIDR  netip.Prefix `json:"cidr"`
	Until time.Time    `json:"until"`
}

const MaxWaitingRanges = 500

// FreeWaiting returns the parts of released that lie inside parent and that no
// child uses again, by address. Where released ranges overlap, the later end
// counts.
func FreeWaiting(parent netip.Prefix, children []netip.Prefix, released []WaitingRange) []WaitingRange {
	released = slices.Clone(released)
	slices.SortStableFunc(released, func(a, b WaitingRange) int { return b.Until.Compare(a.Until) })
	taken := slices.Clone(children)
	var out []WaitingRange
	for _, r := range released {
		if r.CIDR = cidr.Clip(r.CIDR, parent); !r.CIDR.IsValid() {
			continue
		}
		for _, p := range cidr.Subtract(r.CIDR, taken) {
			out = append(out, WaitingRange{CIDR: p, Until: r.Until})
			taken = append(taken, p)
		}
	}
	slices.SortFunc(out, func(a, b WaitingRange) int { return a.CIDR.Addr().Compare(b.CIDR.Addr()) })
	return out
}

// NewWaiting sums up FreeWaiting, nil when nothing waits.
func NewWaiting(ranges []WaitingRange) *Waiting {
	if len(ranges) == 0 {
		return nil
	}
	sum := cidr.SumSizes(WaitingPrefixes(ranges))
	return &Waiting{Addresses: sum.String(), Ranges: ranges[:min(len(ranges), MaxWaitingRanges)]}
}

// WaitingPrefixes returns the CIDRs of ranges.
func WaitingPrefixes(ranges []WaitingRange) []netip.Prefix {
	out := make([]netip.Prefix, len(ranges))
	for i, r := range ranges {
		out[i] = r.CIDR
	}
	return out
}

// Forecast is a linear fit over the last 90 days of one block or stage.
// ExhaustsAt is a UTC date, null when the trend is flat or falling.
type Forecast struct {
	ExhaustsAt  *string `json:"exhausts_at"`
	PerDay      float64 `json:"per_day"`
	BasedOnDays int     `json:"based_on_days"`
}

// CapacityPoint is the capacity of one node at the end of a UTC day.
type CapacityPoint struct {
	Day       string `json:"day"`
	Allocated string `json:"allocated"`
	Total     string `json:"total"`
}

// CapacityHistory is the daily series of one block or stage, in its family.
type CapacityHistory struct {
	Family   string          `json:"family"`
	Points   []CapacityPoint `json:"points"`
	Forecast *Forecast       `json:"forecast"`
}

// NewCapacity computes capacity of parent given its direct children.
func NewCapacity(parent netip.Prefix, children []netip.Prefix) Capacity {
	c := CapacityForFamily(FamilyOf(parent), cidr.Size(parent), cidr.SumSizes(children))
	bits, ok := cidr.LargestFree(parent, children)
	c.LargestFreePrefix = NullableInt{Set: true, Valid: ok, Value: bits}
	return c
}

// FamilyCapacity keeps IPv4 and IPv6 totals apart; a nil member means the
// node has no block of that family.
type FamilyCapacity struct {
	IPv4 *Capacity `json:"ipv4"`
	IPv6 *Capacity `json:"ipv6"`
}

// FamilyOf returns "ipv4" or "ipv6" for p.
func FamilyOf(p netip.Prefix) string {
	if p.Addr().Is4() {
		return "ipv4"
	}
	return "ipv6"
}

// CapacityForFamily is CapacityFromTotals with Family set.
func CapacityForFamily(family string, total, allocated *big.Int) Capacity {
	c := CapacityFromTotals(total, allocated)
	c.Family = family
	return c
}

// CapacityFromTotals builds a Capacity without largest_free_prefix.
func CapacityFromTotals(total, allocated *big.Int) Capacity {
	avail := new(big.Int).Sub(total, allocated)
	if avail.Sign() < 0 {
		avail.SetInt64(0)
	}
	util := 0.0
	if total.Sign() > 0 {
		util, _ = new(big.Float).Quo(new(big.Float).SetInt(allocated), new(big.Float).SetInt(total)).Float64()
	}
	return Capacity{Total: total.String(), Allocated: allocated.String(), Available: avail.String(), Utilization: util}
}

// NullableInt marshals as a number or null, and is omitted entirely when not Set.
type NullableInt struct {
	Set   bool
	Valid bool
	Value int
}

func (n NullableInt) IsZero() bool { return !n.Set }

func (n NullableInt) MarshalJSON() ([]byte, error) {
	if !n.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(n.Value)
}

// ─── Navigation ─────────────────────────────────────────────────────────────

type NodeRef struct {
	Kind Level   `json:"kind"`
	ID   string  `json:"id"`
	Name string  `json:"name"`
	CIDR *string `json:"cidr"`
}

type TreeNode struct {
	NodeRef
	Tag      *string   `json:"tag"`
	Limited  bool      `json:"limited,omitempty"` // visible only as an ancestor of a grant
	Capacity *Capacity `json:"capacity"`
	// CapacityByFamily is set on org nodes instead of Capacity.
	CapacityByFamily *FamilyCapacity `json:"capacity_by_family,omitempty"`
	ChildCount       int             `json:"child_count"`
	Children         []*TreeNode     `json:"children"`
}

type LookupMatch struct {
	Path []NodeRef `json:"path"`
}

type LookupResult struct {
	Query   string        `json:"query"`
	Matches []LookupMatch `json:"matches"`
}

// SearchResult holds the nodes whose name or CIDR matches a text query.
type SearchResult struct {
	Query     string        `json:"query"`
	Matches   []LookupMatch `json:"matches"`
	Truncated bool          `json:"truncated"` // more nodes match than were returned
}

type NextAvailable struct {
	Parent       NodeRef        `json:"parent"`
	PrefixLength int            `json:"prefix_length"`
	Candidates   []netip.Prefix `json:"candidates"`
}

type ValidateCIDRRequest struct {
	Parent struct {
		Kind Level  `json:"kind"`
		ID   string `json:"id"`
	} `json:"parent"`
	CIDR     string `json:"cidr"`
	IgnoreID string `json:"ignore_id,omitempty"`
}

type ValidateCIDRResult struct {
	Valid          bool          `json:"valid"`
	CanonicalCIDR  *netip.Prefix `json:"canonical_cidr"`
	TotalAddresses *string       `json:"total_addresses"`
	Violations     []FieldError  `json:"violations"`
	Conflicts      []Conflict    `json:"conflicts"`
	// Warnings do not stop the write.
	Warnings []FieldError `json:"warnings"`
}

// Page is a cursor-paginated list.
type Page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

// PageRequest carries list parameters from the HTTP layer.
type PageRequest struct {
	Limit  int
	Cursor string
	Query  string
	Filter ListFilter
	// Scope limits a list to the rows the caller may see, so the database
	// applies it before the limit. Nil means everything.
	Scope *Scope
}

// Scope is the set of list rows a caller may see: all of them, or only IDs.
type Scope struct {
	All bool
	IDs []string
}

// ─── Alerting ───────────────────────────────────────────────────────────────

// Alert matches Alertmanager's postableAlert (API v2).
type Alert struct {
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]string `json:"annotations"`
	StartsAt     time.Time         `json:"startsAt"`
	EndsAt       time.Time         `json:"endsAt,omitzero"`
	GeneratorURL string            `json:"generatorURL,omitempty"`
	// Status is set while a silence hides the alert; such alerts are not pushed.
	Status *AlertStatus `json:"status,omitempty"`
	// Target is set by the API only: the ids to start a silence from.
	Target *SilenceTarget `json:"target,omitempty"`
	// Nodes is set by the API only: the networks of an overlap the caller may
	// see, up to MaxAlertNodes. NodesTotal counts all of those.
	Nodes      []AlertNode `json:"nodes,omitempty"`
	NodesTotal int         `json:"nodes_total,omitempty"`

	// Scope names the nodes the alert is about, for IAM filtering. It is
	// never serialized: neither clients nor Alertmanager see it.
	Scope AlertScope `json:"-"`
}

// AlertNode is one network of an overlap.
type AlertNode struct {
	Kind Level  `json:"kind"`
	ID   string `json:"id"`
	Org  string `json:"org"`
	Name string `json:"name"` // below the org, such as "core"
	CIDR string `json:"cidr"`
}

// Fingerprint identifies an alert by its label set, as Alertmanager does.
func (a Alert) Fingerprint() string {
	keys := make([]string, 0, len(a.Labels))
	for k := range a.Labels {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(a.Labels[k])
		b.WriteByte(';')
	}
	return b.String()
}
