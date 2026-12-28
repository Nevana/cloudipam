package service

import (
	"cmp"
	"context"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
)

const (
	// staleAfter intervals without a successful run marks the data stale;
	// Alertmanager drops pushed alerts after 4.
	staleAfter = 3
	// closestToFull is the length of each closest-to-full list.
	closestToFull = 10

	failedSignInsURL = "/activity?action=sign_in_failed&since=24h"
)

// Status returns the caller's view of the current evaluation result. It
// reads only memory: the rows are filtered by visibility first and then
// added up, so no figure covers a node the caller cannot count. A non-empty
// org narrows capacity and alerts to that org; the freshness is unchanged.
func (s *Service) Status(ctx context.Context, org string) (*domain.StatusResponse, error) {
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	res := &domain.EvaluationResult{}
	if s.evals != nil {
		res = s.evals.Current()
	}
	return buildStatus(vis, res, time.Now(), org), nil
}

func buildStatus(vis Visibility, res *domain.EvaluationResult, now time.Time, org string) *domain.StatusResponse {
	head := domain.Section{State: domain.StateOK, Source: "evaluation"}
	switch {
	case res.Version == 0:
		head.State, head.Error = domain.StateUnavailable, "no evaluation has completed yet"
	case now.Sub(res.EvaluatedAt) > staleAfter*res.Interval:
		head.State = domain.StateStale
	}
	if res.Version > 0 {
		t := res.EvaluatedAt
		head.AsOf = &t
	}

	ev := domain.EvaluationSection{
		Section: head, EvaluatedAt: head.AsOf, Replica: res.Replica,
		IntervalSeconds: int(res.Interval / time.Second), LastRunFailed: res.LastRunFailed(),
	}
	out := &domain.StatusResponse{Evaluation: ev}
	if vis.SuperAdmin() {
		out.Evaluation.ReplicaName = res.ReplicaName
		out.Evaluation.LastError = res.LastError
		if !res.LastErrorAt.IsZero() {
			t := res.LastErrorAt
			out.Evaluation.LastErrorAt = &t
		}
		out.Links = &domain.StatusLinks{FailedSignIns: failedSignInsURL}
	}

	rows := res.Rows
	if org != "" {
		rows = slices.DeleteFunc(slices.Clone(rows), func(r domain.CapacityRow) bool { return r.Path.Org != org })
	}
	out.Capacity = domain.CapacitySection{
		Section: head, Orgs: orgLines(vis, rows),
		ClosestToFull:     domain.FamilyItems{IPv4: []domain.CapacityItem{}, IPv6: []domain.CapacityItem{}},
		RunningOutSoonest: domain.FamilyItems{IPv4: []domain.CapacityItem{}, IPv6: []domain.CapacityItem{}},
	}
	for _, row := range rows {
		if !showsCapacity(vis, row.Level, row.Path) {
			continue
		}
		item := capacityItem(row)
		closest, soonest := &out.Capacity.ClosestToFull.IPv6, &out.Capacity.RunningOutSoonest.IPv6
		if row.Family == "ipv4" {
			closest, soonest = &out.Capacity.ClosestToFull.IPv4, &out.Capacity.RunningOutSoonest.IPv4
		}
		*closest = append(*closest, item)
		if row.Forecast != nil && row.Forecast.ExhaustsAt != nil {
			*soonest = append(*soonest, item)
		}
	}
	out.Capacity.RunningOutSoonest.IPv4 = topByExhaustion(out.Capacity.RunningOutSoonest.IPv4)
	out.Capacity.RunningOutSoonest.IPv6 = topByExhaustion(out.Capacity.RunningOutSoonest.IPv6)
	out.Capacity.ClosestToFull.IPv4 = topByUtilization(out.Capacity.ClosestToFull.IPv4)
	out.Capacity.ClosestToFull.IPv6 = topByUtilization(out.Capacity.ClosestToFull.IPv6)

	items := scopeAlerts(vis, res.Alerts, "")
	if org != "" {
		items = slices.DeleteFunc(items, func(a domain.Alert) bool { return !alertInOrg(a, org) })
	}
	out.Alerts = domain.AlertsSection{Section: head}
	for _, a := range items {
		switch {
		case a.Status != nil: // shown, but not counted as needing attention
			out.Alerts.Counts.Silenced++
		case a.Labels["severity"] == "warning":
			out.Alerts.Counts.Warning++
		case a.Labels["severity"] == "critical":
			out.Alerts.Counts.Critical++
		}
	}
	// Silenced ones last; GET /v1/alerts pages through all of them.
	slices.SortStableFunc(items, func(a, b domain.Alert) int {
		return cmp.Compare(silenced(a), silenced(b))
	})
	out.Alerts.Items = items[:min(len(items), statusAlerts)]
	return out
}

// statusAlerts is how many alerts the status lists.
const statusAlerts = 100

func silenced(a domain.Alert) int {
	if a.Status != nil {
		return 1
	}
	return 0
}

// alertInOrg reports whether an already scoped alert concerns org. An overlap
// counts for every org the caller sees in it, and only for those: anything
// else would tell them that a hidden org's block overlaps theirs.
func alertInOrg(a domain.Alert, org string) bool {
	return a.Scope.Path.Org == org || slices.ContainsFunc(a.Scope.Nodes, func(n domain.OverlapNode) bool { return n.Path.Org == org })
}

// orgLines sums each org's block rows per family, for the orgs whose
// capacity the caller may see (the rule of the tree and the org endpoints).
// Orgs with no blocks have no line.
func orgLines(vis Visibility, rows []domain.CapacityRow) []domain.OrgCapacity {
	type acc struct {
		name   string
		totals map[string][2]*big.Int // family → total, allocated
	}
	orgs := map[string]*acc{}
	for _, row := range rows {
		if row.Level != domain.LevelBlock || !showsCapacity(vis, domain.LevelOrg, domain.NodePath{Org: row.Path.Org}) {
			continue
		}
		o, ok := orgs[row.Path.Org]
		if !ok {
			o = &acc{name: row.Org, totals: map[string][2]*big.Int{}}
			orgs[row.Path.Org] = o
		}
		t, ok := o.totals[row.Family]
		if !ok {
			t = [2]*big.Int{new(big.Int), new(big.Int)}
			o.totals[row.Family] = t
		}
		t[0].Add(t[0], row.Total)
		t[1].Add(t[1], row.Allocated)
	}
	out := []domain.OrgCapacity{}
	for id, o := range orgs {
		line := domain.OrgCapacity{Org: domain.NodeRef{Kind: domain.LevelOrg, ID: id, Name: o.name}}
		for fam, t := range o.totals {
			c := domain.CapacityForFamily(fam, t[0], t[1])
			if fam == "ipv4" {
				line.CapacityByFamily.IPv4 = &c
			} else {
				line.CapacityByFamily.IPv6 = &c
			}
		}
		out = append(out, line)
	}
	slices.SortFunc(out, func(a, b domain.OrgCapacity) int {
		return cmp.Or(strings.Compare(a.Org.Name, b.Org.Name), strings.Compare(a.Org.ID, b.Org.ID))
	})
	return out
}

func capacityItem(row domain.CapacityRow) domain.CapacityItem {
	cidr := row.CIDR
	path := []domain.NodeRef{
		{Kind: domain.LevelOrg, ID: row.Path.Org, Name: row.Org},
		{Kind: domain.LevelBlock, ID: row.Path.Block, Name: row.Block},
	}
	if row.Level == domain.LevelStage {
		path = append(path, domain.NodeRef{Kind: domain.LevelStage, ID: row.Path.Stage, Name: row.Stage})
	}
	path[len(path)-1].CIDR = &cidr
	return domain.CapacityItem{
		Path: path, Level: row.Level,
		Capacity: withForecast(domain.CapacityForFamily(row.Family, row.Total, row.Allocated), row.Forecast),
	}
}

func withForecast(c domain.Capacity, f *domain.Forecast) domain.Capacity {
	c.Forecast = f
	return c
}

// topByExhaustion orders by forecast date, earliest first, then by path
// names, and keeps the first closestToFull.
func topByExhaustion(items []domain.CapacityItem) []domain.CapacityItem {
	slices.SortFunc(items, func(a, b domain.CapacityItem) int {
		return cmp.Or(strings.Compare(*a.Capacity.Forecast.ExhaustsAt, *b.Capacity.Forecast.ExhaustsAt),
			strings.Compare(pathKey(a.Path), pathKey(b.Path)))
	})
	return items[:min(len(items), closestToFull)]
}

// topByUtilization orders by utilization, highest first, then by path names
// so the order is stable between polls, and keeps the first closestToFull.
func topByUtilization(items []domain.CapacityItem) []domain.CapacityItem {
	slices.SortFunc(items, func(a, b domain.CapacityItem) int {
		return cmp.Or(cmp.Compare(b.Capacity.Utilization, a.Capacity.Utilization),
			strings.Compare(pathKey(a.Path), pathKey(b.Path)))
	})
	return items[:min(len(items), closestToFull)]
}

func pathKey(p []domain.NodeRef) string {
	names := make([]string, len(p))
	for i, n := range p {
		names[i] = n.Name
	}
	return strings.Join(names, "/")
}
