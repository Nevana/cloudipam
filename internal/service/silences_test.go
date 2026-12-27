package service

import (
	"context"
	"testing"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/iam"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

func TestAlertsSilencedFilterAndTarget(t *testing.T) {
	quiet := capacityAlert(domain.LevelStage, pS1, "B/S1")
	quiet.Status = &domain.AlertStatus{SilencedBy: []string{"s1"}}
	evals := fakeEvals{capacityAlert(domain.LevelBlock, pB, "B"), quiet,
		overlapOf(t0, blockNode(pB, "a", "10.0.0.0/16"), blockNode(pY, "z", "10.0.128.0/20"))}
	s := New(nil, nil, testAuthz{access: iam.NewAccess(false, []postgres.AccessRow{grant(domain.LevelOrg, pA, viewer)})}, evals)
	for mode, want := range map[string][]string{"": {"B", ""}, "exclude": {"B", ""}, "include": {"B", "B/S1", ""}, "only": {"B/S1"}} {
		got, err := s.Alerts(context.Background(), "", mode)
		if err != nil {
			t.Fatal(err)
		}
		if g := nodes(got); len(g) != len(want) {
			t.Errorf("silenced=%q: got %v, want %v", mode, g, want)
		}
	}
	got, _ := s.Alerts(context.Background(), "", "include")
	for _, a := range got {
		switch a.Labels["node"] {
		case "B/S1":
			if a.Target == nil || a.Target.Node != "S1" || a.Status == nil {
				t.Errorf("stage alert target %+v status %+v, want S1 and silenced", a.Target, a.Status)
			}
		case "":
			if a.Target == nil || a.Target.Node != "B" || a.Target.OtherNode != "" {
				t.Errorf("redacted overlap must name only its own block: %+v", a.Target)
			}
		}
	}
	if evals[0].Target != nil {
		t.Error("scoping changed the evaluator's alert")
	}
}

func TestScopeSilence(t *testing.T) {
	overlap := func() *domain.AlertSilence {
		other := pY
		return &domain.AlertSilence{ID: "s", Alertname: domain.AlertCrossOrgOverlap, Node: "B", NodeKind: domain.LevelBlock, Org: "a", NodeName: "B",
			Path: pB, OtherNode: "Y", OtherOrg: "z", OtherNodeName: "Y", OtherPath: &other}
	}
	vis := func(rows ...postgres.AccessRow) Visibility { return iam.NewAccess(false, rows) }

	if x := scopeSilence(vis(grant(domain.LevelOrg, pA, viewer), grant(domain.LevelOrg, pZ, viewer)), overlap()); x == nil || x.OtherNode != "Y" {
		t.Errorf("both sides visible: %+v, want unredacted", x)
	}
	if x := scopeSilence(vis(grant(domain.LevelOrg, pA, viewer)), overlap()); x == nil || x.OtherOrg != anotherOrg || x.OtherNode != "" || x.OtherNodeName != "" {
		t.Errorf("own side only: %+v, want the other block hidden", x)
	}
	if x := scopeSilence(vis(grant(domain.LevelOrg, pZ, viewer)), overlap()); x == nil || x.Node != "Y" || x.Org != "z" || x.OtherOrg != anotherOrg || x.OtherNode != "" {
		t.Errorf("other side only: %+v, want it seen from Y with B hidden", x)
	}
	if x := scopeSilence(vis(grant(domain.LevelStage, pS2, viewer)), overlap()); x != nil {
		t.Errorf("neither side countable: %+v, want hidden", x)
	}
	stage := &domain.AlertSilence{Alertname: "IpamCapacityWarning", NodeKind: domain.LevelStage, Path: pS1}
	if scopeSilence(vis(grant(domain.LevelStage, pS2, viewer)), stage) != nil {
		t.Error("a viewer of S2 sees the silence of S1")
	}
	if scopeSilence(vis(grant(domain.LevelBlock, pB, viewer)), stage) == nil {
		t.Error("a viewer of the block does not see the silence of its stage")
	}
}

func TestStatusListsButDoesNotCountSilencedAlerts(t *testing.T) {
	res := statusResult()
	res.Alerts = []domain.Alert{withSeverity(fixtures[0], "warning"), withSeverity(fixtures[1], "critical")}
	res.Alerts[1].Status = &domain.AlertStatus{SilencedBy: []string{"s1"}}
	_, st := statusFor(t, caller{super: true}, res)
	if c := st.Alerts.Counts; len(st.Alerts.Items) != 2 || c.Warning != 1 || c.Critical != 0 || c.Silenced != 1 {
		t.Errorf("status lists %d alerts with counts %+v, want 2 listed, 1 warning, 0 critical, 1 silenced", len(st.Alerts.Items), c)
	}
}
