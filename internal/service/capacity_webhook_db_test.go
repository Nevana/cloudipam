package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
	"github.com/Nevana/cloudipam/internal/testdb"
)

func TestCapacityHistoryAndForecast(t *testing.T) {
	pool := testdb.New(t)
	s := New(postgres.New(pool), nil, nil, nil)
	ctx := context.Background()
	_, blk, stg := tree(t, s)

	if err := s.RecordCapacityHistory(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordCapacityHistory(ctx); err != nil {
		t.Fatal(err)
	}
	h, err := s.CapacityHistory(ctx, domain.LevelStage, stg.ID, nil, nil)
	if err != nil || len(h.Points) != 1 || h.Family != "ipv4" || h.Points[0].Total != "4096" || h.Forecast != nil {
		t.Fatalf("one day twice: %+v, %v; want a single point and no forecast", h, err)
	}

	// 20 days rising 100 a day toward the stage's 4096 addresses.
	if _, err := pool.Exec(ctx, `DELETE FROM ipam.capacity_history WHERE node_id = $1`, stg.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO ipam.capacity_history (node_kind, node_id, family, day, allocated, total)
		SELECT 'stage', $1, 'ipv4', (now() AT TIME ZONE 'UTC')::date - i, 2096 - 100 * i, 4096 FROM generate_series(0, 19) i`, stg.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetStage(ctx, stg.ID)
	if err != nil || got.Capacity.Forecast == nil || got.Capacity.Forecast.ExhaustsAt == nil || got.Capacity.Forecast.BasedOnDays != 20 {
		t.Fatalf("stage forecast = %+v, %v", got.Capacity, err)
	}
	want := time.Now().UTC().AddDate(0, 0, 20).Format(time.DateOnly)
	if *got.Capacity.Forecast.ExhaustsAt != want {
		t.Errorf("exhausts_at = %s, want %s", *got.Capacity.Forecast.ExhaustsAt, want)
	}
	if b, err := s.GetBlock(ctx, blk.ID); err != nil || b.Capacity.Forecast != nil {
		t.Errorf("a block without history has no forecast: %+v, %v", b.Capacity, err)
	}
	from := time.Now().UTC().AddDate(0, 0, -4)
	if h, err := s.CapacityHistory(ctx, domain.LevelStage, stg.ID, &from, nil); err != nil || len(h.Points) != 5 {
		t.Errorf("from filter: %d points, %v; want 5", len(h.Points), err)
	}
}

func TestWebhookTargetsRoundTrip(t *testing.T) {
	pool := testdb.New(t)
	s := New(postgres.New(pool), nil, nil, nil)
	ctx := context.Background()
	set := func(w ...domain.Webhook) (*domain.Settings, error) {
		return s.UpdateSettings(ctx, 0, domain.SettingsUpdate{Webhooks: domain.Optional[[]domain.Webhook]{Set: true, Value: w}})
	}
	signEnv := "IPAM_WEBHOOK_SIGN"
	slack := domain.Webhook{Name: "ops", Kind: "slack", URLEnv: "IPAM_WEBHOOK_OPS", Events: []string{"node.deleted"}, Enabled: true}
	json := domain.Webhook{Name: "siem", Kind: "json", URLEnv: "IPAM_WEBHOOK_SIEM", SecretEnv: &signEnv, Enabled: true}

	for name, bad := range map[string][]domain.Webhook{
		"variable outside the prefix": {{Name: "x", Kind: "slack", URLEnv: "IPAM_DATABASE_URL"}},
		"json needs a secret":         {{Name: "x", Kind: "json", URLEnv: "IPAM_WEBHOOK_X"}},
		"unknown event":               {{Name: "x", Kind: "slack", URLEnv: "IPAM_WEBHOOK_X", Events: []string{"node.moved"}}},
		"unknown kind":                {{Name: "x", Kind: "sms", URLEnv: "IPAM_WEBHOOK_X"}},
		"email without recipients":    {{Name: "x", Kind: "email"}},
		"email with a URL":            {{Name: "x", Kind: "email", URLEnv: "IPAM_WEBHOOK_X", Recipients: []string{"ops@example.com"}}},
		"not an address":              {{Name: "x", Kind: "email", Recipients: []string{"ops@example.com\r\nBcc: evil@example.com"}}},
		"slack with recipients":       {{Name: "x", Kind: "slack", URLEnv: "IPAM_WEBHOOK_X", Recipients: []string{"ops@example.com"}}},
		"duplicate name":              {slack, slack},
		"bad name":                    {{Name: "Not OK", Kind: "slack", URLEnv: "IPAM_WEBHOOK_X"}},
	} {
		if _, err := set(bad...); !domain.IsCode(err, domain.CodeValidation) {
			t.Errorf("%s: %v, want a validation error", name, err)
		}
	}

	team := domain.Webhook{Name: "team", Kind: "email", Recipients: []string{"ops@example.com", "net@example.com"}, Enabled: true}
	st, err := set(team)
	if err != nil || len(st.Webhooks) != 1 || len(st.Webhooks[0].Recipients) != 2 || st.Webhooks[0].Status.URLConfigured {
		t.Fatalf("email target without a mail server: %+v, %v", st.Webhooks, err)
	}
	if res, err := s.TestIntegration(ctx, "webhook:team"); err != nil || res.OK || !strings.Contains(res.Message, "IPAM_SMTP_HOST") {
		t.Errorf("testing it names the missing variable: %+v, %v", res, err)
	}
	st, err = set(slack, json)
	if err != nil || len(st.Webhooks) != 2 || st.Webhooks[0].Name != "ops" || st.Webhooks[1].Name != "siem" {
		t.Fatalf("set two: %+v, %v", st.Webhooks, err)
	}
	var cursors int
	count := `SELECT count(*) FROM ipam.log_export_cursors WHERE sink LIKE 'webhook:%'`
	if err := pool.QueryRow(ctx, count).Scan(&cursors); err != nil || cursors != 2 {
		t.Fatalf("cursors = %d, %v; want one per target", cursors, err)
	}
	t.Setenv("IPAM_WEBHOOK_OPS", "https://hooks.example/secret")
	if got, _ := s.GetSettings(ctx); !got.Webhooks[0].Status.URLConfigured || got.Webhooks[1].Status.URLConfigured {
		t.Errorf("url_configured must follow the server variable: %+v %+v", got.Webhooks[0].Status, got.Webhooks[1].Status)
	}

	// Changing a target keeps its cursor; removing one drops it.
	if _, err := pool.Exec(ctx, `UPDATE ipam.log_export_cursors SET last_id = 77 WHERE sink = 'webhook:ops'`); err != nil {
		t.Fatal(err)
	}
	slack.Enabled = false
	if st, err = set(slack); err != nil || len(st.Webhooks) != 1 || st.Webhooks[0].Enabled {
		t.Fatalf("replace: %+v, %v", st.Webhooks, err)
	}
	var last int64
	if err := pool.QueryRow(ctx, `SELECT last_id FROM ipam.log_export_cursors WHERE sink = 'webhook:ops'`).Scan(&last); err != nil || last != 77 {
		t.Errorf("cursor after update = %d, %v; want it kept", last, err)
	}
	if err := pool.QueryRow(ctx, count).Scan(&cursors); err != nil || cursors != 1 {
		t.Errorf("cursors after delete = %d, %v; want 1", cursors, err)
	}
	if got, err := s.GetSettings(ctx); err != nil || len(got.Webhooks) != 1 {
		t.Errorf("a settings update without webhooks keeps them: %+v %v", got.Webhooks, err)
	}
	if _, err := s.UpdateSettings(ctx, 0, domain.SettingsUpdate{AuditRetentionDays: domain.Optional[int]{Set: true, Value: 30}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetSettings(ctx); len(got.Webhooks) != 1 {
		t.Errorf("targets after an unrelated settings update: %d, want 1", len(got.Webhooks))
	}

	// Alert transitions land in the audit log, super-admin only.
	store := postgres.New(pool)
	err = store.RecordAlertEvents(ctx, []domain.AlertEvent{{Op: "ALERT_FIRING", Alert: domain.Alert{
		Labels: map[string]string{"alertname": "IpamCapacityWarning"}, Annotations: map[string]string{"summary": "block full"}}}})
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.ListAudit(ctx, domain.AuditQuery{Actions: []string{"alert_firing"}, Limit: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].Resource.Kind != "alert" {
		t.Errorf("alert event in the audit log: %+v, %v", page, err)
	}
}

func TestManagedWebhooksAreAppliedAndReadOnly(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	raw := `{"webhooks": [{"name": "ops", "kind": "slack", "url_env": "IPAM_WEBHOOK_OPS", "enabled": true}]}`
	if err := s.ManageSettings(ctx, raw); err != nil {
		t.Fatal(err)
	}
	st, err := s.GetSettings(ctx)
	if err != nil || len(st.Webhooks) != 1 || st.Webhooks[0].Name != "ops" {
		t.Fatalf("managed webhooks not stored: %+v, %v", st.Webhooks, err)
	}
	rev := st.Revision
	if err := s.ManageSettings(ctx, raw); err != nil { // a second replica, or a restart
		t.Fatal(err)
	}
	if again, _ := s.GetSettings(ctx); again.Revision != rev {
		t.Errorf("unchanged managed webhooks rewrote the settings: revision %d -> %d", rev, again.Revision)
	}
	same := st.Webhooks // with status, as the UI has them
	if _, err := s.UpdateSettings(ctx, 0, domain.SettingsUpdate{Webhooks: domain.Optional[[]domain.Webhook]{Set: true, Value: same}}); err != nil {
		t.Errorf("sending the managed webhooks unchanged: %v", err)
	}
	_, err = s.UpdateSettings(ctx, 0, domain.SettingsUpdate{Webhooks: domain.Optional[[]domain.Webhook]{Set: true, Value: []domain.Webhook{}}})
	if !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("deleting managed webhooks: %v, want a validation error", err)
	}
}
