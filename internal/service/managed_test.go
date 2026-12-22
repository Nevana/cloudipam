package service

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/Nevana/cloudipam/internal/domain"
)

func TestManagedSetIncludesIntegrations(t *testing.T) {
	got := managedSet(map[string]json.RawMessage{"alert_eval_interval_seconds": nil})
	for _, want := range []string{"alert_eval_interval_seconds", "splunk_token_env", "alertmanager_url"} {
		if !slices.Contains(got, want) {
			t.Fatalf("managed fields %v lack %s", got, want)
		}
	}
}

func TestCheckManaged(t *testing.T) {
	url := "http://am:9093"
	before := domain.Settings{AlertmanagerURL: &url, AlertEvalIntervalSeconds: 60}
	s := &Service{managed: []string{"alertmanager_url"}}

	same := before
	same.AlertEvalIntervalSeconds = 30 // not managed
	sameURL := url
	same.AlertmanagerURL = &sameURL // same value, other pointer
	if err := s.checkManaged(&before, &same); err != nil {
		t.Fatalf("unchanged managed field refused: %v", err)
	}
	changed := before
	changed.AlertmanagerURL = nil
	err := s.checkManaged(&before, &changed)
	if e, ok := domain.AsError(err); !ok || e.Code != domain.CodeValidation {
		t.Fatalf("clearing a managed field: got %v, want a validation error", err)
	}
	if err := (&Service{}).checkManaged(&before, &changed); err != nil {
		t.Fatalf("nothing managed, still refused: %v", err)
	}
}
