package domain

import (
	"encoding/json"
	"math/big"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestFieldValidators(t *testing.T) {
	tests := []struct {
		name string
		run  func(f *FieldErrors)
		bad  bool
	}{
		{"slug ok", func(f *FieldErrors) { f.Slug("n", "prod-1") }, false},
		{"slug upper", func(f *FieldErrors) { f.Slug("n", "Prod") }, true},
		{"slug edge dash", func(f *FieldErrors) { f.Slug("n", "-x") }, true},
		{"dns ok", func(f *FieldErrors) { f.DNSName("n", "corp.internal") }, false},
		{"dns bad", func(f *FieldErrors) { f.DNSName("n", "corp..internal") }, true},
		{"maxlen", func(f *FieldErrors) { f.MaxLen("n", "abcd", 3) }, true},
		{"required blank", func(f *FieldErrors) { f.Required("n", "  ") }, true},
		{"range low", func(f *FieldErrors) { f.Range("n", 0, 1, 5) }, true},
		{"range ok", func(f *FieldErrors) { f.Range("n", 5, 1, 5) }, false},
		{"labels too long key", func(f *FieldErrors) { f.Labels("l", Labels{string(make([]byte, 64)): "v"}) }, true},
		{"labels ok", func(f *FieldErrors) { f.Labels("l", Labels{"a": "b"}) }, false},
		{"kind ok", func(f *FieldErrors) { f.Kind("k", "pods") }, false},
		{"kind bad", func(f *FieldErrors) { f.Kind("k", "nodes") }, true},
		{"url ok", func(f *FieldErrors) { f.URL("u", "https://x.example/hec") }, false},
		{"url scheme", func(f *FieldErrors) { f.URL("u", "ftp://x") }, true},
		{"url no host", func(f *FieldErrors) { f.URL("u", "https://") }, true},
		{"export env ok", func(f *FieldErrors) { f.ExportEnv("e", "IPAM_LOG_EXPORT_SPLUNK_TOKEN") }, false},
		{"export env foreign", func(f *FieldErrors) { f.ExportEnv("e", "DATABASE_URL") }, true},
		{"elastic index", func(f *FieldErrors) { f.ElasticIndex("i", "Logs") }, true},
		{"splunk index", func(f *FieldErrors) { f.SplunkIndex("i", "main") }, false},
		{"splunk sourcetype", func(f *FieldErrors) { f.SplunkSourcetype("s", "bad type") }, true},
		{"any set none", func(f *FieldErrors) { AnySet(f, false, false) }, true},
		{"any set one", func(f *FieldErrors) { AnySet(f, false, true) }, false},
		{"not null", func(f *FieldErrors) { NotNull(f, "n", Optional[string]{Set: true, Null: true}) }, true},
	}
	for _, tc := range tests {
		var f FieldErrors
		tc.run(&f)
		if (len(f) > 0) != tc.bad {
			t.Errorf("%s: errors = %v, want bad=%v", tc.name, f, tc.bad)
		}
	}
}

func TestIsUUID(t *testing.T) {
	if !IsUUID("123e4567-e89b-12d3-a456-426614174000") || IsUUID("nope") || IsUUID("") {
		t.Error("IsUUID wrong")
	}
}

func TestOptional(t *testing.T) {
	var body struct {
		A Optional[string]
		B Optional[string]
		C Optional[string]
	}
	if err := json.Unmarshal([]byte(`{"A":"x","B":null}`), &body); err != nil {
		t.Fatal(err)
	}
	if !body.A.Set || body.A.Value != "x" || !body.B.Null || body.C.Set {
		t.Fatalf("unmarshal: %+v", body)
	}
	dst := "old"
	body.C.Apply(&dst)
	body.B.Apply(&dst)
	if dst != "old" {
		t.Error("absent and null must not overwrite")
	}
	body.A.Apply(&dst)
	if dst != "x" {
		t.Error("value must overwrite")
	}
	p := &dst
	body.C.ApplyNullable(&p)
	if p == nil {
		t.Error("absent must keep")
	}
	body.B.ApplyNullable(&p)
	if p != nil {
		t.Error("null must clear")
	}
}

func TestErrors(t *testing.T) {
	var f FieldErrors
	if f.Err() != nil {
		t.Error("empty FieldErrors must be nil")
	}
	f.Add("x", CodeCIDRInvalid, "bad %d", 1)
	if !IsCode(f.Err(), CodeValidation) {
		t.Error("FieldErrors.Err must be VALIDATION_FAILED")
	}
	if !IsCode(NotFound(LevelOrg, "1"), CodeNotFound) || IsCode(nil, CodeNotFound) {
		t.Error("IsCode wrong")
	}
}

func TestActionOf(t *testing.T) {
	for a, op := range AuditActions {
		if ActionOf(op) != a {
			t.Errorf("ActionOf(%s) = %s, want %s", op, ActionOf(op), a)
		}
	}
}

func TestAuditScopeAllows(t *testing.T) {
	id := func(s string) *string { return &s }
	path := AuditPath{OrgID: id("o1"), BlockID: id("b1")}
	tests := []struct {
		name  string
		scope AuditScope
		kind  string
		want  bool
	}{
		{"all", AuditScope{All: true}, "user", true},
		{"hierarchy grant on hierarchy kind", AuditScope{Hierarchy: true}, "block", true},
		{"hierarchy grant never sees users", AuditScope{Hierarchy: true}, "user", false},
		{"org match", AuditScope{Orgs: []string{"o1"}}, "block", true},
		{"block match", AuditScope{Blocks: []string{"b1"}}, "block", true},
		{"other org", AuditScope{Orgs: []string{"o2"}}, "block", false},
		{"empty", AuditScope{}, "block", false},
	}
	for _, tc := range tests {
		if got := tc.scope.Allows(tc.kind, path); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestDiffRows(t *testing.T) {
	got := DiffRows(
		json.RawMessage(`{"name":"a","cidr":"10.0.0.0/8","revision":1,"updated_at":"x"}`),
		json.RawMessage(`{"name":"b","cidr":"10.0.0.0/8","revision":2,"updated_at":"y","new":1}`))
	if len(got) != 2 || got[0].Field != "name" || got[1].Field != "new" {
		t.Errorf("got %+v, want name and new only", got)
	}
}

func TestCapacity(t *testing.T) {
	c := CapacityFromTotals(big.NewInt(256), big.NewInt(64))
	if c.Total != "256" || c.Allocated != "64" || c.Available != "192" || c.Utilization != 0.25 {
		t.Errorf("got %+v", c)
	}
	if over := CapacityFromTotals(big.NewInt(4), big.NewInt(9)); over.Available != "0" {
		t.Errorf("over-allocated must clamp to 0, got %s", over.Available)
	}
	if zero := CapacityFromTotals(big.NewInt(0), big.NewInt(0)); zero.Utilization != 0 {
		t.Error("zero total must not divide by zero")
	}
	parent := netip.MustParsePrefix("10.0.0.0/24")
	n := NewCapacity(parent, []netip.Prefix{netip.MustParsePrefix("10.0.0.0/25")})
	if n.Family != "ipv4" || n.Allocated != "128" || !n.LargestFreePrefix.Valid || n.LargestFreePrefix.Value != 25 {
		t.Errorf("NewCapacity: %+v", n)
	}
	if FamilyOf(netip.MustParsePrefix("2001:db8::/32")) != "ipv6" {
		t.Error("FamilyOf ipv6")
	}
}

func TestPermissionsAndPaths(t *testing.T) {
	seen := map[Permission]bool{}
	for _, p := range AllPermissions() {
		if p == "" || seen[p] {
			t.Errorf("permission %q empty or duplicated", p)
		}
		seen[p] = true
	}
	if PermsFor[LevelBlock].Create != "ipam.blocks.create" {
		t.Error("PermsFor block create")
	}
	np := NodePath{Org: "o", Block: "b"}
	if np.At(LevelBlock) != "b" || np.At(LevelStage) != "" || np.At(LevelRoot) != "" {
		t.Error("NodePath.At")
	}
}

func TestLastRunFailed(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		r    EvaluationResult
		want bool
	}{
		{"never failed", EvaluationResult{EvaluatedAt: now}, false},
		{"failed after success", EvaluationResult{EvaluatedAt: now, LastErrorAt: now.Add(time.Minute)}, true},
		{"failed before success", EvaluationResult{EvaluatedAt: now, LastErrorAt: now.Add(-time.Minute)}, false},
	} {
		if got := tc.r.LastRunFailed(); got != tc.want {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
}

func TestLogSink(t *testing.T) {
	url, env := "https://splunk.example", "IPAM_LOG_EXPORT_TEST_TOKEN"
	s := &Settings{SplunkHECURL: &url, SplunkTokenEnv: &env}
	c := s.LogSink(SinkSplunk)
	if !c.Enabled() || c.TokenConfigured() {
		t.Errorf("token env unset: %+v", c)
	}
	t.Setenv(env, "tok")
	if c.Token() != "tok" || !c.TokenConfigured() {
		t.Error("token must come from the environment")
	}
	if e := s.LogSink(SinkElastic); e.Enabled() || !e.TokenConfigured() {
		t.Errorf("unconfigured elastic: %+v", e)
	}
}

func TestSettingsClientView(t *testing.T) {
	url := "http://alertmanager:9093"
	full := &Settings{
		UtilizationWarningThreshold: 0.7, UtilizationCriticalThreshold: 0.9,
		ProtectNewBlocks: true, TrashRetentionDays: 14, AuditRetentionDays: 400,
		AlertmanagerURL: &url, ElasticURL: &url, Revision: 5,
		Webhooks:      []Webhook{{Name: "ops"}},
		ManagedFields: []string{"audit_retention_days"},
	}
	cv := full.ClientView()
	if cv.UtilizationWarningThreshold != 0.7 || cv.UtilizationCriticalThreshold != 0.9 ||
		!cv.ProtectNewBlocks || cv.TrashRetentionDays != 14 || cv.Revision != 5 {
		t.Errorf("client view dropped a field the UI needs: %+v", cv)
	}
	if cv.Rev() != 5 {
		t.Errorf("Rev() = %d, want 5", cv.Rev())
	}
	// The reduced view must not carry deployment configuration. Marshalling it
	// is the real contract: the admin keys must be absent, not merely zeroed.
	b, err := json.Marshal(cv)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"alertmanager_url", "elastic_url", "audit_retention_days", "webhooks", "require_mfa_local_admins"} {
		if strings.Contains(string(b), key) {
			t.Errorf("client view exposes %q: %s", key, b)
		}
	}
	for _, key := range []string{"utilization_warning_threshold", "protect_new_blocks", "trash_retention_days", "managed_fields", "revision"} {
		if !strings.Contains(string(b), key) {
			t.Errorf("client view is missing %q: %s", key, b)
		}
	}
}

func TestFreeWaiting(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2027, 1, d, 0, 0, 0, 0, time.UTC) }
	p := netip.MustParsePrefix
	got := FreeWaiting(p("10.0.0.0/24"), []netip.Prefix{p("10.0.0.0/27")}, []WaitingRange{
		{CIDR: p("10.0.0.0/26"), Until: day(5)}, {CIDR: p("10.0.0.32/28"), Until: day(9)}, // deleted twice, the inner part later
		{CIDR: p("10.0.0.128/26"), Until: day(7)}, {CIDR: p("10.0.1.0/24"), Until: day(7)}, // the last one is outside
	})
	var s []string
	for _, w := range got {
		s = append(s, w.CIDR.String()+"@"+w.Until.Format("02"))
	}
	if want := "10.0.0.32/28@09 10.0.0.48/28@05 10.0.0.128/26@07"; strings.Join(s, " ") != want {
		t.Errorf("waiting = %v, want %s", s, want)
	}
	if w := NewWaiting(got); w.Addresses != "96" {
		t.Errorf("addresses = %s, want 96", w.Addresses)
	}
	if NewWaiting(nil) != nil {
		t.Error("nothing waits, want nil")
	}
}
