package service

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Nevana/cloudIPAM/internal/domain"
)

const anotherOrg = "another org"

// Alerts returns the active alerts the caller may see, optionally filtered
// by severity. A capacity alert is kept if its node is countable. A
// cross-org overlap is shown from each side the caller can count: with full
// labels when both sides are countable, otherwise with the other side
// reduced to "another org". Redacted copies with identical labels are
// merged, so the caller cannot count the hidden blocks. silenced is
// "exclude" (also for ""), "include" or "only".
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
// and names their nodes in Target. Silenced alerts stay in, with status.
func scopeAlerts(vis Visibility, all []domain.Alert, severity string) []domain.Alert {
	if severity != "" {
		all = slices.DeleteFunc(slices.Clone(all), func(a domain.Alert) bool { return a.Labels["severity"] != severity })
	}
	if vis.SuperAdmin() {
		out := make([]domain.Alert, len(all)) // [] not null in JSON
		for i, a := range all {
			out[i] = targeted(a)
		}
		return out
	}
	merged := map[string]domain.Alert{}
	keep := func(a domain.Alert) {
		a = targeted(a)
		fp := a.Fingerprint()
		prev, ok := merged[fp]
		if ok && prev.StartsAt.Before(a.StartsAt) {
			a, prev = prev, a
		}
		if ok && prev.Status == nil { // merged copies count as silenced only if all of them are
			a.Status = nil
		}
		merged[fp] = a
	}
	for _, a := range all {
		sc := a.Scope
		if sc.Other == nil { // capacity alerts carry the node's utilization
			if showsCapacity(vis, sc.Level, sc.Path) {
				keep(a)
			}
			continue
		}
		own := countable(vis, domain.LevelBlock, sc.Path)
		other := countable(vis, domain.LevelBlock, *sc.Other)
		switch {
		case own && other:
			keep(a)
		case own:
			keep(redactOverlap(a, false))
		case other:
			keep(redactOverlap(a, true))
		}
	}
	out := append([]domain.Alert{}, slices.Collect(maps.Values(merged))...) // [] not null in JSON
	slices.SortFunc(out, func(a, b domain.Alert) int { return strings.Compare(a.Fingerprint(), b.Fingerprint()) })
	return out
}

// targeted returns a with Target set from its scope, unless redactOverlap set it.
func targeted(a domain.Alert) domain.Alert {
	if a.Target != nil {
		return a
	}
	t := &domain.SilenceTarget{Node: a.Scope.Path.Block}
	if a.Scope.Level == domain.LevelStage {
		t.Node = a.Scope.Path.Stage
	}
	if a.Scope.Other != nil {
		t.OtherNode = a.Scope.Other.Block
	}
	a.Target = t
	return a
}

// redactOverlap returns a copy of an overlap alert that names only one
// side; swap makes side B the named one. The evaluator's alert is shared
// between requests, so its maps are copied, not changed.
func redactOverlap(a domain.Alert, swap bool) domain.Alert {
	labels := maps.Clone(a.Labels)
	ann := maps.Clone(a.Annotations)
	if swap {
		labels["org"], labels["block"], labels["cidr"] = a.Scope.OtherOrg, a.Scope.OtherBlock, a.Scope.OtherCIDR
	}
	labels["other_org"] = anotherOrg
	delete(labels, "other_block")
	delete(labels, "other_cidr")
	ann["summary"] = fmt.Sprintf("%s/%s (%s) overlaps a block in another org", labels["org"], labels["block"], labels["cidr"])
	a.Labels, a.Annotations = labels, ann
	if swap {
		a.Scope = domain.AlertScope{Level: domain.LevelBlock, Path: *a.Scope.Other}
	}
	a.Target = &domain.SilenceTarget{Node: a.Scope.Path.Block} // the hidden block stays hidden
	return a
}
