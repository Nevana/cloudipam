package domain

import (
	"encoding/json"
	"reflect"
	"sort"
	"time"
)

// PermAuditList lets a principal read the change history of a resource and
// everything below it.
const PermAuditList Permission = "ipam.audit.list"

// HierarchyAuditKinds are the event kinds governed by IAM bindings; all other
// kinds (users, providers, catalogs, settings, sign-ins) are for super admins.
var HierarchyAuditKinds = []string{"org", "block", "stage", "subnetwork", "secondary_range", "iam_binding"}

// AuditKinds is every resource kind that can appear in the log.
var AuditKinds = append(append([]string{}, HierarchyAuditKinds...),
	"user", "group", "group_member", "group_mapping", "identity_provider", "role",
	"hyperscaler", "stage_type", "subnet_type", "settings", "webhook", "alert", "alert_silence")

// AuditActions maps API action names to stored operations.
var AuditActions = map[string]string{
	"create": "INSERT", "update": "UPDATE", "delete": "DELETE",
	"sign_in": "SIGN_IN", "sign_in_failed": "SIGN_IN_FAILED", "sign_out": "SIGN_OUT",
	"token_created": "TOKEN_CREATED", "token_revoked": "TOKEN_REVOKED",
	"mfa_enabled": "MFA_ENABLED", "mfa_reset": "MFA_RESET",
	"password_reset": "PASSWORD_RESET",
	"alert_firing":   "ALERT_FIRING", "alert_resolved": "ALERT_RESOLVED",
	"alert_silenced": "ALERT_SILENCED", "alert_unsilenced": "ALERT_UNSILENCED",
}

// ActionOf is the inverse of AuditActions.
func ActionOf(op string) string {
	for a, o := range AuditActions {
		if o == op {
			return a
		}
	}
	return op
}

type AuditResource struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// AuditPath holds the ids of the hierarchy around the resource (the resource
// itself included), recorded when the event happened.
type AuditPath struct {
	OrgID        *string `json:"org_id"`
	BlockID      *string `json:"block_id"`
	StageID      *string `json:"stage_id"`
	SubnetworkID *string `json:"subnetwork_id"`
}

type FieldChange struct {
	Field string `json:"field"`
	Old   any    `json:"old"`
	New   any    `json:"new"`
}

type AuditEvent struct {
	ID         int64           `json:"id"`
	OccurredAt time.Time       `json:"occurred_at"`
	Actor      string          `json:"actor"`
	RequestID  *string         `json:"request_id"`
	Action     string          `json:"action"`
	Resource   AuditResource   `json:"resource"`
	Path       AuditPath       `json:"path"`
	Member     string          `json:"member,omitempty"` // for access changes and group memberships
	Changes    []FieldChange   `json:"changes"`
	Before     json.RawMessage `json:"before,omitempty"`
	After      json.RawMessage `json:"after,omitempty"`
}

// AuditScope limits which hierarchy events a caller may read: everything
// (super admins), every hierarchy event (a root grant), or events whose
// recorded path contains one of the listed ids.
type AuditScope struct {
	All         bool
	Hierarchy   bool
	Orgs        []string
	Blocks      []string
	Stages      []string
	Subnetworks []string
}

// Allows reports whether one event (kind + path) is inside the scope.
func (s AuditScope) Allows(kind string, p AuditPath) bool {
	if s.All {
		return true
	}
	hier := false
	for _, k := range HierarchyAuditKinds {
		hier = hier || k == kind
	}
	if !hier {
		return false
	}
	if s.Hierarchy {
		return true
	}
	in := func(id *string, ids []string) bool {
		if id == nil {
			return false
		}
		for _, x := range ids {
			if x == *id {
				return true
			}
		}
		return false
	}
	return in(p.OrgID, s.Orgs) || in(p.BlockID, s.Blocks) || in(p.StageID, s.Stages) || in(p.SubnetworkID, s.Subnetworks)
}

type AuditQuery struct {
	ResourceKind string
	ResourceID   string
	Descendants  bool
	Kinds        []string
	Actions      []string
	Actor        string
	RequestID    string
	Since, Until *time.Time
	Query        string
	Limit        int
	Cursor       string
}

var auditNoise = map[string]bool{"updated_at": true, "revision": true, "created_at": true, "last_login_at": true}

// DiffRows lists the fields that differ between two row snapshots, ignoring
// bookkeeping columns. Fields are sorted by name.
func DiffRows(before, after json.RawMessage) []FieldChange {
	var a, b map[string]any
	_ = json.Unmarshal(before, &a)
	_ = json.Unmarshal(after, &b)
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	out := []FieldChange{}
	for k := range keys {
		if auditNoise[k] || reflect.DeepEqual(a[k], b[k]) {
			continue
		}
		out = append(out, FieldChange{Field: k, Old: a[k], New: b[k]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Field < out[j].Field })
	return out
}
