package service

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/Nevana/cloudipam/internal/domain"
)

const anotherOrg = "another org"

// Alerts returns the active alerts the caller may see, critical ones first,
// optionally filtered by severity. A capacity alert is kept if its node is
// countable. An overlap alert is reduced to the blocks the caller can count,
// see scopeOverlap. silenced is "exclude" (also for ""), "include" or "only".
func (s *Service) Alerts(ctx context.Context, severity, silenced string) ([]domain.Alert, error) {
	if s.evals == nil {
		return []domain.Alert{}, nil
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	out := scopeAlerts(vis, s.evals.Current().Alerts, severity)
	switch silenced {
	case "include":
	case "only":
		out = slices.DeleteFunc(out, func(a domain.Alert) bool { return a.Status == nil })
	default:
		out = slices.DeleteFunc(out, func(a domain.Alert) bool { return a.Status != nil })
	}
	return out, nil
}

// scopeAlerts applies the visibility rule of Alerts to one result's alerts
// and names their nodes for the API. Silenced alerts stay in, with status.
func scopeAlerts(vis Visibility, all []domain.Alert, severity string) []domain.Alert {
	out := []domain.Alert{} // [] not null in JSON
	for _, a := range all {
		switch {
		case severity != "" && a.Labels["severity"] != severity:
		case a.Scope.Nodes != nil:
			out = append(out, scopeOverlap(vis, a)...)
		case vis.SuperAdmin() || showsCapacity(vis, a.Scope.Level, a.Scope.Path): // capacity alerts carry the node's utilization
			a.Target = &domain.SilenceTarget{Node: a.Scope.Path.At(a.Scope.Level)}
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b domain.Alert) int {
		return cmp.Or(strings.Compare(a.Labels["severity"], b.Labels["severity"]), strings.Compare(a.Fingerprint(), b.Fingerprint()))
	})
	return out
}

// scopeOverlap returns an overlap alert as the caller may see it. The nodes
// the caller cannot count are reduced to "another org" or "a network you may not see", without a number or a
// range. When the widest range is one of them, each range the caller can see
// inside it is an alert of its own, since the shared one must stay hidden.
func scopeOverlap(vis Visibility, a domain.Alert) []domain.Alert {
	var seen []domain.OverlapNode
	for _, n := range a.Scope.Nodes {
		if countable(vis, n.Level, n.Path) {
			seen = append(seen, n)
		}
	}
	if len(seen) == 0 {
		return nil
	}
	if len(seen) == len(a.Scope.Nodes) {
		return []domain.Alert{withNodes(a)}
	}
	var out []domain.Alert
	for i := 0; i < len(seen); {
		j := i + 1
		for j < len(seen) && seen[i].CIDR.Overlaps(seen[j].CIDR) {
			j++
		}
		v := a.Regroup(seen[i:j:j])
		v.Status = statusOf(v.Scope.Nodes)
		out = append(out, withNodes(v))
		i = j
	}
	return out
}

// statusOf is the status of an alert reduced to nodes: silenced when every
// overlap of all of them is.
func statusOf(nodes []domain.OverlapNode) *domain.AlertStatus {
	var ids []string
	for _, n := range nodes {
		if n.SilencedBy == nil {
			return nil
		}
		ids = append(ids, n.SilencedBy...)
	}
	slices.Sort(ids)
	return &domain.AlertStatus{SilencedBy: slices.Compact(ids)}
}

// withNodes fills in what the API adds to an overlap alert.
func withNodes(a domain.Alert) domain.Alert {
	nodes := a.Scope.Nodes
	switch {
	case a.Labels["alertname"] == domain.AlertSecondaryOverlap:
		a.Target = &domain.SilenceTarget{Node: a.Scope.Path.Block, CIDR: a.Labels["cidr"]}
	case len(nodes) == 2 && !a.Scope.Hidden:
		a.Target = &domain.SilenceTarget{Node: nodes[0].ID, OtherNode: nodes[1].ID}
	default:
		a.Target = &domain.SilenceTarget{Node: nodes[0].ID}
	}
	a.NodesTotal = len(nodes)
	for _, n := range nodes[:min(len(nodes), domain.MaxAlertNodes)] {
		a.Nodes = append(a.Nodes, domain.AlertNode{Kind: n.Level, ID: n.ID, Org: n.Org, Name: n.Name, CIDR: n.CIDR.String()})
	}
	return a
}
