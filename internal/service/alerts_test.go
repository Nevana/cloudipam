package service

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/iam"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

var viewer = []string{"ipam.orgs.get", "ipam.blocks.get", "ipam.stages.get", "ipam.subnetworks.get", "ipam.secondaryRanges.get"}

// Org A has block B (stages S1, S2) overlapping block Y of org Z; org A also
// has block C, which overlaps block X of org Z.
var (
	pA  = domain.NodePath{Org: "A"}
	pB  = domain.NodePath{Org: "A", Block: "B"}
	pC  = domain.NodePath{Org: "A", Block: "C"}
	pS1 = domain.NodePath{Org: "A", Block: "B", Stage: "S1"}
	pS2 = domain.NodePath{Org: "A", Block: "B", Stage: "S2"}
	pZ  = domain.NodePath{Org: "Z"}
	pY  = domain.NodePath{Org: "Z", Block: "Y"}
	pX  = domain.NodePath{Org: "Z", Block: "X"}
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

func blockNode(p domain.NodePath, org, cidr string) domain.OverlapNode {
	return domain.OverlapNode{Level: domain.LevelBlock, ID: p.Block, Path: p, Org: org, Name: p.Block, CIDR: netip.MustParsePrefix(cidr)}
}

func overlapOf(start time.Time, group ...domain.OverlapNode) domain.Alert {
	a := domain.CrossOrgOverlapAlert(group, false)
	a.StartsAt = start
	return a
}

var (
	t0       = time.Date(2026, 11, 19, 8, 0, 0, 0, time.UTC)
	fixtures = fakeEvals{
		capacityAlert(domain.LevelBlock, pB, "B"),
		capacityAlert(domain.LevelStage, pS1, "B/S1"),
		capacityAlert(domain.LevelStage, pS2, "B/S2"),
		overlapOf(t0, blockNode(pB, "a", "10.0.0.0/16"), blockNode(pY, "z", "10.0.128.0/20")),
		overlapOf(t0, blockNode(pC, "a", "10.1.0.0/16"), blockNode(pX, "z", "10.1.0.0/20")),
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
			names := make([]string, len(a.Nodes))
			for i, n := range a.Nodes {
				names[i] = n.Org + "/" + n.Name
			}
			if a.Scope.Hidden {
				names = append(names, "another org")
			}
			out["overlap:"+strings.Join(names, ">")] = true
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
	assertHides(t, got, "z/", "Y", "10.0.128.0/20")
}

// assertHides fails when an alert, as sent to the client, contains a text.
func assertHides(t *testing.T, alerts []domain.Alert, texts ...string) {
	t.Helper()
	b, err := json.Marshal(alerts)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range texts {
		if strings.Contains(string(b), x) {
			t.Errorf("the alerts name %q: %s", x, b)
		}
	}
}

// The widest range belongs to a hidden org: the caller sees only their own
// ranges, each as its own alert.
func TestAlertsHiddenWidestRange(t *testing.T) {
	a := overlapOf(t0, blockNode(pY, "z", "10.0.0.0/8"), blockNode(pB, "a", "10.0.0.0/16"), blockNode(pC, "a", "10.1.0.0/16"))
	s := New(nil, nil, testAuthz{access: iam.NewAccess(false, []postgres.AccessRow{grant(domain.LevelOrg, pA, viewer)})}, fakeEvals{a})
	got, err := s.Alerts(context.Background(), "", "")
	if err != nil || len(got) != 2 || got[0].Labels["cidr"] != "10.0.0.0/16" || got[1].Labels["cidr"] != "10.1.0.0/16" {
		t.Fatalf("got %v, %v; want one alert for each visible range", got, err)
	}
	assertHides(t, got, "z/", `"Y"`, "10.0.0.0/8")
}

func TestAlertsBothSidesVisibleKeepsFullLabels(t *testing.T) {
	got := alertsFor(t, false, grant(domain.LevelOrg, pA, viewer), grant(domain.LevelOrg, pZ, viewer))
	if n := nodes(got); !n["overlap:a/B>z/Y"] || !n["overlap:a/C>z/X"] {
		t.Fatalf("caller with both orgs: got %v, want both overlaps in full", n)
	}
}

func TestAlertsDoNotModifyEvaluatorAlerts(t *testing.T) {
	alertsFor(t, false, grant(domain.LevelBlock, pB, viewer))
	if fixtures[3].Nodes != nil || fixtures[3].Target != nil || len(fixtures[3].Scope.Nodes) != 2 {
		t.Fatalf("redaction changed the shared evaluator alert: %+v", fixtures[3])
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
	evals := fakeEvals{overlapOf(t0, blockNode(pB, "a", "10.0.0.0/16"), blockNode(pX, "z", "10.0.64.0/20"), blockNode(pY, "y", "10.0.128.0/20"))}
	s := New(nil, nil, testAuthz{access: iam.NewAccess(false, []postgres.AccessRow{grant(domain.LevelBlock, pB, viewer)})}, evals)
	got, err := s.Alerts(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].NodesTotal != 1 || strings.Contains(got[0].Annotations["summary"], "2") {
		t.Fatalf("got %v, want 1: the number of hidden blocks must not show", got)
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
		if a.Scope.Hidden {
			t.Errorf("root viewer got a redacted overlap: %v", a.Labels)
		}
	}
}
