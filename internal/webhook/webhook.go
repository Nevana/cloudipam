// Package webhook notifies Slack, Teams, a JSON endpoint or people by mail of events. Events
// are audit events read in (txid, id) order, one cursor per target, with the
// log export's locking and backoff; an event that cannot be delivered for 24
// hours is given up and counted as failed.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/logexport"
	"github.com/Nevana/cloudipam/internal/mail"
	"github.com/Nevana/cloudipam/internal/metrics"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

// Source is the storage the delivery loop needs; *postgres.Store implements it.
type Source interface {
	Settings(ctx context.Context) (*domain.Settings, error)
	Webhooks(ctx context.Context) ([]domain.Webhook, error)
	ExportRound(ctx context.Context, sink string, limit int, send func([]*domain.AuditEvent) error) (int, error)
	RecordExportError(ctx context.Context, sink, msg string) error
}

const (
	// giveUpAfter is how long one event is retried before it is marked failed.
	giveUpAfter = 24 * time.Hour
	// maxRounds bounds the events one target handles per tick.
	maxRounds    = 200
	roundTimeout = 30 * time.Second
	maxErrorLen  = 300
)

// Event is the generic JSON payload.
type Event struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	OccurredAt time.Time `json:"occurred_at"`
	Actor      string    `json:"actor"`
	Resource   *Resource `json:"resource,omitempty"`
	Alert      *Alert    `json:"alert,omitempty"`
}

// Resource is the node an event is about. Path lists the ids from the org down.
type Resource struct {
	Kind string    `json:"kind"`
	ID   string    `json:"id"`
	Name string    `json:"name"`
	CIDR string    `json:"cidr,omitempty"`
	Path []PathRef `json:"path"`
}

type PathRef struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Alert carries the labels and annotations of an alert event.
type Alert struct {
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

var alertEvents = map[string]string{
	"alert_firing": domain.EventAlertFiring, "alert_resolved": domain.EventAlertResolved,
	"alert_silenced": domain.EventAlertSilenced, "alert_unsilenced": domain.EventAlertUnsilenced,
}

var nodeKinds = map[string]bool{"org": true, "block": true, "stage": true, "subnetwork": true, "secondary_range": true}

// EventOf turns an audit event into an event, or reports that it is not one.
func EventOf(e *domain.AuditEvent) (Event, bool) {
	ev := Event{ID: "evt_" + strconv.FormatInt(e.ID, 10), OccurredAt: e.OccurredAt, Actor: e.Actor}
	switch {
	case e.Action == "create" && nodeKinds[e.Resource.Kind]:
		ev.Type = domain.EventNodeCreated
	case e.Action == "delete" && nodeKinds[e.Resource.Kind]:
		ev.Type = domain.EventNodeDeleted
	case alertEvents[e.Action] != "":
		var d Alert
		if err := json.Unmarshal(e.After, &d); err != nil {
			return Event{}, false
		}
		ev.Alert = &d
		ev.Type = alertEvents[e.Action]
		if n := d.Labels["alertname"]; ev.Type == domain.EventAlertFiring && (n == domain.AlertCrossOrgOverlap || n == domain.AlertSecondaryOverlap) {
			ev.Type = domain.EventOverlapDetected
		}
		return ev, true
	default:
		return Event{}, false
	}
	row := e.After
	if row == nil {
		row = e.Before
	}
	var fields struct {
		CIDR string `json:"cidr"`
	}
	_ = json.Unmarshal(row, &fields)
	ev.Resource = &Resource{Kind: e.Resource.Kind, ID: e.Resource.ID, Name: e.Resource.Name, CIDR: fields.CIDR, Path: pathOf(e.Path)}
	return ev, true
}

func pathOf(p domain.AuditPath) []PathRef {
	out := []PathRef{}
	for _, x := range []struct {
		kind string
		id   *string
	}{{"org", p.OrgID}, {"block", p.BlockID}, {"stage", p.StageID}, {"subnetwork", p.SubnetworkID}} {
		if x.id != nil {
			out = append(out, PathRef{x.kind, *x.id})
		}
	}
	return out
}

// Text is the one-line description used by the Slack and Teams payloads.
func (ev Event) Text() string {
	switch {
	case ev.Type == "test":
		return "cloudipam webhook test"
	case ev.Alert != nil && ev.Type == domain.EventAlertResolved:
		return "Resolved: " + firstNonEmpty(ev.Alert.Annotations["summary"], ev.Alert.Labels["alertname"])
	case ev.Alert != nil && ev.Type == domain.EventAlertSilenced:
		return "Silenced: " + firstNonEmpty(ev.Alert.Annotations["summary"], ev.Alert.Labels["alertname"])
	case ev.Alert != nil && ev.Type == domain.EventAlertUnsilenced:
		return "Silence ended: " + firstNonEmpty(ev.Alert.Annotations["summary"], ev.Alert.Labels["alertname"])
	case ev.Alert != nil:
		return firstNonEmpty(ev.Alert.Annotations["summary"], ev.Alert.Labels["alertname"])
	case ev.Resource != nil:
		verb := strings.TrimPrefix(ev.Type, "node.")
		s := fmt.Sprintf("%s %s %s", strings.ReplaceAll(ev.Resource.Kind, "_", " "), ev.Resource.Name, verb)
		if ev.Resource.CIDR != "" {
			s += " (" + ev.Resource.CIDR + ")"
		}
		return s + " by " + ev.Actor
	}
	return ev.Type
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Body encodes the event for a target kind.
func Body(kind string, ev Event) ([]byte, error) {
	switch kind {
	case domain.WebhookSlack:
		return json.Marshal(map[string]any{"text": ev.Text(), "blocks": []any{
			map[string]any{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": "*" + ev.Type + "*\n" + ev.Text()}},
		}})
	case domain.WebhookTeams:
		return json.Marshal(map[string]any{"type": "message", "attachments": []any{map[string]any{
			"contentType": "application/vnd.microsoft.card.adaptive",
			"content": map[string]any{
				"$schema": "http://adaptivecards.io/schemas/adaptive-card.json", "type": "AdaptiveCard", "version": "1.4",
				"body": []any{
					map[string]any{"type": "TextBlock", "weight": "Bolder", "text": ev.Type},
					map[string]any{"type": "TextBlock", "wrap": true, "text": ev.Text()},
				},
			},
		}}})
	default:
		return json.Marshal(ev)
	}
}

// Sign is the value of X-IPAM-Signature: the hex HMAC-SHA256 of
// "<timestamp>.<body>" under the secret, prefixed with "sha256=".
func Sign(secret, timestamp string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(timestamp + "."))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// blocked reports addresses a webhook must not reach by default: loopback,
// private, link-local, unspecified, multicast and the carrier-grade NAT range.
func blocked(ip net.IP) bool {
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1]&0xc0 == 64 {
		return true
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast()
}

// NewClient returns the HTTP client for deliveries. The address check runs
// on the connection about to be made, so a name that resolves to a private
// address (or changes to one later) is refused too. Redirects are not followed.
func NewClient(allowPrivate bool) *http.Client {
	d := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); !allowPrivate && ip != nil && blocked(ip) {
				return errors.New("the address is private, loopback or link-local; allow it with webhook_allow_private_targets")
			}
			return nil
		},
	}
	return &http.Client{
		Timeout:       15 * time.Second,
		Transport:     &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Deliver posts one event to a target and returns the HTTP status. Errors
// never contain the URL, which usually holds a secret.
func Deliver(ctx context.Context, c *http.Client, w domain.Webhook, ev Event, now time.Time) (int, error) {
	target := w.URL()
	if target == "" {
		return 0, fmt.Errorf("environment variable %s is not set on the server", w.URLEnv)
	}
	body, err := Body(w.Kind, ev)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return 0, errors.New("the URL is not valid")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "cloudipam")
	if w.Kind == domain.WebhookJSON {
		secret := w.Secret()
		if secret == "" {
			return 0, fmt.Errorf("environment variable %s is not set on the server", *w.SecretEnv)
		}
		ts := strconv.FormatInt(now.Unix(), 10)
		req.Header.Set("X-IPAM-Timestamp", ts)
		req.Header.Set("X-IPAM-Signature", Sign(secret, ts, body))
		req.Header.Set("X-IPAM-Event", ev.Type)
		req.Header.Set("X-IPAM-Delivery", ev.ID)
	}
	resp, err := c.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, fmt.Errorf("rejected with HTTP %d", resp.StatusCode)
	}
	return resp.StatusCode, nil
}

// Mail is the message an email target gets for an event.
func Mail(ev Event, to []string) mail.Message {
	var b strings.Builder
	b.WriteString(ev.Text() + "\n\n")
	if ev.Alert != nil && ev.Alert.Annotations["description"] != "" {
		b.WriteString(ev.Alert.Annotations["description"] + "\n\n")
	}
	fmt.Fprintf(&b, "Event: %s\nTime: %s\n", ev.Type, ev.OccurredAt.UTC().Format("2006-01-02 15:04 UTC"))
	return mail.Message{To: to, Subject: "[cloudipam] " + ev.Text(), Text: b.String()}
}

// digestLines is how many events a digest describes; the rest is counted.
const digestLines = 100

// DigestMail is one message about several events.
func DigestMail(events []Event, to []string) mail.Message {
	if len(events) == 1 {
		return Mail(events[0], to)
	}
	counts := map[string]int{}
	for _, ev := range events {
		counts[ev.Type]++
	}
	var kinds []string
	for _, t := range slices.Sorted(maps.Keys(counts)) {
		kinds = append(kinds, fmt.Sprintf("%d %s", counts[t], t))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d events: %s\n\n", len(events), strings.Join(kinds, ", "))
	for _, ev := range events[:min(len(events), digestLines)] {
		fmt.Fprintf(&b, "%s  %s\n", ev.OccurredAt.UTC().Format("2006-01-02 15:04 UTC"), ev.Text())
	}
	if n := len(events) - digestLines; n > 0 {
		fmt.Fprintf(&b, "\nand %d more. The full list is in the audit log.\n", n)
	}
	return mail.Message{To: to, Subject: fmt.Sprintf("[cloudipam] %d events: %s", len(events), strings.Join(kinds, ", ")), Text: b.String()}
}

// Send delivers one event to a target of any kind and says how it went. An
// email target succeeds when at least one recipient is accepted: repeating the
// mail for one bad address would only send it to the others again.
func Send(ctx context.Context, c *http.Client, m *mail.Mailer, w domain.Webhook, ev Event, now time.Time) (result string, refused []string, err error) {
	if w.Kind != domain.WebhookEmail {
		status, err := Deliver(ctx, c, w, ev, now)
		return fmt.Sprintf("delivered, HTTP %d", status), nil, err
	}
	refused, err = m.Send(ctx, Mail(ev, w.Recipients))
	result = "accepted by the SMTP server"
	if len(refused) > 0 {
		result += ", except for " + strings.Join(refused, ", ")
	}
	return result, refused, err
}

// Deliverer runs the delivery loop.
type Deliverer struct {
	src     Source
	mailer  *mail.Mailer // nil: mail is off
	metrics *metrics.Metrics
	log     *slog.Logger
	now     func() time.Time

	state map[string]*targetState
}

// targetState is the retry state of one target.
// shortcut: kept per replica; a leader failover restarts the 24 hour window.
type targetState struct {
	failures int
	since    time.Time // first failure of the current streak
	next     time.Time
}

// SetMailer lets email targets work. Call it before Run.
func (d *Deliverer) SetMailer(m *mail.Mailer) { d.mailer = m }

func New(src Source, m *metrics.Metrics, log *slog.Logger) *Deliverer {
	return &Deliverer{src: src, metrics: m, log: log, now: time.Now, state: map[string]*targetState{}}
}

// Run delivers every log_export_interval_seconds until ctx ends.
func (d *Deliverer) Run(ctx context.Context) {
	for {
		interval := d.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

func (d *Deliverer) tick(ctx context.Context) time.Duration {
	settings, err := d.src.Settings(ctx)
	if err != nil {
		d.log.Warn("webhooks: load settings", "err", err)
		return 10 * time.Second
	}
	interval := time.Duration(settings.LogExportIntervalSeconds) * time.Second
	targets, err := d.src.Webhooks(ctx)
	if err != nil {
		d.log.Warn("webhooks: load targets", "err", err)
		return interval
	}
	client := NewClient(settings.WebhookAllowPrivateTargets)
	live := map[string]bool{}
	for _, w := range targets {
		live[w.Name] = true
		st := d.state[w.Name]
		if st == nil {
			st = &targetState{}
			d.state[w.Name] = st
		}
		if !w.Enabled {
			*st = targetState{}
			continue
		}
		if d.now().Before(st.next) {
			continue
		}
		if err := d.drain(ctx, client, w, st); err != nil {
			if st.failures == 0 {
				st.since = d.now()
			}
			st.failures++
			st.next = d.now().Add(logexport.Backoff(st.failures, interval))
			d.log.Warn("webhook delivery failed", "target", w.Name, "failures", st.failures, "retry_in", st.next.Sub(d.now()).String(), "err", err)
			continue
		}
		*st = targetState{}
	}
	for name := range d.state {
		if !live[name] {
			delete(d.state, name)
		}
	}
	return interval
}

// digestEvents bounds the events of one digest. An evaluation writes all its
// events at once, so only one with more alerts than this takes two mails.
const digestEvents = 5000

// digest sends one mail for every event since the last one.
func (d *Deliverer) digest(ctx context.Context, w domain.Webhook, st *targetState) error {
	rctx, cancel := context.WithTimeout(ctx, roundTimeout)
	defer cancel()
	_, err := d.src.ExportRound(rctx, domain.WebhookSink(w.Name), digestEvents, func(audit []*domain.AuditEvent) error {
		var events []Event
		for _, e := range audit {
			if ev, ok := EventOf(e); ok && w.Wants(ev.Type) {
				events = append(events, ev)
			}
		}
		if len(events) == 0 {
			return nil
		}
		refused, err := d.mailer.Send(rctx, DigestMail(events, w.Recipients))
		if err == nil && len(refused) > 0 {
			d.log.Warn("mail recipients refused", "target", w.Name, "refused", len(refused), "recipients", len(w.Recipients))
		}
		d.metrics.WebhookDelivery(w.Name, resultOf(err))
		if err != nil && st.failures > 0 && d.now().Sub(st.since) >= giveUpAfter {
			d.metrics.WebhookDelivery(w.Name, "failed")
			return &postgres.SkippedError{Count: len(events), Msg: fmt.Sprintf("gave up on %d events after 24 hours: %v", len(events), err)}
		}
		return truncate(err)
	})
	var sk *postgres.SkippedError
	if errors.Is(err, postgres.ErrExportBusy) || errors.As(err, &sk) {
		return nil
	}
	return err
}

// drain handles events one at a time, so a failure repeats only that event.
func (d *Deliverer) drain(ctx context.Context, client *http.Client, w domain.Webhook, st *targetState) error {
	if w.Digest {
		return d.digest(ctx, w, st)
	}
	sink := domain.WebhookSink(w.Name)
	for range maxRounds {
		rctx, cancel := context.WithTimeout(ctx, roundTimeout)
		n, err := d.src.ExportRound(rctx, sink, 1, func(events []*domain.AuditEvent) error {
			ev, ok := EventOf(events[0])
			if !ok || !w.Wants(ev.Type) {
				return nil
			}
			_, refused, err := Send(rctx, client, d.mailer, w, ev, d.now())
			if err == nil && len(refused) > 0 {
				d.log.Warn("mail recipients refused", "target", w.Name, "refused", len(refused), "recipients", len(w.Recipients))
			}
			d.metrics.WebhookDelivery(w.Name, resultOf(err))
			if err != nil && st.failures > 0 && d.now().Sub(st.since) >= giveUpAfter {
				d.metrics.WebhookDelivery(w.Name, "failed")
				return &postgres.SkippedError{Count: 1, Msg: fmt.Sprintf("gave up on event %d after 24 hours: %v", events[0].ID, err)}
			}
			return truncate(err)
		})
		cancel()
		if errors.Is(err, postgres.ErrExportBusy) {
			return nil
		}
		var sk *postgres.SkippedError
		if err != nil && !errors.As(err, &sk) {
			return err
		}
		if n == 0 && err == nil {
			return nil
		}
	}
	return nil
}

func resultOf(err error) string {
	if err != nil {
		return "error"
	}
	return "ok"
}

func truncate(err error) error {
	if err == nil {
		return nil
	}
	if s := err.Error(); len(s) > maxErrorLen {
		return errors.New(s[:maxErrorLen] + "…")
	}
	return err
}
