package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

func ptr(s string) *string { return &s }

func auditEvent(action, kind string) *domain.AuditEvent {
	return &domain.AuditEvent{
		ID: 42, OccurredAt: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC), Actor: "alice@example.com", Action: action,
		Resource: domain.AuditResource{Kind: kind, ID: "n1", Name: "web"},
		Path:     domain.AuditPath{OrgID: ptr("o1"), BlockID: ptr("b1")},
		After:    json.RawMessage(`{"cidr":"10.0.4.0/24"}`),
	}
}

func TestEventOf(t *testing.T) {
	ev, ok := EventOf(auditEvent("delete", "subnetwork"))
	if !ok || ev.Type != domain.EventNodeDeleted || ev.ID != "evt_42" || ev.Resource.CIDR != "10.0.4.0/24" ||
		len(ev.Resource.Path) != 2 || ev.Resource.Path[1] != (PathRef{"block", "b1"}) {
		t.Fatalf("delete: %+v %v", ev, ok)
	}
	if ev, ok := EventOf(auditEvent("create", "stage")); !ok || ev.Type != domain.EventNodeCreated {
		t.Errorf("create: %+v %v", ev, ok)
	}
	for _, e := range []*domain.AuditEvent{auditEvent("update", "stage"), auditEvent("create", "user"), auditEvent("sign_in", "user")} {
		if _, ok := EventOf(e); ok {
			t.Errorf("%s %s must not be an event", e.Action, e.Resource.Kind)
		}
	}

	alert := auditEvent("alert_firing", "alert")
	alert.After = json.RawMessage(`{"labels":{"alertname":"IpamCrossOrgOverlap"},"annotations":{"summary":"a overlaps b"}}`)
	if ev, ok := EventOf(alert); !ok || ev.Type != domain.EventOverlapDetected || ev.Text() != "a overlaps b" {
		t.Errorf("overlap: %+v %v", ev, ok)
	}
	alert.After = json.RawMessage(`{"labels":{"alertname":"IpamCapacityWarning"},"annotations":{"summary":"block is 90% full"}}`)
	if ev, _ := EventOf(alert); ev.Type != domain.EventAlertFiring {
		t.Errorf("capacity alert type = %s", ev.Type)
	}
	alert.Action = "alert_resolved"
	if ev, _ := EventOf(alert); ev.Type != domain.EventAlertResolved || ev.Text() != "Resolved: block is 90% full" {
		t.Errorf("resolved: %s %q", ev.Type, ev.Text())
	}
	alert.Action = "alert_silenced"
	if ev, _ := EventOf(alert); ev.Type != domain.EventAlertSilenced || ev.Text() != "Silenced: block is 90% full" {
		t.Errorf("silenced: %s %q", ev.Type, ev.Text())
	}
	alert.Action = "alert_unsilenced"
	if ev, _ := EventOf(alert); ev.Type != domain.EventAlertUnsilenced {
		t.Errorf("unsilenced: %s", ev.Type)
	}
}

func TestBodyPerKind(t *testing.T) {
	ev, _ := EventOf(auditEvent("delete", "subnetwork"))
	for kind, want := range map[string]string{
		domain.WebhookSlack: `"blocks"`,
		domain.WebhookTeams: `"AdaptiveCard"`,
		domain.WebhookJSON:  `"type":"node.deleted"`,
	} {
		b, err := Body(kind, ev)
		if err != nil || !strings.Contains(string(b), want) || !strings.Contains(string(b), "10.0.4.0/24") && kind != domain.WebhookJSON {
			t.Errorf("%s body = %s (%v), want it to contain %s", kind, b, err, want)
		}
	}
}

func TestSignMatchesDocumentedAlgorithm(t *testing.T) {
	body := []byte(`{"id":"evt_1"}`)
	m := hmac.New(sha256.New, []byte("s3cret"))
	m.Write([]byte("1700000000." + string(body)))
	if got, want := Sign("s3cret", "1700000000", body), "sha256="+hex.EncodeToString(m.Sum(nil)); got != want {
		t.Errorf("Sign = %s, want %s", got, want)
	}
}

func TestDeliverSignsJSONAndHidesURL(t *testing.T) {
	var gotSig, gotTS, gotType string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSig, gotTS, gotType = r.Header.Get("X-IPAM-Signature"), r.Header.Get("X-IPAM-Timestamp"), r.Header.Get("X-IPAM-Event")
		gotBody, _ = io.ReadAll(r.Body)
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	t.Setenv("IPAM_WEBHOOK_T_URL", srv.URL+"/hook")
	t.Setenv("IPAM_WEBHOOK_T_SECRET", "s3cret")
	w := domain.Webhook{Name: "t", Kind: domain.WebhookJSON, URLEnv: "IPAM_WEBHOOK_T_URL", SecretEnv: ptr("IPAM_WEBHOOK_T_SECRET"), Enabled: true}
	ev, _ := EventOf(auditEvent("delete", "subnetwork"))
	now := time.Unix(1700000000, 0)

	if status, err := Deliver(context.Background(), NewClient(true), w, ev, now); err != nil || status != 200 {
		t.Fatalf("Deliver = %d, %v", status, err)
	}
	if gotTS != "1700000000" || gotType != "node.deleted" || gotSig != Sign("s3cret", gotTS, gotBody) {
		t.Errorf("headers ts=%s type=%s sig=%s", gotTS, gotType, gotSig)
	}

	t.Setenv("IPAM_WEBHOOK_T_URL", srv.URL+"/fail")
	if status, err := Deliver(context.Background(), NewClient(true), w, ev, now); err == nil || status != 502 || strings.Contains(err.Error(), srv.URL) {
		t.Errorf("a rejected delivery = %d, %v; want HTTP 502 without the URL", status, err)
	}
	// An unreachable target must not leak its URL either.
	t.Setenv("IPAM_WEBHOOK_T_URL", "http://127.0.0.1:1/secret-token")
	if _, err := Deliver(context.Background(), NewClient(true), w, ev, now); err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Errorf("connect error = %v, must not contain the URL", err)
	}
	t.Setenv("IPAM_WEBHOOK_T_SECRET", "")
	if _, err := Deliver(context.Background(), NewClient(true), w, ev, now); err == nil || !strings.Contains(err.Error(), "IPAM_WEBHOOK_T_SECRET") {
		t.Errorf("missing secret = %v", err)
	}
}

func TestPrivateTargetsAreBlockedUnlessAllowed(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "::1", "fe80::1", "0.0.0.0", "fd00::1"} {
		if !blocked(net.ParseIP(s)) {
			t.Errorf("%s must be blocked", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "2606:4700::1111", "100.128.0.1"} {
		if blocked(net.ParseIP(s)) {
			t.Errorf("%s must be allowed", s)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	t.Setenv("IPAM_WEBHOOK_T_URL", srv.URL)
	w := domain.Webhook{Name: "t", Kind: domain.WebhookSlack, URLEnv: "IPAM_WEBHOOK_T_URL"}
	ev := Event{ID: "evt_1", Type: "test"}
	if _, err := Deliver(context.Background(), NewClient(false), w, ev, time.Now()); err == nil || !strings.Contains(err.Error(), "webhook_allow_private_targets") {
		t.Errorf("loopback target = %v, want it refused", err)
	}
	if _, err := Deliver(context.Background(), NewClient(true), w, ev, time.Now()); err != nil {
		t.Errorf("allowed loopback target: %v", err)
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/", http.StatusFound)
	}))
	defer srv.Close()
	t.Setenv("IPAM_WEBHOOK_T_URL", srv.URL)
	w := domain.Webhook{Name: "t", Kind: domain.WebhookSlack, URLEnv: "IPAM_WEBHOOK_T_URL"}
	if status, err := Deliver(context.Background(), NewClient(true), w, Event{}, time.Now()); err == nil || status != 302 {
		t.Errorf("redirect = %d, %v; want a failure with HTTP 302", status, err)
	}
}

// fakeSource serves one audit event per round and records what happened.
type fakeSource struct {
	settings domain.Settings
	hooks    []domain.Webhook
	events   []*domain.AuditEvent
	pos      int
	errs     []string
	skipped  int
}

func (f *fakeSource) Settings(context.Context) (*domain.Settings, error) {
	s := f.settings
	return &s, nil
}
func (f *fakeSource) Webhooks(context.Context) ([]domain.Webhook, error)      { return f.hooks, nil }
func (f *fakeSource) RecordExportError(context.Context, string, string) error { return nil }
func (f *fakeSource) ExportRound(_ context.Context, _ string, _ int, send func([]*domain.AuditEvent) error) (int, error) {
	if f.pos >= len(f.events) {
		return 0, nil
	}
	err := send(f.events[f.pos : f.pos+1])
	var sk *postgres.SkippedError
	switch {
	case errors.As(err, &sk):
		f.skipped += sk.Count
	case err != nil:
		f.errs = append(f.errs, err.Error())
		return 0, err
	}
	f.pos++
	return 1, nil
}

func newDeliverer(src *fakeSource) (*Deliverer, *time.Time) {
	d := New(src, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return now }
	return d, &now
}

func TestDelivererFiltersRetriesAndGivesUp(t *testing.T) {
	ok := true
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, string(b))
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	t.Setenv("IPAM_WEBHOOK_T_URL", srv.URL)
	src := &fakeSource{
		settings: domain.Settings{LogExportIntervalSeconds: 10, WebhookAllowPrivateTargets: true},
		hooks:    []domain.Webhook{{Name: "t", Kind: domain.WebhookSlack, URLEnv: "IPAM_WEBHOOK_T_URL", Events: []string{domain.EventNodeDeleted}, Enabled: true}},
		events:   []*domain.AuditEvent{auditEvent("create", "stage"), auditEvent("delete", "stage"), auditEvent("update", "stage"), auditEvent("delete", "subnetwork")},
	}
	d, now := newDeliverer(src)

	d.tick(context.Background())
	if len(got) != 2 || src.pos != 4 {
		t.Fatalf("delivered %d, cursor at %d; want only the two deletes sent and the cursor at the end", len(got), src.pos)
	}

	// A failing target keeps the event and backs off.
	ok = false
	src.events = append(src.events, auditEvent("delete", "org"))
	d.tick(context.Background())
	if src.pos != 4 || d.state["t"].failures != 1 {
		t.Fatalf("after a failure: cursor %d, failures %d; want 4, 1", src.pos, d.state["t"].failures)
	}
	calls := len(got)
	d.tick(context.Background())
	if len(got) != calls {
		t.Error("a target in backoff must not be called again")
	}

	// Still failing 24 hours after the first failure: the event is given up.
	*now = now.Add(24*time.Hour + time.Minute)
	d.tick(context.Background())
	if src.pos != 5 || src.skipped != 1 {
		t.Errorf("after 24 hours: cursor %d, skipped %d; want 5, 1", src.pos, src.skipped)
	}
}

func TestDelivererLeavesDisabledAndMissingURLAlone(t *testing.T) {
	src := &fakeSource{
		settings: domain.Settings{LogExportIntervalSeconds: 10},
		hooks: []domain.Webhook{
			{Name: "off", Kind: domain.WebhookSlack, URLEnv: "IPAM_WEBHOOK_OFF", Enabled: false},
			{Name: "unset", Kind: domain.WebhookSlack, URLEnv: "IPAM_WEBHOOK_UNSET", Enabled: true},
		},
		events: []*domain.AuditEvent{auditEvent("delete", "stage")},
	}
	d, _ := newDeliverer(src)
	d.tick(context.Background())
	if src.pos != 0 || len(src.errs) != 1 || !strings.Contains(src.errs[0], "IPAM_WEBHOOK_UNSET is not set") {
		t.Errorf("cursor %d, errors %v; want the disabled target skipped and the unset one reporting its variable", src.pos, src.errs)
	}
}

func TestMailOfAnAlert(t *testing.T) {
	e := auditEvent("alert_resolved", "alert")
	e.After = json.RawMessage(`{"labels":{"alertname":"IpamCapacityWarning"},"annotations":{"summary":"block is 90% full","description":"230 of 256"}}`)
	ev, _ := EventOf(e)
	m := Mail(ev, []string{"ops@example.com"})
	if m.Subject != "[cloudipam] Resolved: block is 90% full" || !strings.Contains(m.Text, "230 of 256\n") ||
		!strings.Contains(m.Text, "Event: alert.resolved\nTime: 2027-01-02 03:04 UTC") || m.To[0] != "ops@example.com" {
		t.Errorf("mail = %+v", m)
	}
	w := domain.Webhook{Name: "team", Kind: domain.WebhookEmail, Recipients: m.To}
	if _, _, err := Send(context.Background(), nil, nil, w, ev, time.Now()); err == nil || !strings.Contains(err.Error(), "IPAM_SMTP_HOST") {
		t.Errorf("mail off = %v", err)
	}
}

func TestDigestMail(t *testing.T) {
	alert := func(action, summary string) Event {
		e := auditEvent(action, "alert")
		e.After = json.RawMessage(`{"labels":{"alertname":"IpamCapacityWarning"},"annotations":{"summary":"` + summary + `"}}`)
		ev, _ := EventOf(e)
		return ev
	}
	events := []Event{alert("alert_firing", "core is 90% full"), alert("alert_resolved", "edge is 85% full"), alert("alert_firing", "dmz is 81% full")}
	m := DigestMail(events, []string{"ops@example.com"})
	if m.Subject != "[cloudipam] 3 events: 2 alert.firing, 1 alert.resolved" ||
		!strings.Contains(m.Text, "core is 90% full\n") || !strings.Contains(m.Text, "Resolved: edge is 85% full\n") {
		t.Errorf("digest = %+v", m)
	}
	if one := DigestMail(events[:1], m.To); one.Subject != "[cloudipam] core is 90% full" {
		t.Errorf("a digest of one event = %q, want the plain mail", one.Subject)
	}
	var many []Event
	for range 130 {
		many = append(many, events[0])
	}
	if m := DigestMail(many, m.To); !strings.Contains(m.Text, "and 30 more.") || strings.Count(m.Text, "core is") != 100 {
		t.Errorf("long digest: %q", m.Text)
	}
}
