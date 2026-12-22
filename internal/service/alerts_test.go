package service

import (
	"context"
	"testing"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/iam"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

var viewer = []string{"ipam.orgs.get", "ipam.blocks.get", "ipam.stages.get", "ipam.subnetworks.get", "ipam.secondaryRanges.get"}

// Org A has block B (stages S1, S2) overlapping block Y of org Z; org A also
// has block C, which overlaps Y too.
var (
	pA  = domain.NodePath{Org: "A"}
	pB  = domain.NodePath{Org: "A", Block: "B"}
	pC  = domain.NodePath{Org: "A", Block: "C"}
	pS1 = domain.NodePath{Org: "A", Block: "B", Stage: "S1"}
	pS2 = domain.NodePath{Org: "A", Block: "B", Stage: "S2"}
	pZ  = domain.NodePath{Org: "Z"}
	pY  = domain.NodePath{Org: "Z", Block: "Y"}
)

// testAuthz serves a fixed Access as the caller's visibility.
type testAuthz struct {
	AllowAll
	access *iam.Access
}

func (a testAuthz) Visibility(context.Context) (Visibility, error) { return a.access, nil }

type fakeEvals []domain.Alert

func (f fakeEvals) Current() *domain.EvaluationResult {
	return &domain.EvaluationResult{Version: 1, Alerts: f}
}

func grant(level domain.Level, p domain.NodePath, perms []string) postgres.AccessRow {
	return postgres.AccessRow{Level: level, ID: p.At(level), Path: p, Permissions: perms}
}

func capacityAlert(level domain.Level, p domain.NodePath, node string) domain.Alert {
	return domain.Alert{
		Labels:      map[string]string{"alertname": "IpamCapacityWarning", "org": "a", "level": string(level), "node": node},
		Annotations: map[string]string{"summary": node},
		Scope:       domain.AlertScope{Level: level, Path: p},
	}
}

func overlapAlert(a domain.NodePath, aOrg, aBlock, aCIDR string, b domain.NodePath, bOrg, bBlock, bCIDR string, start time.Time) domain.Alert {
	return domain.Alert{
		Labels: map[string]string{"alertname": "IpamCrossOrgOverlap", "org": aOrg, "block": aBlock, "cidr": aCIDR,
			"other_org": bOrg, "other_block": bBlock, "other_cidr": bCIDR},
		Annotations: map[string]string{"summary": "overlap"},
		StartsAt:    start,
		Scope:       domain.AlertScope{Level: domain.LevelBlock, Path: a, Other: &b, OtherOrg: bOrg, OtherBlock: bBlock, OtherCIDR: bCIDR},
	}
}

var (
	t0       = time.Date(2026, 11, 19, 8, 0, 0, 0, time.UTC)
	fixtures = fakeEvals{
		capacityAlert(domain.LevelBlock, pB, "B"),
		capacityAlert(domain.LevelStage, pS1, "B/S1"),
		capacityAlert(domain.LevelStage, pS2, "B/S2"),
		overlapAlert(pB, "a", "B", "10.0.0.0/16", pY, "z", "Y", "10.0.128.0/20", t0.Add(time.Minute)),
		overlapAlert(pC, "a", "C", "10.1.0.0/16", pY, "z", "Y", "10.0.128.0/20", t0),
	}
)

func alertsFor(t *testing.T, super bool, rows ...postgres.AccessRow) []domain.Alert {
	t.Helper()
	s := New(nil, nil, testAuthz{access: iam.NewAccess(super, rows)}, fixtures)
	out, err := s.Alerts(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func nodes(as []domain.Alert) map[string]bool {
	out := map[string]bool{}
	for _, a := range as {
		if a.Labels["alertname"] == "IpamCrossOrgOverlap" {
			out["overlap:"+a.Labels["org"]+"/"+a.Labels["block"]+">"+a.Labels["other_org"]] = true
		} else {
			out[a.Labels["node"]] = true
		}
	}
	return out
}

func TestAlertsNoGrantIsEmptyListNotNil(t *testing.T) {
	got := alertsFor(t, false)
	if got == nil || len(got) != 0 {
		t.Fatalf("caller without grants: got %#v, want an empty non-nil list (JSON [])", got)
	}
}

func TestAlertsSuperAdminSeesEverything(t *testing.T) {
	if got := alertsFor(t, true); len(got) != len(fixtures) {
		t.Fatalf("super admin: got %d alerts, want %d", len(got), len(fixtures))
	}
}

func TestAlertsStageGrantSeesOwnStageOnly(t *testing.T) {
	got := nodes(alertsFor(t, false, grant(domain.LevelStage, pS1, viewer)))
	if len(got) != 1 || !got["B/S1"] {
		t.Fatalf("stage-only user: got %v, want only B/S1 (no block, sibling or overlap alerts)", got)
	}
}

func TestAlertsBlockGrantSeesBlockStagesAndRedactedOverlap(t *testing.T) {
	got := alertsFor(t, false, grant(domain.LevelBlock, pB, viewer))
	n := nodes(got)
	if !n["B"] || !n["B/S1"] || !n["B/S2"] || !n["overlap:a/B>another org"] || len(n) != 4 {
		t.Fatalf("block grant: got %v", n)
	}
	for _, a := range got {
		if _, leaked := a.Labels["other_cidr"]; leaked {
			t.Errorf("redacted overlap still names the other side: %v", a.Labels)
		}
	}
}

func TestAlertsOtherSideIsSwappedAndMerged(t *testing.T) {
	// The owner of Z sees two overlaps (with B and with C) only from side Y;
	// redacted, they are identical and merge into one, keeping the earliest start.
	got := alertsFor(t, false, grant(domain.LevelOrg, pZ, viewer))
	if len(got) != 1 {
		t.Fatalf("org Z: got %d alerts, want 1 merged overlap: %v", len(got), got)
	}
	l := got[0].Labels
	if l["org"] != "z" || l["block"] != "Y" || l["cidr"] != "10.0.128.0/20" || l["other_org"] != anotherOrg {
		t.Errorf("swapped labels wrong: %v", l)
	}
	if !got[0].StartsAt.Equal(t0) {
		t.Errorf("merged alert starts at %v, want the earliest %v", got[0].StartsAt, t0)
	}
}

func TestAlertsBothSidesVisibleKeepsFullLabels(t *testing.T) {
	got := alertsFor(t, false, grant(domain.LevelOrg, pA, viewer), grant(domain.LevelOrg, pZ, viewer))
	full := 0
	for _, a := range got {
		if a.Labels["alertname"] == "IpamCrossOrgOverlap" && a.Labels["other_org"] == "z" {
			full++
		}
	}
	if full != 2 {
		t.Fatalf("caller with both orgs: got %d full overlap alerts, want 2", full)
	}
}

func TestAlertsDoNotModifyEvaluatorAlerts(t *testing.T) {
	alertsFor(t, false, grant(domain.LevelBlock, pB, viewer))
	if fixtures[3].Labels["other_cidr"] == "" || fixtures[3].Labels["other_org"] != "z" {
		t.Fatalf("redaction changed the shared evaluator alert: %v", fixtures[3].Labels)
	}
}

func TestShowsCapacity(t *testing.T) {
	for _, c := range []struct {
		name string
		rows []postgres.AccessRow
		want bool
	}{
		{"org viewer", []postgres.AccessRow{grant(domain.LevelOrg, pA, viewer)}, true},
		{"root viewer", []postgres.AccessRow{{Level: domain.LevelRoot, Permissions: viewer}}, true},
		{"block grant only", []postgres.AccessRow{grant(domain.LevelBlock, pB, viewer)}, false},
		{"stage grant only", []postgres.AccessRow{grant(domain.LevelStage, pS1, viewer)}, false},
		{"custom role without blocks.get", []postgres.AccessRow{grant(domain.LevelOrg, pA, []string{"ipam.orgs.get"})}, false},
	} {
		if got := showsCapacity(iam.NewAccess(false, c.rows), domain.LevelOrg, pA); got != c.want {
			t.Errorf("%s: org capacity shown = %v, want %v", c.name, got, c.want)
		}
	}
	blockOnly := iam.NewAccess(false, []postgres.AccessRow{grant(domain.LevelBlock, pB, []string{"ipam.blocks.get"})})
	if showsCapacity(blockOnly, domain.LevelBlock, pB) {
		t.Error("a role reading blocks but not stages must not see block capacity (it sums the stages)")
	}
	if !showsCapacity(iam.NewAccess(false, []postgres.AccessRow{grant(domain.LevelBlock, pB, viewer)}), domain.LevelBlock, pB) {
		t.Error("block viewer must see block capacity")
	}
}

func TestAlertsOwnBlockOverlappingTwoHiddenBlocksGivesOneAlert(t *testing.T) {
	pX := domain.NodePath{Org: "Z", Block: "X"}
	evals := fakeEvals{
		overlapAlert(pB, "a", "B", "10.0.0.0/16", pY, "z", "Y", "10.0.128.0/20", t0),
		overlapAlert(pB, "a", "B", "10.0.0.0/16", pX, "z", "X", "10.0.64.0/20", t0.Add(time.Minute)),
	}
	s := New(nil, nil, testAuthz{access: iam.NewAccess(false, []postgres.AccessRow{grant(domain.LevelBlock, pB, viewer)})}, evals)
	got, err := s.Alerts(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d alerts, want 1: the number of hidden blocks must not show: %v", len(got), got)
	}
	if !got[0].StartsAt.Equal(t0) {
		t.Errorf("merged alert starts at %v, want the earliest %v", got[0].StartsAt, t0)
	}
}

func TestAlertsSeverityFilter(t *testing.T) {
	evals := fakeEvals{
		withSeverity(capacityAlert(domain.LevelBlock, pB, "B"), "warning"),
		withSeverity(capacityAlert(domain.LevelStage, pS1, "B/S1"), "critical"),
	}
	for _, super := range []bool{true, false} {
		s := New(nil, nil, testAuthz{access: iam.NewAccess(super, []postgres.AccessRow{grant(domain.LevelOrg, pA, viewer)})}, evals)
		got, err := s.Alerts(context.Background(), "critical", "")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Labels["node"] != "B/S1" {
			t.Errorf("super=%v: severity=critical gave %v, want only B/S1", super, nodes(got))
		}
	}
	if len(evals[0].Labels) == 0 || evals[0].Labels["severity"] != "warning" {
		t.Error("filtering changed the evaluator's alerts")
	}
}

func TestAlertsRootGrantSeesEverythingUnredacted(t *testing.T) {
	got := alertsFor(t, false, postgres.AccessRow{Level: domain.LevelRoot, Permissions: viewer})
	if len(got) != len(fixtures) {
		t.Fatalf("root viewer: got %d alerts, want %d", len(got), len(fixtures))
	}
	for _, a := range got {
		if a.Labels["other_org"] == anotherOrg {
			t.Errorf("root viewer got a redacted overlap: %v", a.Labels)
		}
	}
}
