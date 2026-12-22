package metrics

import (
	"testing"
	"time"
)

func TestEvalMethodsAreNilSafe(t *testing.T) {
	var m *Metrics
	m.EvalSuccess(time.Now(), time.Second, time.Minute)
	m.EvalFailure("read", time.Second)
	m.AlertmanagerPush("ok")
}

// gauge returns the single value of an unlabelled gauge family.
func gauge(t *testing.T, m *Metrics, name string) float64 {
	t.Helper()
	families, err := m.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetName() == name {
			return f.GetMetric()[0].GetGauge().GetValue()
		}
	}
	t.Fatalf("metric %s not found", name)
	return 0
}

func counter(t *testing.T, m *Metrics, name, label, value string) float64 {
	t.Helper()
	families, err := m.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, mt := range f.GetMetric() {
			for _, l := range mt.GetLabel() {
				if l.GetName() == label && l.GetValue() == value {
					return mt.GetCounter().GetValue()
				}
			}
		}
	}
	return 0
}

func TestEvalSuccessRecordsTimeAndInterval(t *testing.T) {
	m := New(nil)
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	m.EvalSuccess(at, 250*time.Millisecond, 90*time.Second)
	if got := gauge(t, m, "ipam_alert_eval_last_success_timestamp_seconds"); got != float64(at.Unix()) {
		t.Errorf("last success = %v, want %v", got, at.Unix())
	}
	if got := gauge(t, m, "ipam_alert_eval_interval_seconds"); got != 90 {
		t.Errorf("interval = %v, want 90", got)
	}
}

func TestFailureAndPushCounters(t *testing.T) {
	m := New(nil)
	m.EvalFailure("read", time.Second)
	m.EvalFailure("read", time.Second)
	m.AlertmanagerPush("rejected")
	if got := counter(t, m, "ipam_alert_eval_failures_total", "step", "read"); got != 2 {
		t.Errorf("read failures = %v, want 2", got)
	}
	if got := counter(t, m, "ipam_alertmanager_push_total", "result", "rejected"); got != 1 {
		t.Errorf("rejected pushes = %v, want 1", got)
	}
}
