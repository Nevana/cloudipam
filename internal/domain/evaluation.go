package domain

import (
	"math/big"
	"time"
)

// CapacityRow is one block or stage in an evaluation.
type CapacityRow struct {
	Level     Level
	Path      NodePath // ids, for IAM checks
	Org       string   // names, for labels
	Block     string
	Stage     string
	CIDR      string
	Family    string // "ipv4" or "ipv6"
	Total     *big.Int
	Allocated *big.Int
	Forecast  *Forecast // nil without enough history
}

// NodeID is the id of the block or stage the row is about.
func (c CapacityRow) NodeID() string {
	if c.Level == LevelStage {
		return c.Path.Stage
	}
	return c.Path.Block
}

// EvaluationInput is what the evaluator reads from the database, in one
// consistent transaction. ("Snapshot" means audit before/after rows.)
type EvaluationInput struct {
	Rows            []CapacityRow
	SubnetAllocated map[[2]string]*big.Int // (org, block) → addresses held by subnetworks
	Counts          map[Level]int
	CrossOrg        []CrossOrgOverlap
	Silences        []SilenceRule // active ones only
}

// EvaluationResult is one evaluator run on this replica. Alerts, gauges and
// /v1/status all read the same result, so they agree. It is never changed
// after it is published.
type EvaluationResult struct {
	Version     uint64    // +1 per successful run; 0 before the first one
	EvaluatedAt time.Time // start of the successful read
	Replica     string    // opaque random id, generated at process start
	ReplicaName string    // hostname; super admins only
	Interval    time.Duration
	Rows        []CapacityRow
	Overlaps    []CrossOrgOverlap
	Alerts      []Alert // with scope, sorted by fingerprint
	LastError   string  // "" until a run fails
	LastErrorAt time.Time
}

// LastRunFailed reports whether a run failed after the last successful one.
func (r *EvaluationResult) LastRunFailed() bool {
	return !r.LastErrorAt.IsZero() && r.LastErrorAt.After(r.EvaluatedAt)
}

// CrossOrgOverlap is one pair of overlapping blocks in different orgs,
// reported once with the lower block id as side A.
type CrossOrgOverlap struct {
	PathA, PathB        NodePath
	OrgA, BlockA, CIDRA string
	OrgB, BlockB, CIDRB string
}

// AlertScope is what an alert is about: the node at Level/Path, and for a
// cross-org overlap also the other block (side B).
type AlertScope struct {
	Level                           Level
	Path                            NodePath
	Other                           *NodePath
	OtherOrg, OtherBlock, OtherCIDR string
}
