package service

import (
	"context"
	"fmt"
	"maps"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/iam"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

// fakeResult serves one fixed evaluation result, like the evaluator.
type fakeResult struct{ res *domain.EvaluationResult }

func (f fakeResult) Current() *domain.EvaluationResult { return f.res }

func capRow(level domain.Level, p domain.NodePath, org, block, stage, cidr, family string, total, alloc *big.Int) domain.CapacityRow {
	return domain.CapacityRow{Level: level, Path: p, Org: org, Block: block, Stage: stage, CIDR: cidr, Family: family,
		Total: total, Allocated: alloc}
}

func withSeverity(a domain.Alert, sev string) domain.Alert {
	a.Labels = maps.Clone(a.Labels)
	a.Labels["severity"] = sev
	return a
}

var (
	statusNow = time.Now() // Status reads the real clock
	two128    = new(big.Int).Lsh(big.NewInt(1), 128)
)

// statusResult: org A (acme) has IPv4 block B (stages S1, S2) and the IPv6
// /0 block C; org Z (zeta) has IPv4 block Y. The alerts are the fixtures of
// alerts_test.go with severities.
func statusResult() *domain.EvaluationResult {
	n := big.NewInt
	return &domain.EvaluationResult{
		Version: 4, EvaluatedAt: statusNow.Add(-30 * time.Second), Interval: time.Minute,
		Replica: "ab12cd34", ReplicaName: "host1",
		Rows: []domain.CapacityRow{
			capRow(domain.LevelBlock, pB, "acme", "core", "", "10.0.0.0/16", "ipv4", n(65536), n(32768)),
			capRow(domain.LevelStage, pS1, "acme", "core", "prod", "10.0.0.0/17", "ipv4", n(32768), n(29491)),
			capRow(domain.LevelStage, pS2, "acme", "core", "dev", "10.0.128.0/17", "ipv4", n(32768), n(9830)),
			capRow(domain.LevelBlock, pC, "acme", "v6", "", "::/0", "ipv6", two128, n(0)),
			capRow(domain.LevelBlock, pY, "zeta", "edge", "", "10.0.128.0/20", "ipv4", n(4096), n(2867)),
		},
		Alerts: []domain.Alert{
			withSeverity(fixtures[0], "warning"),
			withSeverity(fixtures[1], "critical"),
			withSeverity(fixtures[2], "warning"),
			withSeverity(fixtures[3], "warning"),
			withSeverity(fixtures[4], "warning"),
		},
	}
}

type caller struct {
	name  string
	super bool
	rows  []postgres.AccessRow
}

// matrix is one caller per kind of grant the status visibility covers.
var matrix = []caller{
	{name: "super admin", super: true},
	{name: "root grant", rows: []postgres.AccessRow{{Level: domain.LevelRoot, Permissions: viewer}}},
	{name: "org grant", rows: []postgres.AccessRow{grant(domain.LevelOrg, pA, viewer)}},
	{name: "block grant", rows: []postgres.AccessRow{grant(domain.LevelBlock, pB, viewer)}},
	{name: "stage grant", rows: []postgres.AccessRow{grant(domain.LevelStage, pS1, viewer)}},
	{name: "custom role orgs.get only", rows: []postgres.AccessRow{grant(domain.LevelOrg, pA, []string{"ipam.orgs.get"})}},
	{name: "subnetwork grant only", rows: []postgres.AccessRow{grant(domain.LevelSubnetwork,
		domain.NodePath{Org: "A", Block: "B", Stage: "S1", Subnetwork: "N1"}, viewer)}},
	{name: "no grant"},
}

func statusFor(t *testing.T, c caller, res *domain.EvaluationResult) (*Service, *domain.StatusResponse) {
	t.Helper()
	s := New(nil, nil, testAuthz{access: iam.NewAccess(c.super, c.rows)}, fakeResult{res})
	st, err := s.Status(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	return s, st
}

func orgNames(st *domain.StatusResponse) []string {
	out := []string{}
	for _, o := range st.Capacity.Orgs {
		out = append(out, o.Org.Name)
	}
	return out
}

// rowIDs lists the closest-to-full node ids of both families, sorted.
func rowIDs(st *domain.StatusResponse) []string {
	out := []string{}
	for _, it := range append(slices.Clone(st.Capacity.ClosestToFull.IPv4), st.Capacity.ClosestToFull.IPv6...) {
		out = append(out, it.Path[len(it.Path)-1].ID)
	}
	slices.Sort(out)
	return out
}

func TestStatusVisibilityMatrix(t *testing.T) {
	want := map[string]struct {
		orgs   []string
		rows   []string
		alerts int
		admin  bool
	}{
		"super admin":               {[]string{"acme", "zeta"}, []string{"B", "C", "S1", "S2", "Y"}, 5, true},
		"root grant":                {[]string{"acme", "zeta"}, []string{"B", "C", "S1", "S2", "Y"}, 5, false},
		"org grant":                 {[]string{"acme"}, []string{"B", "C", "S1", "S2"}, 5, false},
		"block grant":               {[]string{}, []string{"B", "S1", "S2"}, 4, false},
		"stage grant":               {[]string{}, []string{"S1"}, 1, false},
		"custom role orgs.get only": {[]string{}, []string{}, 0, false},
		"subnetwork grant only":     {[]string{}, []string{}, 0, false},
		"no grant":                  {[]string{}, []string{}, 0, false},
	}
	for _, c := range matrix {
		t.Run(c.name, func(t *testing.T) {
			w := want[c.name]
			_, st := statusFor(t, c, statusResult())
			if got := orgNames(st); !slices.Equal(got, w.orgs) {
				t.Errorf("org lines = %v, want %v", got, w.orgs)
			}
			if got := rowIDs(st); !slices.Equal(got, w.rows) {
				t.Errorf("closest-to-full rows = %v, want %v", got, w.rows)
			}
			if got := len(st.Alerts.Items); got != w.alerts {
				t.Errorf("alerts = %d, want %d", got, w.alerts)
			}
			admin := st.Links != nil || st.Evaluation.ReplicaName != ""
			if admin != w.admin {
				t.Errorf("super-admin fields present = %v, want %v", admin, w.admin)
			}
		})
	}
}

// The dashboard and /v1/alerts?silenced=include must agree for every caller.
func TestStatusAlertsAgreeWithAlertsEndpoint(t *testing.T) {
	for _, c := range matrix {
		t.Run(c.name, func(t *testing.T) {
			s, st := statusFor(t, c, statusResult())
			alerts, err := s.Alerts(context.Background(), "", "include")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(st.Alerts.Items, alerts) {
				t.Fatalf("status alerts differ from /v1/alerts:\nstatus %v\nalerts %v", st.Alerts.Items, alerts)
			}
		})
	}
}

func TestStatusStageOnlyUserSeesNoBlockOrOrgFigures(t *testing.T) {
	_, st := statusFor(t, caller{rows: []postgres.AccessRow{grant(domain.LevelStage, pS1, viewer)}}, statusResult())
	if len(st.Capacity.Orgs) != 0 {
		t.Errorf("stage-only user gets org lines: %v", st.Capacity.Orgs)
	}
	for _, it := range st.Capacity.ClosestToFull.IPv4 {
		if it.Level != domain.LevelStage {
			t.Errorf("stage-only user gets a %s row: %v", it.Level, it.Path)
		}
	}
	if c := st.Alerts.Counts; c.Critical != 1 || c.Warning != 0 {
		t.Errorf("counts = %+v, want only the stage's critical alert", c)
	}
}

func TestStatusOrgLinesPerFamily(t *testing.T) {
	_, st := statusFor(t, caller{super: true}, statusResult())
	acme := st.Capacity.Orgs[0]
	fc := acme.CapacityByFamily
	if acme.Org.ID != "A" || fc.IPv4 == nil || fc.IPv6 == nil {
		t.Fatalf("acme line = %+v, want both families", acme)
	}
	if fc.IPv4.Total != "65536" || fc.IPv4.Allocated != "32768" {
		t.Errorf("acme IPv4 = %+v, want block B's totals", fc.IPv4)
	}
	if fc.IPv6.Total != two128.String() {
		t.Errorf("acme IPv6 total = %s, want 2^128 = %s", fc.IPv6.Total, two128)
	}
	if zeta := st.Capacity.Orgs[1].CapacityByFamily; zeta.IPv4 == nil || zeta.IPv6 != nil {
		t.Errorf("zeta = %+v, want IPv4 only", zeta)
	}
}

func TestStatusMergedOverlapCountsOnce(t *testing.T) {
	_, st := statusFor(t, caller{rows: []postgres.AccessRow{grant(domain.LevelOrg, pZ, viewer)}}, statusResult())
	if c := st.Alerts.Counts; len(st.Alerts.Items) != 1 || c.Warning != 1 || c.Critical != 0 {
		t.Fatalf("zeta owner: %d items, counts %+v; want the two redacted overlaps merged into one warning", len(st.Alerts.Items), c)
	}
}

func TestStatusClosestToFullIsCappedAndOrdered(t *testing.T) {
	res := statusResult()
	res.Rows = nil
	for i := range 12 {
		// utilizations 0.00 … 0.55; stages "s00"/"s01" tie at the top
		alloc := int64(55 - 5*i)
		if i == 0 {
			alloc = 55
		}
		p := domain.NodePath{Org: "A", Block: "B", Stage: fmt.Sprintf("S%02d", i)}
		res.Rows = append(res.Rows, capRow(domain.LevelStage, p, "acme", "core", fmt.Sprintf("s%02d", i), "10.0.0.0/24", "ipv4",
			big.NewInt(100), big.NewInt(alloc)))
	}
	_, st := statusFor(t, caller{super: true}, res)
	items := st.Capacity.ClosestToFull.IPv4
	if len(items) != closestToFull {
		t.Fatalf("got %d rows, want %d", len(items), closestToFull)
	}
	for i := 1; i < len(items); i++ {
		if items[i].Capacity.Utilization > items[i-1].Capacity.Utilization {
			t.Fatalf("not ordered by utilization: row %d (%v) after %v", i, items[i].Capacity.Utilization, items[i-1].Capacity.Utilization)
		}
	}
	if items[0].Path[2].Name != "s00" || items[1].Path[2].Name != "s01" {
		t.Errorf("tie not broken by path name: %s, %s", items[0].Path[2].Name, items[1].Path[2].Name)
	}
	if len(st.Capacity.ClosestToFull.IPv6) != 0 || st.Capacity.ClosestToFull.IPv6 == nil {
		t.Error("IPv6 list must be empty, not null")
	}
}

func TestStatusSectionStates(t *testing.T) {
	t.Run("before the first run", func(t *testing.T) {
		_, st := statusFor(t, caller{super: true}, &domain.EvaluationResult{Replica: "r1", Interval: time.Minute})
		if st.Evaluation.State != domain.StateUnavailable || st.Capacity.State != domain.StateUnavailable || st.Evaluation.EvaluatedAt != nil {
			t.Fatalf("state = %s, evaluated_at = %v; want unavailable and null", st.Evaluation.State, st.Evaluation.EvaluatedAt)
		}
		if st.Capacity.Orgs == nil || st.Alerts.Items == nil {
			t.Error("unavailable sections must send empty arrays, not null")
		}
	})
	t.Run("fresh", func(t *testing.T) {
		_, st := statusFor(t, caller{super: true}, statusResult())
		if st.Evaluation.State != domain.StateOK || st.Alerts.State != domain.StateOK {
			t.Fatalf("state = %s, want ok", st.Evaluation.State)
		}
	})
	t.Run("stale", func(t *testing.T) {
		res := statusResult()
		res.EvaluatedAt = time.Now().Add(-4 * res.Interval)
		_, st := statusFor(t, caller{super: true}, res)
		if st.Evaluation.State != domain.StateStale || st.Capacity.State != domain.StateStale {
			t.Fatalf("state = %s, want stale after 4 intervals", st.Evaluation.State)
		}
	})
}

func TestStatusLastErrorIsForSuperAdminsOnly(t *testing.T) {
	res := statusResult()
	res.LastError, res.LastErrorAt = "load data: connection refused", res.EvaluatedAt.Add(time.Minute)
	_, admin := statusFor(t, caller{super: true}, res)
	if !admin.Evaluation.LastRunFailed || admin.Evaluation.LastError == "" || admin.Evaluation.LastErrorAt == nil {
		t.Errorf("super admin: failed %v, error %q, at %v", admin.Evaluation.LastRunFailed, admin.Evaluation.LastError, admin.Evaluation.LastErrorAt)
	}
	_, viewer := statusFor(t, matrix[1], res)
	if !viewer.Evaluation.LastRunFailed {
		t.Error("root viewer must still see that the last run failed")
	}
	if viewer.Evaluation.LastError != "" || viewer.Evaluation.LastErrorAt != nil || viewer.Evaluation.ReplicaName != "" || viewer.Links != nil {
		t.Errorf("root viewer gets super-admin fields: %+v, links %v", viewer.Evaluation, viewer.Links)
	}
}

// The org filter narrows capacity and alerts; an overlap matches its
// unnamed side only for super admins, so filtering on a hidden org shows
// nothing.
func TestStatusOrgFilter(t *testing.T) {
	cases := []struct {
		name   string
		c      caller
		org    string
		orgs   []string
		rows   []string
		alerts int
	}{
		{"super admin, acme", caller{super: true}, "A", []string{"acme"}, []string{"B", "C", "S1", "S2"}, 5},
		{"super admin, zeta", caller{super: true}, "Z", []string{"zeta"}, []string{"Y"}, 2},
		{"acme owner, acme", caller{rows: []postgres.AccessRow{grant(domain.LevelOrg, pA, viewer)}}, "A", []string{"acme"}, []string{"B", "C", "S1", "S2"}, 5},
		{"acme owner, zeta", caller{rows: []postgres.AccessRow{grant(domain.LevelOrg, pA, viewer)}}, "Z", []string{}, []string{}, 0},
		{"zeta owner, zeta", caller{rows: []postgres.AccessRow{grant(domain.LevelOrg, pZ, viewer)}}, "Z", []string{"zeta"}, []string{"Y"}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := New(nil, nil, testAuthz{access: iam.NewAccess(tc.c.super, tc.c.rows)}, fakeResult{statusResult()})
			st, err := s.Status(context.Background(), tc.org)
			if err != nil {
				t.Fatal(err)
			}
			if got := orgNames(st); !slices.Equal(got, tc.orgs) {
				t.Errorf("org lines = %v, want %v", got, tc.orgs)
			}
			if got := rowIDs(st); !slices.Equal(got, tc.rows) {
				t.Errorf("closest-to-full rows = %v, want %v", got, tc.rows)
			}
			if got := len(st.Alerts.Items); got != tc.alerts {
				t.Errorf("alerts = %d, want %d", got, tc.alerts)
			}
		})
	}
}

func TestStatusRunningOutSoonestIsOrderedByDate(t *testing.T) {
	res := statusResult()
	res.Rows = nil
	date := func(s string) *string { return &s }
	for i, d := range []*string{date("2027-03-01"), date("2027-01-15"), nil, date("2027-01-15")} {
		p := domain.NodePath{Org: "A", Block: "B", Stage: fmt.Sprintf("S%d", i)}
		row := capRow(domain.LevelStage, p, "acme", "core", fmt.Sprintf("s%d", i), "10.0.0.0/24", "ipv4", big.NewInt(100), big.NewInt(10))
		row.Forecast = &domain.Forecast{ExhaustsAt: d, PerDay: 1, BasedOnDays: 30}
		res.Rows = append(res.Rows, row)
	}
	_, st := statusFor(t, caller{super: true}, res)
	var got []string
	for _, it := range st.Capacity.RunningOutSoonest.IPv4 {
		got = append(got, it.Path[2].Name+"="+*it.Capacity.Forecast.ExhaustsAt)
	}
	if want := "s1=2027-01-15 s3=2027-01-15 s0=2027-03-01"; strings.Join(got, " ") != want {
		t.Errorf("running out soonest = %v, want %s (flat trend left out, ties by name)", got, want)
	}
	if st.Capacity.RunningOutSoonest.IPv6 == nil {
		t.Error("IPv6 list must be empty, not null")
	}
}
