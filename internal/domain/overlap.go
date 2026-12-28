package domain

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// OverlapNode is one network that shares addresses with another one.
type OverlapNode struct {
	Level Level
	ID    string
	Path  NodePath
	Org   string
	Name  string // below the org, such as "core"
	CIDR  netip.Prefix
	// SilencedBy names the silences that hide every overlap of this node; nil
	// while at least one of them is not hidden.
	SilencedBy []string
}

// What secondary_range_overlap can be.
const (
	OverlapWarn   = "warn"
	OverlapReject = "reject"
)

// GroupOverlaps sorts nodes into groups that share a range. CIDRs are nested
// or apart, so a group is everything inside its widest range, which comes
// first. Nodes that overlap nothing are left out.
func GroupOverlaps(nodes []OverlapNode) [][]OverlapNode {
	nodes = slices.Clone(nodes)
	slices.SortFunc(nodes, func(a, b OverlapNode) int {
		return cmp.Or(a.CIDR.Addr().Compare(b.CIDR.Addr()), cmp.Compare(a.CIDR.Bits(), b.CIDR.Bits()),
			strings.Compare(a.Org, b.Org), strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	var out [][]OverlapNode
	for i := 0; i < len(nodes); {
		j := i + 1
		for j < len(nodes) && nodes[i].CIDR.Overlaps(nodes[j].CIDR) {
			j++
		}
		if j-i > 1 {
			out = append(out, nodes[i:j:j])
		}
		i = j
	}
	return out
}

// WithoutAccepted drops the nodes inside an accepted range: every overlap
// they have lies in that range too.
func WithoutAccepted(nodes []OverlapNode, accepted []netip.Prefix) []OverlapNode {
	return slices.DeleteFunc(slices.Clone(nodes), func(n OverlapNode) bool {
		return slices.ContainsFunc(accepted, func(a netip.Prefix) bool {
			return a.Bits() <= n.CIDR.Bits() && a.Overlaps(n.CIDR)
		})
	})
}

const (
	overlapNamesInSummary = 3
	overlapNamesInText    = 20
	// MaxAlertNodes caps the nodes an alert lists in the API.
	MaxAlertNodes = 100
)

// CrossOrgOverlapAlert is IpamCrossOrgOverlap for one group of blocks. hidden
// says that the group has blocks the reader may not see. The labels name only
// the range, so the alert stays the same one when an org joins or leaves.
func CrossOrgOverlapAlert(group []OverlapNode, hidden bool) Alert {
	names := make([]string, len(group))
	for i, n := range group {
		names[i] = fmt.Sprintf("%s/%s (%s)", n.Org, n.Name, n.CIDR)
	}
	other := ""
	if hidden {
		other = "a block in another org"
	}
	return overlapAlert(AlertCrossOrgOverlap, nil, group, hidden,
		"Overlap between orgs in %s: "+joinNames(names, overlapNamesInSummary, other),
		"Blocks in different orgs may overlap, but traffic between these orgs cannot be routed without NAT. Blocks: "+
			joinNames(names, overlapNamesInText, other)+".")
}

// SecondaryOverlapAlert is IpamSecondaryRangeOverlap for one group of
// secondary ranges and subnetworks of a block.
func SecondaryOverlapAlert(group []OverlapNode, hidden bool) Alert {
	names := make([]string, len(group))
	for i, n := range group {
		names[i] = fmt.Sprintf("%s %s (%s)", strings.ReplaceAll(string(n.Level), "_", " "), n.Name, n.CIDR)
	}
	other := ""
	if hidden {
		other = "a network you may not see"
	}
	block, _, _ := strings.Cut(group[0].Name, "/")
	return overlapAlert(AlertSecondaryOverlap, map[string]string{"org": group[0].Org, "block": block}, group, hidden,
		fmt.Sprintf("Overlap with a secondary range in %s/%s, %%s: %s", group[0].Org, block, joinNames(names, overlapNamesInSummary, other)),
		"Most clouds refuse overlapping ranges in one network. That is fine when these subnetworks are in separate networks. Networks: "+
			joinNames(names, overlapNamesInText, other)+".")
}

// Regroup is the alert a reader gets who may see only group of its nodes.
func (a Alert) Regroup(group []OverlapNode) Alert {
	build := CrossOrgOverlapAlert
	if a.Labels["alertname"] == AlertSecondaryOverlap {
		build = SecondaryOverlapAlert
	}
	out := build(group, true)
	out.StartsAt, out.GeneratorURL = a.StartsAt, a.GeneratorURL
	return out
}

func overlapAlert(name string, labels map[string]string, group []OverlapNode, hidden bool, summary, description string) Alert {
	widest := group[0].CIDR.String()
	all := map[string]string{"alertname": name, "severity": "warning", "service": "cloudipam", "cidr": widest}
	for k, v := range labels {
		all[k] = v
	}
	return Alert{
		Labels:      all,
		Annotations: map[string]string{"summary": strings.Replace(summary, "%s", widest, 1), "description": description},
		Scope:       AlertScope{Level: group[0].Level, Path: group[0].Path, Nodes: group, Hidden: hidden},
	}
}

// joinNames lists up to limit names, then how many more there are, then other.
func joinNames(names []string, limit int, other string) string {
	parts := names
	if len(names) > limit {
		parts = append(slices.Clone(names[:limit]), fmt.Sprintf("%d more", len(names)-limit))
	}
	if other != "" {
		parts = append(slices.Clone(parts), other)
	}
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// silenceOverlaps marks the nodes of one group whose overlaps are all hidden
// by rules, and the alert when that is true of every node. An overlap is
// hidden by a silence on either block, or by one that names both.
func silenceOverlaps(a *Alert, rules []SilenceRule) {
	single := map[string][]string{}           // block → silences of all its overlaps
	pairs := map[string]map[string][]string{} // block → other block → silences
	add := func(x, y, id string) {
		if pairs[x] == nil {
			pairs[x] = map[string][]string{}
		}
		pairs[x][y] = append(pairs[x][y], id)
	}
	for _, r := range rules {
		switch {
		case r.Alertname != a.Labels["alertname"]:
		case r.OtherNode == "":
			single[r.Node] = append(single[r.Node], r.ID)
		default:
			add(r.Node, r.OtherNode, r.ID)
			add(r.OtherNode, r.Node, r.ID)
		}
	}
	if len(single)+len(pairs) == 0 {
		return
	}

	group := slices.Clone(a.Scope.Nodes)
	parent := make([]int, len(group)) // the narrowest earlier range around each node, -1 for the first
	var open []int
	for i, n := range group {
		for len(open) > 0 && !group[open[len(open)-1]].CIDR.Overlaps(n.CIDR) {
			open = open[:len(open)-1]
		}
		parent[i] = -1
		if len(open) > 0 {
			parent[i] = open[len(open)-1]
		}
		open = append(open, i)
	}
	// hides returns the silences of the overlap of i and j. A group can have
	// many overlaps, but the loops below stop at the first one not hidden.
	hides := func(i, j int) []string {
		x, y := group[i].ID, group[j].ID
		return slices.Concat(single[x], single[y], pairs[x][y])
	}
	silenced := true
	var ids []string
	for i := range group {
		var by []string
		ok := true
		visit := func(j int) bool {
			h := hides(i, j)
			by = append(by, h...)
			ok = len(h) > 0
			return ok
		}
		if own := single[group[i].ID]; own != nil {
			by = own
		} else {
			for j := parent[i]; j >= 0 && visit(j); j = parent[j] {
			}
			for j := i + 1; ok && j < len(group) && group[i].CIDR.Overlaps(group[j].CIDR) && visit(j); j++ {
			}
		}
		if !ok {
			silenced = false
			continue
		}
		slices.Sort(by)
		group[i].SilencedBy = slices.Compact(slices.Clone(by))
		ids = append(ids, group[i].SilencedBy...)
	}
	a.Scope.Nodes = group
	if silenced {
		slices.Sort(ids)
		a.Status = &AlertStatus{SilencedBy: slices.Compact(ids)}
	}
}

// Silence marks the alert when active silences hide it.
func (a *Alert) Silence(rules []SilenceRule) {
	if a.Labels["alertname"] == AlertCrossOrgOverlap {
		silenceOverlaps(a, rules)
		return
	}
	var ids []string
	for _, r := range rules {
		if r.Matches(*a) {
			ids = append(ids, r.ID)
		}
	}
	if ids != nil {
		a.Status = &AlertStatus{SilencedBy: ids}
		a.Scope.Nodes = slices.Clone(a.Scope.Nodes)
		for i := range a.Scope.Nodes { // the silence covers the whole range
			a.Scope.Nodes[i].SilencedBy = ids
		}
	}
}
