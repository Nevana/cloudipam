package logexport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Nevana/cloudIPAM/internal/domain"
	"github.com/Nevana/cloudIPAM/internal/repository/postgres"
)

// fakeSource keeps events and per-sink cursors in memory and behaves like
// postgres.Store.ExportRound: the cursor moves only when send succeeds.
type fakeSource struct {
	mu       sync.Mutex
	settings domain.Settings
	events   []*domain.AuditEvent
	cursor   map[string]int // index of the next event to send
	errors   map[string]string
	busy     bool
}

func newSource(n int, s domain.Settings) *fakeSource {
	f := &fakeSource{settings: s, cursor: map[string]int{}, errors: map[string]string{}}
	for i := 1; i <= n; i++ {
		f.events = append(f.events, &domain.AuditEvent{
			ID: int64(i), OccurredAt: time.Unix(1700000000+int64(i), 0), Actor: "alice", Action: "create",
			Resource: domain.AuditResource{Kind: "org", ID: "o1", Name: "eu.acme"},
		})
	}
	return f
}

func (f *fakeSource) Settings(context.Context) (*domain.Settings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.settings
	return &s, nil
}

func (f *fakeSource) ExportRound(_ context.Context, sink string, limit int, send func([]*domain.AuditEvent) error) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy {
		return 0, postgres.ErrExportBusy
	}
	from := f.cursor[sink]
	to := min(from+limit, len(f.events))
	if from == to {
		return 0, nil
	}
	err := send(f.events[from:to])
	var sk *postgres.SkippedError
	if errors.As(err, &sk) {
		f.cursor[sink] = to
		f.errors[sink] = sk.Msg
		return to - from, nil
	}
	if err != nil {
		f.errors[sink] = err.Error()
		return 0, err
	}
	f.cursor[sink] = to
	delete(f.errors, sink)
	return to - from, nil
}

func (f *fakeSource) RecordExportError(_ context.Context, sink, msg string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errors[sink] = msg
	return nil
}

func (f *fakeSource) at(sink string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cursor[sink]
}

func baseSettings() domain.Settings {
	return domain.Settings{ElasticIndex: "audit", SplunkSourcetype: "cloud-ipam:audit", LogExportBatchSize: 2, LogExportIntervalSeconds: 10}
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// clock is a settable time for the backoff checks.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newExporter(src Source) (*Exporter, *clock) {
	x := New(src, nil, quiet(), "replica-1")
	c := &clock{t: time.Unix(1800000000, 0)}
	x.now = c.now
	return x, c
}

func TestBackoff(t *testing.T) {
	cases := []struct {
		failures int
		interval time.Duration
		want     time.Duration
	}{
		{1, 10 * time.Second, 10 * time.Second},
		{2, 10 * time.Second, 20 * time.Second},
		{4, 10 * time.Second, 80 * time.Second},
		{10, 10 * time.Second, maxBackoff},
		{1, time.Hour, maxBackoff},
		{1, 0, time.Second},
	}
	for _, c := range cases {
		if got := Backoff(c.failures, c.interval); got != c.want {
			t.Errorf("Backoff(%d, %s) = %s, want %s", c.failures, c.interval, got, c.want)
		}
	}
}

func TestEncodeElasticIsIdempotentBulk(t *testing.T) {
	src := newSource(2, baseSettings())
	body, err := EncodeElastic(src.events, "audit")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	if len(lines) != 4 {
		t.Fatalf("want 4 NDJSON lines, got %d: %s", len(lines), body)
	}
	var action map[string]map[string]string
	if err := json.Unmarshal([]byte(lines[2]), &action); err != nil {
		t.Fatal(err)
	}
	if action["create"]["_id"] != "2" || action["create"]["_index"] != "audit" {
		t.Fatalf("action line: %s", lines[2])
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(lines[3]), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["@timestamp"] != "2023-11-14T22:13:22Z" || doc["service"] != "cloud-ipam" || doc["actor"] != "alice" {
		t.Fatalf("document: %s", lines[3])
	}
}

func TestEncodeElasticChangesAreText(t *testing.T) {
	e := &domain.AuditEvent{ID: 1, Action: "update",
		Before: json.RawMessage(`{"vlan":1,"description":null}`), After: json.RawMessage(`{"vlan":2,"description":"x"}`)}
	body, err := EncodeElastic([]*domain.AuditEvent{e}, "audit")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `{"field":"vlan","old":"1","new":"2"}`) {
		t.Fatalf("changes keep their type: %s", body)
	}
	// settings.id is a boolean and every other id a string: both must index.
	for _, id := range []string{"true", `"3f2b"`} {
		e.Before = json.RawMessage(`{"id":` + id + `}`)
		body, _ = EncodeElastic([]*domain.AuditEvent{e}, "audit")
		var doc map[string]any
		if err := json.Unmarshal([]byte(strings.Split(strings.TrimSpace(string(body)), "\n")[1]), &doc); err != nil {
			t.Fatal(err)
		}
		if _, ok := doc["before"].(string); !ok {
			t.Fatalf("before must be text, got %T", doc["before"])
		}
	}
}

func TestProbe(t *testing.T) {
	t.Setenv("IPAM_LOG_EXPORT_T", "tok")
	reply := func(status int, body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}))
	}
	for _, c := range []struct {
		name    string
		sink    string
		status  int
		body    string
		env     string
		wantErr string
	}{
		{"splunk accepts a good token", domain.SinkSplunk, 400, `{"text":"No data", "code": 5}`, "IPAM_LOG_EXPORT_T", ""},
		{"splunk refuses a bad token", domain.SinkSplunk, 403, `{"text":"Invalid token","code":4}`, "IPAM_LOG_EXPORT_T", "403"},
		{"splunk other 400 is a failure", domain.SinkSplunk, 400, `{"code":6}`, "IPAM_LOG_EXPORT_T", "400"},
		{"elastic answers", domain.SinkElastic, 200, `{}`, "IPAM_LOG_EXPORT_T", ""},
		{"unset variable", domain.SinkElastic, 200, `{}`, "IPAM_LOG_EXPORT_MISSING", "not set"},
		{"long reply is cut", domain.SinkElastic, 500, strings.Repeat("x", 5000), "", "…"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := reply(c.status, c.body)
			defer srv.Close()
			err := Probe(context.Background(), domain.LogSinkConfig{Sink: c.sink, URL: srv.URL, TokenEnv: c.env})
			switch {
			case c.wantErr == "" && err != nil:
				t.Fatalf("want success, got %v", err)
			case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
				t.Fatalf("want error containing %q, got %v", c.wantErr, err)
			case err != nil && len(err.Error()) > 300:
				t.Fatalf("error not capped: %d bytes", len(err.Error()))
			}
		})
	}
}

func TestEncodeSplunkEvents(t *testing.T) {
	src := newSource(2, baseSettings())
	body, err := EncodeSplunk(src.events, "ipam", "cloud-ipam:audit", "host-1")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	n := 0
	for dec.More() {
		var ev struct {
			Time       float64        `json:"time"`
			Host       string         `json:"host"`
			Index      string         `json:"index"`
			Sourcetype string         `json:"sourcetype"`
			Event      map[string]any `json:"event"`
		}
		if err := dec.Decode(&ev); err != nil {
			t.Fatal(err)
		}
		n++
		if ev.Index != "ipam" || ev.Host != "host-1" || ev.Sourcetype != "cloud-ipam:audit" || ev.Event["id"] != float64(n) {
			t.Fatalf("event %d: %+v", n, ev)
		}
	}
	if n != 2 {
		t.Fatalf("want 2 events, got %d", n)
	}
}

func TestCheckBulk(t *testing.T) {
	cases := []struct {
		body string
		ok   bool
	}{
		{`{"errors":false,"items":[{"create":{"status":201}}]}`, true},
		{`{"errors":true,"items":[{"create":{"status":201}},{"create":{"status":409,"error":{"type":"version_conflict_engine_exception"}}}]}`, true},
		{`{"errors":true,"items":[{"create":{"status":400,"error":{"type":"mapper_parsing_exception"}}}]}`, false},
		{`not json`, false},
	}
	for _, c := range cases {
		if err := checkBulk([]byte(c.body)); (err == nil) != c.ok {
			t.Errorf("checkBulk(%s) = %v, want ok=%v", c.body, err, c.ok)
		}
	}
}

func TestHECURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://splunk:8088":                            "https://splunk:8088/services/collector/event",
		"https://splunk:8088/":                           "https://splunk:8088/services/collector/event",
		"https://splunk:8088/services/collector/event":   "https://splunk:8088/services/collector/event",
		"https://splunk:8088/services/collector/raw?x=1": "https://splunk:8088/services/collector/raw?x=1",
	} {
		if got := hecURL(in); got != want {
			t.Errorf("hecURL(%s) = %s, want %s", in, got, want)
		}
	}
}

// stub is an Elastic-and-Splunk-shaped endpoint that fails while fail is set.
type stub struct {
	mu       sync.Mutex
	fail     bool
	requests int
	ids      []string
	auth     []string
}

func (s *stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests++
	s.auth = append(s.auth, r.Header.Get("Authorization"))
	if s.fail {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	sc := bufio.NewScanner(r.Body)
	for sc.Scan() {
		var line map[string]map[string]any
		_ = json.Unmarshal(sc.Bytes(), &line)
		if a, ok := line["create"]; ok {
			s.ids = append(s.ids, a["_id"].(string))
		}
		if e, ok := line["event"]; ok {
			s.ids = append(s.ids, jsonString(e["id"]))
		}
	}
	if strings.HasSuffix(r.URL.Path, "/_bulk") {
		_, _ = io.WriteString(w, `{"errors":false,"items":[]}`)
		return
	}
	_, _ = io.WriteString(w, `{"text":"Success","code":0}`)
}

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (s *stub) snapshot() (int, []string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests, append([]string{}, s.ids...), append([]string{}, s.auth...)
}

func TestTickDrainsInBatches(t *testing.T) {
	st := &stub{}
	srv := httptest.NewServer(st)
	defer srv.Close()
	s := baseSettings()
	s.ElasticURL = &srv.URL
	src := newSource(5, s)
	x, _ := newExporter(src)

	x.tick(context.Background())
	if got := src.at(domain.SinkElastic); got != 5 {
		t.Fatalf("cursor at %d, want 5", got)
	}
	reqs, ids, auth := st.snapshot()
	if reqs != 3 || strings.Join(ids, ",") != "1,2,3,4,5" {
		t.Fatalf("requests=%d ids=%v", reqs, ids)
	}
	if auth[0] != "" {
		t.Fatalf("no key configured, but sent Authorization %q", auth[0])
	}
	if src.at(domain.SinkSplunk) != 0 {
		t.Fatal("splunk is off and must not move")
	}
}

func TestTickSkipsEventTheSinkRefuses(t *testing.T) {
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(string(b), `"_id":"3"`) {
			http.Error(w, "mapper_parsing_exception", http.StatusBadRequest)
			return
		}
		for _, id := range []string{"1", "2", "4", "5"} {
			if strings.Contains(string(b), `"_id":"`+id+`"`) {
				got = append(got, id)
			}
		}
		_, _ = io.WriteString(w, `{"errors":false,"items":[]}`)
	}))
	defer srv.Close()
	s := baseSettings()
	s.ElasticURL = &srv.URL
	s.LogExportBatchSize = 5 // one round, so a later success does not clear last_error
	src := newSource(5, s)
	x, _ := newExporter(src)

	x.tick(context.Background())
	if c := src.at(domain.SinkElastic); c != 5 {
		t.Fatalf("cursor at %d, want 5", c)
	}
	if strings.Join(got, ",") != "1,2,4,5" {
		t.Fatalf("delivered %v, want 1,2,4,5", got)
	}
	if e := src.errors[domain.SinkElastic]; !strings.Contains(e, "skipped event 3") {
		t.Fatalf("last error %q", e)
	}
}

func TestSkippable(t *testing.T) {
	for status, want := range map[int]bool{400: true, 413: true, 401: false, 403: false, 408: false, 429: false, 500: false} {
		if got := skippable(&RejectedError{Status: status}); got != want {
			t.Errorf("skippable(%d) = %v, want %v", status, got, want)
		}
	}
	if skippable(errors.New("connection refused")) || skippable(nil) {
		t.Error("network errors and nil must not be skipped")
	}
}

func TestTickFailureKeepsCursorAndBacksOff(t *testing.T) {
	st := &stub{fail: true}
	srv := httptest.NewServer(st)
	defer srv.Close()
	t.Setenv("IPAM_LOG_EXPORT_TEST_TOKEN", "hec-token")
	s := baseSettings()
	s.SplunkHECURL, s.SplunkTokenEnv = &srv.URL, ptr("IPAM_LOG_EXPORT_TEST_TOKEN")
	src := newSource(3, s)
	x, clk := newExporter(src)

	x.tick(context.Background())
	if src.at(domain.SinkSplunk) != 0 {
		t.Fatal("cursor moved although the sink rejected the batch")
	}
	if !strings.Contains(src.errors[domain.SinkSplunk], "503") {
		t.Fatalf("error not recorded: %q", src.errors[domain.SinkSplunk])
	}

	// Within the backoff nothing is sent.
	clk.t = clk.t.Add(5 * time.Second)
	x.tick(context.Background())
	if reqs, _, _ := st.snapshot(); reqs != 1 {
		t.Fatalf("sent %d requests during backoff, want 1", reqs)
	}

	// Second failure doubles the wait.
	clk.t = clk.t.Add(6 * time.Second)
	x.tick(context.Background())
	if got := x.state[domain.SinkSplunk].next.Sub(clk.t); got != 20*time.Second {
		t.Fatalf("second backoff %s, want 20s", got)
	}

	// Once the sink recovers, the same events go out and the cursor moves.
	st.mu.Lock()
	st.fail = false
	st.mu.Unlock()
	clk.t = clk.t.Add(21 * time.Second)
	x.tick(context.Background())
	if src.at(domain.SinkSplunk) != 3 {
		t.Fatalf("cursor at %d after recovery, want 3", src.at(domain.SinkSplunk))
	}
	if x.state[domain.SinkSplunk].failures != 0 {
		t.Fatal("failures not reset after success")
	}
	_, ids, auth := st.snapshot()
	if strings.Join(ids, ",") != "1,2,3" {
		t.Fatalf("delivered ids %v", ids)
	}
	if auth[len(auth)-1] != "Splunk hec-token" {
		t.Fatalf("Authorization %q", auth[len(auth)-1])
	}
}

func TestTickMissingTokenIsRecordedWithoutSending(t *testing.T) {
	st := &stub{}
	srv := httptest.NewServer(st)
	defer srv.Close()
	s := baseSettings()
	s.ElasticURL, s.ElasticAPIKeyEnv = &srv.URL, ptr("IPAM_LOG_EXPORT_UNSET_FOR_TEST")
	src := newSource(1, s)
	x, _ := newExporter(src)

	x.tick(context.Background())
	if reqs, _, _ := st.snapshot(); reqs != 0 {
		t.Fatalf("sent %d requests without a token", reqs)
	}
	if !strings.Contains(src.errors[domain.SinkElastic], "IPAM_LOG_EXPORT_UNSET_FOR_TEST") {
		t.Fatalf("error not recorded: %q", src.errors[domain.SinkElastic])
	}
}

func TestTickBusyCursorIsNotAFailure(t *testing.T) {
	s := baseSettings()
	u := "http://127.0.0.1:1"
	s.ElasticURL = &u
	src := newSource(1, s)
	src.busy = true
	x, _ := newExporter(src)
	x.tick(context.Background())
	if x.state[domain.SinkElastic].failures != 0 {
		t.Fatal("a cursor held by another replica counted as a failure")
	}
}

func TestResultOf(t *testing.T) {
	if resultOf(nil) != "ok" || resultOf(&RejectedError{Status: 400}) != "rejected" || resultOf(errors.New("dial")) != "error" {
		t.Fatal("wrong result labels")
	}
}

func ptr(s string) *string { return &s }
