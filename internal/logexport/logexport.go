// Package logexport ships the audit log to Elastic (bulk API) and Splunk
// (HTTP Event Collector). Each sink is on while its URL is set in the
// settings, and follows its own cursor through ipam.audit_log: a batch is
// sent, and only once the sink accepts it does the cursor move past it. A
// failed batch is sent again after a backoff, so every event arrives at
// least once.
package logexport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Nevana/cloudIPAM/internal/domain"
	"github.com/Nevana/cloudIPAM/internal/metrics"
	"github.com/Nevana/cloudIPAM/internal/repository/postgres"
)

// Source is the storage the exporter needs; *postgres.Store implements it.
type Source interface {
	Settings(ctx context.Context) (*domain.Settings, error)
	ExportRound(ctx context.Context, sink string, limit int, send func([]*domain.AuditEvent) error) (int, error)
	RecordExportError(ctx context.Context, sink, msg string) error
}

const (
	defaultInterval = 10 * time.Second
	maxBackoff      = 5 * time.Minute
	// maxRounds bounds how many full batches one tick sends per sink, so a
	// large backlog does not starve the other sink.
	maxRounds    = 20
	roundTimeout = 30 * time.Second
	maxErrorLen  = 500
)

type Exporter struct {
	src     Source
	metrics *metrics.Metrics
	log     *slog.Logger
	client  *http.Client
	host    string
	now     func() time.Time

	state map[string]*sinkState
}

// sinkState is the backoff of one sink.
// shortcut: kept per replica, so N replicas retry a down sink N times per
// backoff period; store it on the cursor row if that load ever matters.
type sinkState struct {
	failures int
	next     time.Time
}

// New builds an exporter. host is sent to Splunk as the event host.
func New(src Source, m *metrics.Metrics, log *slog.Logger, host string) *Exporter {
	x := &Exporter{
		src: src, metrics: m, log: log, host: host,
		client: &http.Client{Timeout: 15 * time.Second},
		now:    time.Now,
		state:  map[string]*sinkState{},
	}
	for _, s := range domain.LogSinks {
		x.state[s] = &sinkState{}
	}
	return x
}

// Run exports every log_export_interval_seconds until ctx ends, re-reading
// the settings each time so changes apply without a restart.
func (x *Exporter) Run(ctx context.Context) {
	for {
		interval := x.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// tick runs one export pass over all sinks and returns the wait until the
// next one.
func (x *Exporter) tick(ctx context.Context) time.Duration {
	settings, err := x.src.Settings(ctx)
	if err != nil {
		x.log.Warn("log export: load settings", "err", err)
		return defaultInterval
	}
	interval := time.Duration(settings.LogExportIntervalSeconds) * time.Second
	for _, sink := range domain.LogSinks {
		cfg := settings.LogSink(sink)
		st := x.state[sink]
		if !cfg.Enabled() {
			*st = sinkState{}
			continue
		}
		if x.now().Before(st.next) {
			continue
		}
		if err := x.drain(ctx, cfg, settings); err != nil {
			st.failures++
			st.next = x.now().Add(Backoff(st.failures, interval))
			x.log.Warn("log export failed", "sink", sink, "failures", st.failures, "retry_in", st.next.Sub(x.now()).String(), "err", err)
			continue
		}
		*st = sinkState{}
	}
	return interval
}

// Backoff is the wait after the given number of consecutive failures:
// the interval, doubled for each further failure, at most maxBackoff.
func Backoff(failures int, interval time.Duration) time.Duration {
	d := interval
	for i := 1; i < failures && d < maxBackoff; i++ {
		d *= 2
	}
	return min(max(d, time.Second), maxBackoff)
}

// drain sends full batches until the sink has caught up (or maxRounds).
func (x *Exporter) drain(ctx context.Context, cfg domain.LogSinkConfig, s *domain.Settings) error {
	if !cfg.TokenConfigured() {
		err := fmt.Errorf("environment variable %s is not set on the server", cfg.TokenEnv)
		x.metrics.LogExportPush(cfg.Sink, "error")
		if rerr := x.src.RecordExportError(ctx, cfg.Sink, err.Error()); rerr != nil {
			x.log.Warn("log export: record error", "sink", cfg.Sink, "err", rerr)
		}
		return err
	}
	send := x.sender(cfg, s)
	for range maxRounds {
		rctx, cancel := context.WithTimeout(ctx, roundTimeout)
		n, err := x.src.ExportRound(rctx, cfg.Sink, s.LogExportBatchSize, func(events []*domain.AuditEvent) error {
			err := send(rctx, events)
			x.metrics.LogExportPush(cfg.Sink, resultOf(err))
			if skippable(err) {
				err = sendEach(rctx, send, events)
			}
			var sk *postgres.SkippedError
			if errors.As(err, &sk) {
				x.log.Warn("log export skipped events the sink refused", "sink", cfg.Sink, "skipped", sk.Count, "detail", sk.Msg)
				x.metrics.LogExportEvents(cfg.Sink, len(events)-sk.Count, x.now())
			} else if err == nil {
				x.metrics.LogExportEvents(cfg.Sink, len(events), x.now())
			}
			if err != nil {
				return truncate(err)
			}
			return nil
		})
		cancel()
		if errors.Is(err, postgres.ErrExportBusy) {
			return nil
		}
		if err != nil {
			return err
		}
		if n > 0 {
			x.log.Debug("log export", "sink", cfg.Sink, "events", n)
		}
		if n < s.LogExportBatchSize {
			return nil
		}
	}
	return nil
}

// skippable is a refusal of the events themselves (a malformed one), which
// retrying cannot fix. Auth, timeout and rate-limit refusals are not.
func skippable(err error) bool {
	var rej *RejectedError
	if !errors.As(err, &rej) {
		return false
	}
	switch rej.Status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	}
	return rej.Status >= 400 && rej.Status < 500
}

// sendEach resends a refused batch one event at a time, so one bad event
// does not hold back the rest. Events refused for good are skipped and
// reported through a SkippedError; any other failure aborts the round.
func sendEach(ctx context.Context, send sendFunc, events []*domain.AuditEvent) error {
	var msg string
	n := 0
	for _, e := range events {
		err := send(ctx, []*domain.AuditEvent{e})
		if err == nil {
			continue
		}
		if !skippable(err) {
			return err
		}
		if n++; n == 1 {
			msg = fmt.Sprintf("skipped event %d: %v", e.ID, err)
		}
	}
	if n == 0 {
		return nil
	}
	if n > 1 {
		msg += fmt.Sprintf(" (and %d more)", n-1)
	}
	return &postgres.SkippedError{Count: n, Msg: msg}
}

type sendFunc func(context.Context, []*domain.AuditEvent) error

func (x *Exporter) sender(cfg domain.LogSinkConfig, s *domain.Settings) sendFunc {
	token := cfg.Token()
	switch cfg.Sink {
	case domain.SinkElastic:
		return func(ctx context.Context, events []*domain.AuditEvent) error {
			body, err := EncodeElastic(events, s.ElasticIndex)
			if err != nil {
				return err
			}
			return x.post(ctx, joinURL(cfg.URL, "/_bulk"), "application/x-ndjson", authHeader("ApiKey", token), body, checkBulk)
		}
	default:
		index := ""
		if s.SplunkIndex != nil {
			index = *s.SplunkIndex
		}
		return func(ctx context.Context, events []*domain.AuditEvent) error {
			body, err := EncodeSplunk(events, index, s.SplunkSourcetype, x.host)
			if err != nil {
				return err
			}
			return x.post(ctx, hecURL(cfg.URL), "application/json", authHeader("Splunk", token), body, nil)
		}
	}
}

// Probe checks that a sink answers and accepts its credentials, without
// sending an audit event. Splunk answers an empty event with 400 "No data"
// (code 5) once the token is valid, and 403 otherwise.
func Probe(ctx context.Context, cfg domain.LogSinkConfig) error {
	if !cfg.TokenConfigured() {
		return fmt.Errorf("the server variable %s is not set", cfg.TokenEnv)
	}
	method, target, scheme := http.MethodGet, joinURL(cfg.URL, "/"), "ApiKey"
	if cfg.Sink == domain.SinkSplunk {
		method, target, scheme = http.MethodPost, hecURL(cfg.URL), "Splunk"
	}
	req, err := http.NewRequestWithContext(ctx, method, target, nil)
	if err != nil {
		return err
	}
	if a := authHeader(scheme, cfg.Token()); a != "" {
		req.Header.Set("Authorization", a)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	var hec struct{ Code int }
	_ = json.Unmarshal(body, &hec)
	if cfg.Sink == domain.SinkSplunk && resp.StatusCode == http.StatusBadRequest && hec.Code == 5 {
		return nil
	}
	if resp.StatusCode >= 300 {
		// The reply is shown to the admin, so a URL pointed at an internal
		// service must not be able to read its pages back.
		detail := strings.TrimSpace(string(body))
		if len(detail) > 200 {
			detail = detail[:200] + "…"
		}
		return &RejectedError{Status: resp.StatusCode, Detail: detail}
	}
	return nil
}

// RejectedError is a response the sink sent but did not accept.
type RejectedError struct {
	Status int
	Detail string
}

func (e *RejectedError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("rejected with HTTP %d", e.Status)
	}
	return fmt.Sprintf("rejected with HTTP %d: %s", e.Status, e.Detail)
}

func resultOf(err error) string {
	var rej *RejectedError
	switch {
	case err == nil:
		return "ok"
	case errors.As(err, &rej):
		return "rejected"
	default:
		return "error"
	}
}

func (x *Exporter) post(ctx context.Context, target, contentType, auth string, body []byte, check func([]byte) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := x.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return &RejectedError{Status: resp.StatusCode, Detail: strings.TrimSpace(string(respBody))}
	}
	if check != nil {
		return check(respBody)
	}
	return nil
}

// checkBulk fails when any item of a bulk response failed. A 409 means the
// event is already in the index (an earlier attempt got it there), which
// counts as delivered.
func checkBulk(body []byte) error {
	var r struct {
		Errors bool `json:"errors"`
		Items  []map[string]struct {
			Status int             `json:"status"`
			Error  json.RawMessage `json:"error"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return fmt.Errorf("bulk response: %w", err)
	}
	if !r.Errors {
		return nil
	}
	for _, item := range r.Items {
		for _, res := range item {
			if res.Status >= 300 && res.Status != http.StatusConflict {
				return &RejectedError{Status: res.Status, Detail: string(res.Error)}
			}
		}
	}
	return nil
}

// Document is the JSON form of an exported event, the same for both sinks.
type Document struct {
	Timestamp time.Time `json:"@timestamp"`
	Service   string    `json:"service"`
	*domain.AuditEvent
}

// elasticDocument shadows Document's snapshots with their JSON text.
type elasticDocument struct {
	Document
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

func document(e *domain.AuditEvent) Document {
	e.Changes = []domain.FieldChange{}
	if e.Action == "update" {
		e.Changes = domain.DiffRows(e.Before, e.After)
	}
	return Document{Timestamp: e.OccurredAt.UTC(), Service: "cloud-ipam", AuditEvent: e}
}

// EncodeElastic builds a bulk request body. Each event is created with its
// audit id as _id, so sending a batch again does not duplicate it.
func EncodeElastic(events []*domain.AuditEvent, index string) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, e := range events {
		action := map[string]map[string]string{"create": {"_index": index, "_id": fmt.Sprint(e.ID)}}
		if err := enc.Encode(action); err != nil {
			return nil, err
		}
		doc := elasticDocument{Document: document(e), Before: string(e.Before), After: string(e.After)}
		// The same field differs in type between events (settings.id is a
		// boolean, every other id a string), and Elastic's dynamic mapping
		// rejects the second type it sees, which would stall the export for
		// good. So snapshots and change values go as text.
		for i, c := range doc.Changes {
			doc.Changes[i].Old, doc.Changes[i].New = asText(c.Old), asText(c.New)
		}
		if err := enc.Encode(doc); err != nil {
			return nil, err
		}
	}
	return b.Bytes(), nil
}

// asText renders a value as a string, keeping null.
func asText(v any) any {
	switch x := v.(type) {
	case nil, string:
		return x
	}
	j, _ := json.Marshal(v)
	return string(j)
}

// EncodeSplunk builds an HEC body: one event object after another.
func EncodeSplunk(events []*domain.AuditEvent, index, sourcetype, host string) ([]byte, error) {
	type hecEvent struct {
		Time       float64  `json:"time"`
		Host       string   `json:"host,omitempty"`
		Source     string   `json:"source"`
		Sourcetype string   `json:"sourcetype"`
		Index      string   `json:"index,omitempty"`
		Event      Document `json:"event"`
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, e := range events {
		ev := hecEvent{
			Time: float64(e.OccurredAt.UnixMilli()) / 1000, Host: host,
			Source: "cloud-ipam", Sourcetype: sourcetype, Index: index, Event: document(e),
		}
		if err := enc.Encode(ev); err != nil {
			return nil, err
		}
	}
	return b.Bytes(), nil
}

func authHeader(scheme, token string) string {
	if token == "" {
		return ""
	}
	return scheme + " " + token
}

func joinURL(base, path string) string {
	return strings.TrimRight(base, "/") + path
}

// hecURL accepts either the HEC base URL or the full event endpoint.
func hecURL(base string) string {
	if u, err := url.Parse(base); err == nil && strings.Contains(u.Path, "/services/collector") {
		return base
	}
	return joinURL(base, "/services/collector/event")
}

// truncate keeps error messages stored on the cursor short.
func truncate(err error) error {
	if s := err.Error(); len(s) > maxErrorLen {
		return errors.New(s[:maxErrorLen] + "…")
	}
	return err
}
