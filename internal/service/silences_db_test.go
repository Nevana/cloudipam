package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Nevana/cloudIPAM/internal/domain"
	"github.com/Nevana/cloudIPAM/internal/repository/postgres"
	"github.com/Nevana/cloudIPAM/internal/testdb"
)

type boxEvals struct{ alerts []domain.Alert }

func (b *boxEvals) Current() *domain.EvaluationResult {
	return &domain.EvaluationResult{Version: 1, Alerts: b.alerts}
}

func TestAlertSilenceLifecycle(t *testing.T) {
	pool := testdb.New(t)
	evals := &boxEvals{}
	s := New(postgres.New(pool), nil, nil, evals)
	ctx := context.Background()
	org, blk, stg := tree(t, s)
	past := time.Now().Add(-time.Hour)

	in := domain.AlertSilenceCreate{Alertname: "IpamCapacityWarning", Node: stg.ID, Reason: "planned"}
	if _, err := s.CreateAlertSilence(ctx, in); !domain.IsCode(err, domain.CodeValidation) {
		t.Fatalf("silence of an alert that does not fire: %v, want VALIDATION_FAILED", err)
	}
	evals.alerts = []domain.Alert{capacityAlert(domain.LevelStage, domain.NodePath{Org: org.ID, Block: blk.ID, Stage: stg.ID}, "main/prod")}
	for name, bad := range map[string]domain.AlertSilenceCreate{
		"empty reason":         {Alertname: in.Alertname, Node: stg.ID, Reason: " "},
		"unknown alertname":    {Alertname: "Nope", Node: stg.ID, Reason: "x"},
		"end in the past":      {Alertname: in.Alertname, Node: stg.ID, Reason: "x", ExpiresAt: &past},
		"other node, capacity": {Alertname: in.Alertname, Node: stg.ID, Reason: "x", OtherNode: &blk.ID},
	} {
		if _, err := s.CreateAlertSilence(ctx, bad); !domain.IsCode(err, domain.CodeValidation) {
			t.Errorf("%s: %v, want VALIDATION_FAILED", name, err)
		}
	}
	x, err := s.CreateAlertSilence(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if x.State != domain.SilenceActive || x.NodeKind != domain.LevelStage || x.NodeName != "main/prod" || x.Org != "corp" || x.ExpiresAt != nil || x.Revision != 1 {
		t.Errorf("created silence = %+v", x)
	}
	if _, err := s.CreateAlertSilence(ctx, in); !domain.IsCode(err, domain.CodeDuplicate) {
		t.Errorf("second silence for the same alert: %v, want DUPLICATE", err)
	}

	var off domain.AlertSilenceUpdate
	if err := json.Unmarshal([]byte(`{"enabled": false, "expires_at": "2099-01-01T00:00:00Z"}`), &off); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateAlertSilence(ctx, x.ID, 7, off); !domain.IsCode(err, domain.CodeRevisionMismatch) {
		t.Errorf("stale revision: %v, want REVISION_MISMATCH", err)
	}
	y, err := s.UpdateAlertSilence(ctx, x.ID, 1, off)
	if err != nil || y.State != domain.SilenceDisabled || y.ExpiresAt == nil || y.Revision != 2 {
		t.Fatalf("turned off: %+v, %v", y, err)
	}
	if got, _ := s.ListAlertSilences(ctx, domain.SilenceActive); len(got) != 0 {
		t.Errorf("state=active lists a silence that is off: %v", got)
	}
	var noEnd domain.AlertSilenceUpdate
	_ = json.Unmarshal([]byte(`{"enabled": true, "expires_at": null}`), &noEnd)
	if y, err = s.UpdateAlertSilence(ctx, x.ID, 0, noEnd); err != nil || y.ExpiresAt != nil || y.State != domain.SilenceActive {
		t.Fatalf("on again with no end date: %+v, %v", y, err)
	}
	// An end date reached since: expired, still listed.
	if _, err := pool.Exec(ctx, `UPDATE ipam.alert_silences SET created_at = now() - interval '2 days', expires_at = now() - interval '1 day'`); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ListAlertSilences(ctx, domain.SilenceExpired); err != nil || len(got) != 1 {
		t.Errorf("state=expired: %v, %v", got, err)
	}
	if err := s.DeleteAlertSilence(ctx, x.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AlertSilence(ctx, x.ID); !domain.IsCode(err, domain.CodeNotFound) {
		t.Errorf("deleted silence: %v, want NOT_FOUND", err)
	}
}
