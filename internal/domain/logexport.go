package domain

import (
	"os"
	"time"
)

// Log export sinks. Each has its own cursor in ipam.log_export_cursors.
const (
	SinkElastic = "elastic"
	SinkSplunk  = "splunk"
)

var LogSinks = []string{SinkElastic, SinkSplunk}

// LogSinkConfig is one sink's part of the settings.
type LogSinkConfig struct {
	Sink     string
	URL      string // empty: the sink is off
	TokenEnv string // name of the variable holding the token; may be empty for Elastic
}

func (c LogSinkConfig) Enabled() bool { return c.URL != "" }

// Token reads the sink's token from the environment.
func (c LogSinkConfig) Token() string {
	if c.TokenEnv == "" {
		return ""
	}
	return os.Getenv(c.TokenEnv)
}

// TokenConfigured reports whether the sink has what it needs to authenticate.
func (c LogSinkConfig) TokenConfigured() bool {
	return c.TokenEnv == "" || c.Token() != ""
}

// LogSink returns the configuration of one sink.
func (s *Settings) LogSink(sink string) LogSinkConfig {
	c := LogSinkConfig{Sink: sink}
	switch sink {
	case SinkElastic:
		c.URL, c.TokenEnv = deref(s.ElasticURL), deref(s.ElasticAPIKeyEnv)
	case SinkSplunk:
		c.URL, c.TokenEnv = deref(s.SplunkHECURL), deref(s.SplunkTokenEnv)
	}
	return c
}

// LogExportCursor is the stored progress of one sink.
type LogExportCursor struct {
	Sink                string     `json:"sink"`
	ExportedThroughID   int64      `json:"exported_through_id"`
	ExportedTotal       int64      `json:"exported_total"`
	SkippedTotal        int64      `json:"skipped_total"`
	LastAttemptAt       *time.Time `json:"last_attempt_at"`
	LastSuccessAt       *time.Time `json:"last_success_at"`
	LastError           *string    `json:"last_error"`
	LastErrorAt         *time.Time `json:"last_error_at"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	// Pending counts events not yet exported, up to MaxPendingCount.
	Pending int64 `json:"pending"`
}

// MaxPendingCount caps the backlog count in the status, so reading it stays
// cheap however far a sink has fallen behind.
const MaxPendingCount = 100_000

// LogExportStatus is a sink's configuration and progress, for super admins.
type LogExportStatus struct {
	Enabled         bool    `json:"enabled"`
	URL             *string `json:"url"`
	TokenEnv        *string `json:"token_env"`
	TokenConfigured bool    `json:"token_configured"`
	LogExportCursor
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// Integrations that can be tested, besides the log sinks.
const IntegrationAlertmanager = "alertmanager"

// IntegrationTest is the outcome of a connection test.
type IntegrationTest struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}
