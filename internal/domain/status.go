package domain

import "time"

// SectionState says whether a /v1/status section can be trusted.
type SectionState string

const (
	StateOK          SectionState = "ok"          // present and fresh
	StateStale       SectionState = "stale"       // older than 3 × the evaluation interval
	StateUnavailable SectionState = "unavailable" // no successful evaluation yet
)

// Section is the header every /v1/status section carries.
type Section struct {
	State  SectionState `json:"state"`
	AsOf   *time.Time   `json:"as_of"`  // evaluation time; null before the first run
	Source string       `json:"source"` // "evaluation"
	Error  string       `json:"error,omitempty"`
}

// StatusResponse is GET /v1/status: the caller's IAM-scoped view of one
// evaluation result. Links is set for super admins only.
type StatusResponse struct {
	Evaluation EvaluationSection `json:"evaluation"`
	Capacity   CapacitySection   `json:"capacity"`
	Alerts     AlertsSection     `json:"alerts"`
	Links      *StatusLinks      `json:"links,omitempty"`
}

type EvaluationSection struct {
	Section
	EvaluatedAt     *time.Time `json:"evaluated_at"`
	Replica         string     `json:"replica"`
	ReplicaName     string     `json:"replica_name,omitempty"` // super admins only
	IntervalSeconds int        `json:"interval_seconds"`
	LastRunFailed   bool       `json:"last_run_failed"`
	LastError       string     `json:"last_error,omitempty"`    // super admins only
	LastErrorAt     *time.Time `json:"last_error_at,omitempty"` // super admins only
}

type CapacitySection struct {
	Section
	Orgs          []OrgCapacity `json:"orgs"`
	ClosestToFull FamilyItems   `json:"closest_to_full"`
	// RunningOutSoonest lists blocks and stages whose forecast ends, earliest first.
	RunningOutSoonest FamilyItems `json:"running_out_soonest"`
}

// OrgCapacity is one org line: the org's totals per family.
type OrgCapacity struct {
	Org              NodeRef        `json:"org"`
	CapacityByFamily FamilyCapacity `json:"capacity_by_family"`
}

type FamilyItems struct {
	IPv4 []CapacityItem `json:"ipv4"`
	IPv6 []CapacityItem `json:"ipv6"`
}

// CapacityItem is one block or stage; Path runs from the org down to it.
type CapacityItem struct {
	Path     []NodeRef `json:"path"`
	Level    Level     `json:"level"`
	Capacity Capacity  `json:"capacity"`
}

type AlertsSection struct {
	Section
	Counts AlertCounts `json:"counts"`
	Items  []Alert     `json:"items"`
}

type AlertCounts struct {
	Warning  int `json:"warning"`
	Critical int `json:"critical"`
	Silenced int `json:"silenced"` // listed in items, not in warning or critical
}

// StatusLinks points super admins to the views that already hold the
// details, instead of repeating them in /v1/status.
type StatusLinks struct {
	FailedSignIns string `json:"failed_sign_ins"`
}
