package alerting

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Nevana/cloudIPAM/internal/domain"
)

// fakeSource serves fixed evaluation input; set the errors to make a step fail.
type fakeSource struct {
	in          *domain.EvaluationInput
	settings    domain.Settings
	settingsErr error
	dataErr     error
}

func (f *fakeSource) EvaluationData(context.Context) (*domain.EvaluationInput, error) {
	return f.in, f.dataErr
}

func (f *fakeSource) Settings(context.Context) (*domain.Settings, error) {
	s := f.settings
	return &s, f.settingsErr
}

var (
	pB  = domain.NodePath{Org: "A", Block: "B"}
	pS1 = domain.NodePath{Org: "A", Block: "B", Stage: "S1"}
	pY  = domain.NodePath{Org: "Z", Block: "Y"}
)

// input has block B at 90% (warning) with stage S1 at 50%, and one overlap.
func input() *domain.EvaluationInput {
	return &domain.EvaluationInput{
		Rows: []domain.CapacityRow{
			{Level: domain.LevelBlock, Path: pB, Org: "acme", Block: "core", CIDR: "10.0.0.0/16", Family: "ipv4",
				Total: big.NewInt(100), Allocated: big.NewInt(90)},
			{Level: domain.LevelStage, Path: pS1, Org: "acme", Block: "core", Stage: "prod", CIDR: "10.0.0.0/17", Family: "ipv4",
				Total: big.NewInt(100), Allocated: big.NewInt(50)},
		},
		CrossOrg: []domain.CrossOrgOverlap{{PathA: pB, PathB: pY, OrgA: "acme", BlockA: "core", CIDRA: "10.0.0.0/16",
			OrgB: "globex", BlockB: "edge", CIDRB: "10.0.128.0/20"}},
		Counts:          map[domain.Level]int{},
		SubnetAllocated: map[[2]string]*big.Int{},
	}
}

func newSource() *fakeSource {
	return &fakeSource{in: input(), settings: domain.Settings{
		UtilizationWarningThreshold: 0.8, UtilizationCriticalThreshold: 0.95, AlertEvalIntervalSeconds: 60,
	}}
}

func newEvaluator(src Source) *Evaluator {
	return New(src, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), "", "r1", "host1")
}

func TestCurrentBeforeFirstRun(t *testing.T) {
	cur := newEvaluator(newSource()).Current()
	if cur.Version != 0 || len(cur.Rows) != 0 || cur.Alerts == nil || len(cur.Alerts) != 0 {
		t.Fatalf("before the first run: got version %d, %d rows, alerts %#v; want 0, 0, empty non-nil", cur.Version, len(cur.Rows), cur.Alerts)
	}
	if cur.Replica != "r1" || cur.ReplicaName != "host1" {
		t.Errorf("replica identity = %q/%q, want r1/host1", cur.Replica, cur.ReplicaName)
	}
}

func TestEvaluateSetsScopeOnAlerts(t *testing.T) {
	e := newEvaluator(newSource())
	e.evaluate(context.Background())
	cur := e.Current()
	if cur.Version != 1 || len(cur.Rows) != 2 || len(cur.Overlaps) != 1 {
		t.Fatalf("after one run: version %d, %d rows, %d overlaps; want 1, 2, 1", cur.Version, len(cur.Rows), len(cur.Overlaps))
	}
	if len(cur.Alerts) != 2 {
		t.Fatalf("got %d alerts, want the block warning and the overlap: %v", len(cur.Alerts), cur.Alerts)
	}
	for _, a := range cur.Alerts {
		switch a.Labels["alertname"] {
		case "IpamCapacityWarning":
			if a.Scope.Level != domain.LevelBlock || a.Scope.Path != pB || a.Scope.Other != nil {
				t.Errorf("capacity alert scope = %+v, want block %v", a.Scope, pB)
			}
		case "IpamCrossOrgOverlap":
			if a.Scope.Path != pB || a.Scope.Other == nil || *a.Scope.Other != pY ||
				a.Scope.OtherOrg != "globex" || a.Scope.OtherBlock != "edge" || a.Scope.OtherCIDR != "10.0.128.0/20" {
				t.Errorf("overlap alert scope = %+v", a.Scope)
			}
		default:
			t.Errorf("unexpected alert %v", a.Labels)
		}
	}
}

func TestAlertJSONHasNoScope(t *testing.T) {
	e := newEvaluator(newSource())
	e.evaluate(context.Background())
	b, err := json.Marshal(e.Current().Alerts)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "Scope") || strings.Contains(string(b), "scope") || strings.Contains(string(b), `"A"`) {
		t.Fatalf("alert JSON leaks the scope or node ids: %s", b)
	}
}

func TestVersionIncreasesPerRun(t *testing.T) {
	e := newEvaluator(newSource())
	for want := uint64(1); want <= 3; want++ {
		e.evaluate(context.Background())
		if got := e.Current().Version; got != want {
			t.Fatalf("after run %d: version %d", want, got)
		}
	}
}

func TestFailureKeepsPreviousResult(t *testing.T) {
	for _, step := range []string{"settings", "read"} {
		t.Run(step, func(t *testing.T) {
			src := newSource()
			e := newEvaluator(src)
			e.evaluate(context.Background())
			before := e.Current()

			if step == "settings" {
				src.settingsErr = errors.New("boom")
			} else {
				src.dataErr = errors.New("boom")
			}
			e.evaluate(context.Background())
			after := e.Current()
			if after.Version != before.Version || len(after.Rows) != len(before.Rows) || len(after.Alerts) != len(before.Alerts) {
				t.Fatalf("a failed run changed the result: version %d→%d, rows %d→%d, alerts %d→%d",
					before.Version, after.Version, len(before.Rows), len(after.Rows), len(before.Alerts), len(after.Alerts))
			}
			if !strings.Contains(after.LastError, "boom") || after.LastErrorAt.IsZero() || !after.LastRunFailed() {
				t.Errorf("failure not recorded: error %q at %v, failed %v", after.LastError, after.LastErrorAt, after.LastRunFailed())
			}
			if before.LastError != "" {
				t.Error("the failure was written into the previously published result")
			}

			src.settingsErr, src.dataErr = nil, nil
			e.evaluate(context.Background())
			if e.Current().LastRunFailed() {
				t.Error("a successful run after the failure still reports last_run_failed")
			}
		})
	}
}

func TestStartsAtSurvivesRuns(t *testing.T) {
	e := newEvaluator(newSource())
	e.evaluate(context.Background())
	first := map[string]time.Time{}
	for _, a := range e.Current().Alerts {
		first[a.Fingerprint()] = a.StartsAt
	}
	time.Sleep(5 * time.Millisecond)
	e.evaluate(context.Background())
	for _, a := range e.Current().Alerts {
		if want, ok := first[a.Fingerprint()]; !ok || !a.StartsAt.Equal(want) {
			t.Errorf("%s: startsAt %v after the second run, want %v", a.Labels["alertname"], a.StartsAt, want)
		}
	}
}

func TestResolvedAlertsArePushedWithEndsAt(t *testing.T) {
	var mu sync.Mutex
	var pushes [][]domain.Alert
	am := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got []domain.Alert
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode push: %v", err)
		}
		mu.Lock()
		pushes = append(pushes, got)
		mu.Unlock()
	}))
	defer am.Close()

	src := newSource()
	src.settings.AlertmanagerURL = &am.URL
	e := newEvaluator(src)
	e.evaluate(context.Background())
	src.in.CrossOrg = nil // the overlap goes away
	e.evaluate(context.Background())

	if len(pushes) != 2 {
		t.Fatalf("got %d pushes, want 2", len(pushes))
	}
	var resolved *domain.Alert
	for i, a := range pushes[1] {
		if a.Labels["alertname"] == "IpamCrossOrgOverlap" {
			resolved = &pushes[1][i]
		}
	}
	if resolved == nil {
		t.Fatalf("second push does not resolve the overlap: %v", pushes[1])
	}
	if ev := e.Current().EvaluatedAt; !resolved.EndsAt.Equal(ev) {
		t.Errorf("resolved overlap endsAt %v, want the evaluation time %v", resolved.EndsAt, ev)
	}
	for _, a := range e.Current().Alerts {
		if a.Labels["alertname"] == "IpamCrossOrgOverlap" {
			t.Error("the resolved overlap is still in the current result")
		}
	}
}

func TestUntilNextAlignsToTheClock(t *testing.T) {
	base := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		now  time.Time
		want time.Duration
	}{
		{base.Add(15 * time.Second), 45 * time.Second},
		{base.Add(59*time.Second + 500*time.Millisecond), 500 * time.Millisecond},
		{base, time.Minute}, // exactly on a multiple: wait a full interval, not zero
	} {
		if got := untilNext(c.now, time.Minute); got != c.want {
			t.Errorf("untilNext(%v) = %v, want %v", c.now.Format(time.TimeOnly), got, c.want)
		}
	}
}

func TestLargeIPv6CountsStayExact(t *testing.T) {
	src := newSource()
	total := new(big.Int).Lsh(big.NewInt(1), 120) // a /8
	alloc := new(big.Int).Lsh(big.NewInt(1), 119) // half of it
	src.in = &domain.EvaluationInput{Rows: []domain.CapacityRow{{Level: domain.LevelBlock, Path: pB, Org: "acme", Block: "v6",
		CIDR: "2000::/8", Family: "ipv6", Total: total, Allocated: alloc}}}
	src.settings.UtilizationWarningThreshold = 0.4
	e := newEvaluator(src)
	e.evaluate(context.Background())
	alerts := e.Current().Alerts
	if len(alerts) != 1 {
		t.Fatalf("got %d alerts, want 1", len(alerts))
	}
	if d := alerts[0].Annotations["description"]; !strings.Contains(d, total.String()) || !strings.Contains(d, alloc.String()) {
		t.Errorf("description does not carry the exact counts %s / %s: %q", alloc, total, d)
	}
}

func TestFullyCarvedBlockIsOnlyAWarning(t *testing.T) {
	src := newSource()
	src.in.Rows[0].Allocated = big.NewInt(100) // block fully carved
	src.in.Rows[1].Allocated = big.NewInt(97)  // stage nearly full
	e := newEvaluator(src)
	e.evaluate(context.Background())
	got := map[string]string{}
	for _, a := range e.Current().Alerts {
		if a.Labels["alertname"] != "IpamCrossOrgOverlap" {
			got[a.Labels["level"]] = a.Labels["severity"] + " " + a.Annotations["summary"]
		}
	}
	if got["block"] != "warning block core (10.0.0.0/16) is 100.0% carved into stages" {
		t.Errorf("block alert = %q, want a carved warning", got["block"])
	}
	if !strings.HasPrefix(got["stage"], "critical ") {
		t.Errorf("stage alert = %q, want critical", got["stage"])
	}
}

func TestExhaustionAlert(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	date := func(s string) *string { return &s }
	row := input().Rows[1]
	row.Forecast = &domain.Forecast{ExhaustsAt: date("2027-01-21"), PerDay: 4, BasedOnDays: 60}

	a, ok := exhaustionAlert(row, 30, now)
	if !ok || a.Labels["alertname"] != "IpamCapacityExhaustionSoon" || a.Labels["severity"] != "warning" ||
		a.Labels["node"] != "core/prod" || a.Scope.Path != pS1 {
		t.Fatalf("20 days out with a 30 day window: got %v (%v), want a warning on core/prod", a.Labels, ok)
	}
	for name, tc := range map[string]struct {
		days int
		due  *string
	}{
		"off at 0":        {0, date("2027-01-21")},
		"beyond window":   {10, date("2027-01-21")},
		"flat trend":      {30, nil},
		"already full":    {30, date("2027-01-01")}, // inside the window: fires
		"edge of window":  {20, date("2027-01-21")}, // exactly N days: fires
		"one day outside": {19, date("2027-01-21")},
	} {
		row.Forecast = &domain.Forecast{ExhaustsAt: tc.due}
		_, got := exhaustionAlert(row, tc.days, now)
		want := name == "already full" || name == "edge of window"
		if got != want {
			t.Errorf("%s: fires = %v, want %v", name, got, want)
		}
	}
	row.Forecast = nil
	if _, ok := exhaustionAlert(row, 30, now); ok {
		t.Error("no forecast must not alert")
	}
}

type fakeEvents struct{ ops []string }

func (f *fakeEvents) RecordAlertEvent(_ context.Context, op string, a domain.Alert) error {
	f.ops = append(f.ops, op+" "+a.Labels["alertname"])
	return nil
}

// A silence hides the alert from Alertmanager (resolved once), keeps it in
// the result with silencedBy, and brings it back with its startsAt when it ends.
func TestSilenceLifecycle(t *testing.T) {
	var pushes [][]domain.Alert
	am := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got []domain.Alert
		_ = json.NewDecoder(r.Body).Decode(&got)
		pushes = append(pushes, got)
	}))
	defer am.Close()
	src := newSource()
	src.settings.AlertmanagerURL = &am.URL
	ev := &fakeEvents{}
	e := newEvaluator(src)
	e.SetEvents(ev)
	pushed := func(name string) *domain.Alert {
		if len(pushes) == 0 {
			return nil
		}
		last := pushes[len(pushes)-1]
		for i, a := range last {
			if a.Labels["alertname"] == name {
				return &last[i]
			}
		}
		return nil
	}
	overlap := func() domain.Alert {
		for _, a := range e.Current().Alerts {
			if a.Labels["alertname"] == "IpamCrossOrgOverlap" {
				return a
			}
		}
		return domain.Alert{}
	}

	e.evaluate(context.Background())
	firstStart := overlap().StartsAt
	ev.ops = nil
	// The overlap is silenced from side B, which names no other block.
	src.in.Silences = []domain.SilenceRule{{ID: "s1", Alertname: "IpamCrossOrgOverlap", Node: "Y"}}
	e.evaluate(context.Background())
	if st := overlap().Status; st == nil || len(st.SilencedBy) != 1 || st.SilencedBy[0] != "s1" {
		t.Fatalf("silenced overlap status = %+v, want silencedBy [s1]", st)
	}
	if p := pushed("IpamCrossOrgOverlap"); p == nil || p.EndsAt.IsZero() || p.Status != nil || p.EndsAt.After(e.Current().EvaluatedAt) || !p.StartsAt.Equal(firstStart) {
		t.Errorf("silencing must push the overlap once as resolved, without status: %+v", p)
	}
	if strings.Join(ev.ops, ",") != "ALERT_SILENCED IpamCrossOrgOverlap" {
		t.Errorf("events = %v, want one ALERT_SILENCED", ev.ops)
	}

	ev.ops = nil
	e.evaluate(context.Background())
	if pushed("IpamCrossOrgOverlap") != nil || len(ev.ops) != 0 {
		t.Errorf("a silenced alert is pushed again or records events: %v", ev.ops)
	}

	src.in.Silences = nil // expired, turned off or deleted
	e.evaluate(context.Background())
	p := pushed("IpamCrossOrgOverlap")
	if p == nil || !p.EndsAt.After(e.Current().EvaluatedAt) || !p.StartsAt.Equal(firstStart) {
		t.Errorf("unsilenced overlap must be pushed as firing with its first startsAt %v: %+v", firstStart, p)
	}
	if strings.Join(ev.ops, ",") != "ALERT_UNSILENCED IpamCrossOrgOverlap" {
		t.Errorf("events = %v, want one ALERT_UNSILENCED", ev.ops)
	}

	// A silenced alert that goes away sends no alert.resolved.
	src.in.Silences = []domain.SilenceRule{{ID: "s2", Alertname: "IpamCapacityWarning", Node: "B"}}
	e.evaluate(context.Background())
	ev.ops = nil
	src.in.Rows[0].Allocated = big.NewInt(10)
	e.evaluate(context.Background())
	if len(ev.ops) != 0 || pushed("IpamCapacityWarning") != nil {
		t.Errorf("a silenced alert that ends is reported: %v", ev.ops)
	}
}

func TestSilenceRuleMatches(t *testing.T) {
	stage := domain.Alert{Labels: map[string]string{"alertname": "IpamCapacityWarning"}, Scope: domain.AlertScope{Level: domain.LevelStage, Path: pS1}}
	overlap := domain.Alert{Labels: map[string]string{"alertname": "IpamCrossOrgOverlap"}, Scope: domain.AlertScope{Level: domain.LevelBlock, Path: pB, Other: &pY}}
	for _, c := range []struct {
		r    domain.SilenceRule
		a    domain.Alert
		want bool
	}{
		{domain.SilenceRule{Alertname: "IpamCapacityWarning", Node: "S1"}, stage, true},
		{domain.SilenceRule{Alertname: "IpamCapacityWarning", Node: "B"}, stage, false}, // the block, not its stage
		{domain.SilenceRule{Alertname: "IpamCapacityCritical", Node: "S1"}, stage, false},
		{domain.SilenceRule{Alertname: "IpamCrossOrgOverlap", Node: "B", OtherNode: "Y"}, overlap, true},
		{domain.SilenceRule{Alertname: "IpamCrossOrgOverlap", Node: "Y", OtherNode: "B"}, overlap, true},
		{domain.SilenceRule{Alertname: "IpamCrossOrgOverlap", Node: "B", OtherNode: "Q"}, overlap, false},
		{domain.SilenceRule{Alertname: "IpamCrossOrgOverlap", Node: "Y"}, overlap, true},
		{domain.SilenceRule{Alertname: "IpamCrossOrgOverlap", Node: "Q"}, overlap, false},
	} {
		if got := c.r.Matches(c.a); got != c.want {
			t.Errorf("%+v matches %v = %v, want %v", c.r, c.a.Labels, got, c.want)
		}
	}
}
