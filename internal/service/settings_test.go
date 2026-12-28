package service

import (
	"testing"

	"github.com/Nevana/cloudipam/internal/domain"
)

func validSettings() *domain.Settings {
	return &domain.Settings{
		UtilizationWarningThreshold: 0.8, UtilizationCriticalThreshold: 0.95,
		AlertEvalIntervalSeconds: 60, InviteValidHours: 24, SecondaryRangeOverlap: domain.OverlapWarn, AuditRetentionDays: 400,
		ElasticIndex: "cloudipam-audit", SplunkSourcetype: "cloudipam:audit",
		LogExportBatchSize: 500, LogExportIntervalSeconds: 10,
	}
}

func ptr(s string) *string { return &s }

// fieldsOf returns the fields named in a validation error.
func fieldsOf(t *testing.T, err error) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	if err == nil {
		return out
	}
	e, ok := domain.AsError(err)
	if !ok {
		t.Fatalf("not a domain error: %v", err)
	}
	for _, f := range e.Fields {
		out[f.Field] = true
	}
	return out
}

func TestValidateSettingsLogExport(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(*domain.Settings)
		field string // "" = valid
	}{
		{"defaults", func(*domain.Settings) {}, ""},
		{"elastic without key", func(s *domain.Settings) { s.ElasticURL = ptr("http://es:9200") }, ""},
		{"elastic with key", func(s *domain.Settings) {
			s.ElasticURL, s.ElasticAPIKeyEnv = ptr("https://es.example:9200"), ptr("IPAM_LOG_EXPORT_ELASTIC_KEY")
		}, ""},
		{"elastic bad url", func(s *domain.Settings) { s.ElasticURL = ptr("es:9200") }, "elastic_url"},
		{"elastic upper-case index", func(s *domain.Settings) { s.ElasticIndex = "Audit" }, "elastic_index"},
		{"key env without prefix", func(s *domain.Settings) { s.ElasticAPIKeyEnv = ptr("IPAM_DATABASE_URL") }, "elastic_api_key_env"},
		{"splunk needs a token", func(s *domain.Settings) { s.SplunkHECURL = ptr("https://splunk:8088") }, "splunk_token_env"},
		{"splunk complete", func(s *domain.Settings) {
			s.SplunkHECURL, s.SplunkTokenEnv, s.SplunkIndex = ptr("https://splunk:8088"), ptr("IPAM_LOG_EXPORT_SPLUNK_TOKEN"), ptr("ipam")
		}, ""},
		{"splunk bad index", func(s *domain.Settings) { s.SplunkIndex = ptr("_internal") }, "splunk_index"},
		{"splunk bad sourcetype", func(s *domain.Settings) { s.SplunkSourcetype = "has space" }, "splunk_sourcetype"},
		{"token env lower-case", func(s *domain.Settings) { s.SplunkTokenEnv = ptr("ipam_log_export_x") }, "splunk_token_env"},
		{"batch too large", func(s *domain.Settings) { s.LogExportBatchSize = 5001 }, "log_export_batch_size"},
		{"interval zero", func(s *domain.Settings) { s.LogExportIntervalSeconds = 0 }, "log_export_interval_seconds"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := validSettings()
			c.edit(s)
			got := fieldsOf(t, validateSettings(s))
			if c.field == "" && len(got) > 0 {
				t.Fatalf("want valid, got errors on %v", got)
			}
			if c.field != "" && (!got[c.field] || len(got) != 1) {
				t.Fatalf("want an error on %s only, got %v", c.field, got)
			}
		})
	}
}
