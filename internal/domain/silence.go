package domain

import (
	"net/netip"
	"slices"
	"time"
)

// PermAlertsSilence lets a principal silence the alerts of a block or stage.
const PermAlertsSilence Permission = "ipam.alerts.silence"

// AlertNames are the alerts the evaluator raises, which a silence can name.
var AlertNames = []string{"IpamCapacityWarning", "IpamCapacityCritical", "IpamCapacityExhaustionSoon", AlertCrossOrgOverlap, AlertSecondaryOverlap}

const (
	AlertCrossOrgOverlap  = "IpamCrossOrgOverlap"
	AlertSecondaryOverlap = "IpamSecondaryRangeOverlap"
)

// Silence states, for GET /v1/alert-silences?state=.
const (
	SilenceActive   = "active"
	SilenceDisabled = "disabled"
	SilenceExpired  = "expired"
)

// AlertStatus is the Alertmanager v2 field that names the silences hiding an alert.
type AlertStatus struct {
	SilencedBy []string `json:"silencedBy"`
}

// SilenceTarget names the nodes of an alert by id: what POST
// /v1/alert-silences takes. OtherNode is set when an overlap has exactly two
// blocks and the caller may see both.
type SilenceTarget struct {
	Node      string `json:"node"`
	OtherNode string `json:"other_node,omitempty"`
	CIDR      string `json:"cidr,omitempty"` // IpamSecondaryRangeOverlap: the range
}

// SilenceRule is an active silence as the evaluator matches it.
type SilenceRule struct {
	ID        string
	Alertname string
	Node      string       // block or stage id
	OtherNode string       // cross-org overlaps: the other block, "" for any
	CIDR      netip.Prefix // overlaps of secondary ranges: the range in block Node
}

// Matches reports whether the rule is about the alert. It hides a capacity
// alert; an overlap alert has several overlaps, see Alert.Silence.
func (s SilenceRule) Matches(a Alert) bool {
	if a.Labels["alertname"] != s.Alertname {
		return false
	}
	sc := a.Scope
	if sc.Nodes == nil {
		node := sc.Path.Block
		if sc.Level == LevelStage {
			node = sc.Path.Stage
		}
		return node == s.Node
	}
	if s.Alertname == AlertSecondaryOverlap {
		return sc.Path.Block == s.Node && s.CIDR.Overlaps(sc.Nodes[0].CIDR)
	}
	has := func(id string) bool {
		return slices.ContainsFunc(sc.Nodes, func(n OverlapNode) bool { return n.ID == id })
	}
	return has(s.Node) && (s.OtherNode == "" || has(s.OtherNode))
}

// AlertSilence is one stored silence as the API shows it.
type AlertSilence struct {
	ID        string `json:"id"`
	Alertname string `json:"alertname"`
	Node      string `json:"node"`
	NodeKind  Level  `json:"node_kind"`
	Org       string `json:"org"`
	NodeName  string `json:"node_name"` // "block" or "block/stage", as in alert labels
	// Overlaps only. OtherOrg is "another org" and the rest is omitted when the
	// caller may not see the other block.
	OtherNode     string     `json:"other_node,omitempty"`
	OtherOrg      string     `json:"other_org,omitempty"`
	OtherNodeName string     `json:"other_node_name,omitempty"`
	CIDR          *string    `json:"cidr,omitempty"` // IpamSecondaryRangeOverlap only
	Reason        string     `json:"reason"`
	Enabled       bool       `json:"enabled"`
	ExpiresAt     *time.Time `json:"expires_at"`
	State         string     `json:"state"`
	// Silencing: active and hiding a firing alert in the latest evaluation.
	Silencing bool   `json:"silencing"`
	CreatedBy string `json:"created_by"`
	UpdatedBy string `json:"updated_by"`
	Meta

	Path      NodePath  `json:"-"`
	OtherPath *NodePath `json:"-"`
}

type AlertSilenceCreate struct {
	Alertname string     `json:"alertname"`
	Node      string     `json:"node"`
	OtherNode *string    `json:"other_node"`
	CIDR      *string    `json:"cidr"`
	Reason    string     `json:"reason"`
	ExpiresAt *time.Time `json:"expires_at"`
	Enabled   *bool      `json:"enabled"`
}

type AlertSilenceUpdate struct {
	Enabled   Optional[bool]      `json:"enabled"`
	Reason    Optional[string]    `json:"reason"`
	ExpiresAt Optional[time.Time] `json:"expires_at"` // null: no end date
}
