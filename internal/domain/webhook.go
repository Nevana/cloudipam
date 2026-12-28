package domain

import (
	"net/mail"
	"os"
	"regexp"
	"slices"
	"time"
)

// Webhook target kinds.
const (
	WebhookSlack = "slack"
	WebhookTeams = "teams"
	WebhookJSON  = "json"
	WebhookEmail = "email" // sent through the SMTP server (IPAM_SMTP_*) instead of a URL
)

// Webhook event types.
const (
	EventAlertFiring     = "alert.firing"
	EventAlertResolved   = "alert.resolved"
	EventAlertSilenced   = "alert.silenced"
	EventAlertUnsilenced = "alert.unsilenced"
	EventOverlapDetected = "overlap.detected"
	EventNodeCreated     = "node.created"
	EventNodeDeleted     = "node.deleted"
	EventTest            = "test" // only from the test button
)

var (
	WebhookKinds  = []string{WebhookSlack, WebhookTeams, WebhookJSON, WebhookEmail}
	WebhookEvents = []string{EventAlertFiring, EventAlertResolved, EventAlertSilenced, EventAlertUnsilenced, EventOverlapDetected, EventNodeCreated, EventNodeDeleted}

	webhookNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	webhookEnvRe  = regexp.MustCompile(`^IPAM_WEBHOOK_[A-Z0-9_]{1,115}$`)
)

const (
	MaxWebhooks          = 50 // targets
	MaxWebhookRecipients = 50 // addresses of one email target
)

// WebhookSink is the cursor name of a target in ipam.log_export_cursors.
func WebhookSink(name string) string { return "webhook:" + name }

// Webhook is one notification target. The URL and the signing secret live in
// server environment variables named by URLEnv and SecretEnv, never here. An
// email target has Recipients instead.
type Webhook struct {
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	URLEnv     string   `json:"url_env"`
	SecretEnv  *string  `json:"secret_env"`
	Recipients []string `json:"recipients,omitempty"`
	// Digest sends an email target one mail for all events that came up since the last one.
	Digest  bool     `json:"digest,omitempty"`
	Events  []string `json:"events"` // empty: every event
	Enabled bool     `json:"enabled"`
	// Status is read-only and ignored on input.
	Status *WebhookStatus `json:"status,omitempty"`
}

// URL reads the target URL from the environment.
func (w Webhook) URL() string { return os.Getenv(w.URLEnv) }

// Configured reports whether the server has the variable the target needs: its
// URL, or the SMTP server for email.
func (w Webhook) Configured() bool {
	if w.Kind == WebhookEmail {
		return os.Getenv("IPAM_SMTP_HOST") != ""
	}
	return w.URL() != ""
}

// Secret reads the signing secret from the environment.
func (w Webhook) Secret() string {
	if w.SecretEnv == nil {
		return ""
	}
	return os.Getenv(*w.SecretEnv)
}

// Wants reports whether the target takes events of this type.
func (w Webhook) Wants(event string) bool {
	return len(w.Events) == 0 || slices.Contains(w.Events, event)
}

// WebhookStatus is a target's delivery progress.
type WebhookStatus struct {
	URLConfigured       bool       `json:"url_configured"`
	SecretConfigured    bool       `json:"secret_configured"`
	FailedTotal         int64      `json:"failed_total"`
	LastSuccessAt       *time.Time `json:"last_success_at"` // the last event handled, delivered or filtered out
	LastError           *string    `json:"last_error"`
	LastErrorAt         *time.Time `json:"last_error_at"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
}

// Validate checks one target and adds the problems to f under field.
func (w Webhook) Validate(f *FieldErrors, field string) {
	if !webhookNameRe.MatchString(w.Name) {
		f.Add(field+".name", CodeValidation, "must be 1-63 characters: a-z, 0-9, '_' or '-', starting with a letter or digit")
	}
	if !slices.Contains(WebhookKinds, w.Kind) {
		f.Add(field+".kind", CodeValidation, "must be slack, teams, json or email")
	}
	if w.Kind == WebhookEmail {
		w.validateEmail(f, field)
	} else {
		w.validateURL(f, field)
	}
	for _, e := range w.Events {
		if !slices.Contains(WebhookEvents, e) {
			f.Add(field+".events", CodeValidation, "unknown event %q", e)
		}
	}
}

func (w Webhook) validateEmail(f *FieldErrors, field string) {
	if w.URLEnv != "" || w.SecretEnv != nil {
		f.Add(field+".url_env", CodeValidation, "kind email takes recipients, not url_env or secret_env")
	}
	if n := len(w.Recipients); n < 1 || n > MaxWebhookRecipients {
		f.Add(field+".recipients", CodeValidation, "needs 1 to %d email addresses", MaxWebhookRecipients)
	}
	for _, r := range w.Recipients {
		if a, err := mail.ParseAddress(r); err != nil || a.Address != r || len(r) > 254 {
			f.Add(field+".recipients", CodeValidation, "%q is not an email address", r)
		}
	}
}

func (w Webhook) validateURL(f *FieldErrors, field string) {
	if len(w.Recipients) > 0 {
		f.Add(field+".recipients", CodeValidation, "only kind email has recipients")
	}
	if w.Digest {
		f.Add(field+".digest", CodeValidation, "only kind email has a digest")
	}
	if !webhookEnvRe.MatchString(w.URLEnv) {
		f.Add(field+".url_env", CodeValidation, "must name an environment variable starting with IPAM_WEBHOOK_, e.g. IPAM_WEBHOOK_SLACK_URL")
	}
	if w.SecretEnv != nil && !webhookEnvRe.MatchString(*w.SecretEnv) {
		f.Add(field+".secret_env", CodeValidation, "must name an environment variable starting with IPAM_WEBHOOK_, e.g. IPAM_WEBHOOK_SIGNING_SECRET")
	}
	if w.Kind == WebhookJSON && w.SecretEnv == nil {
		f.Add(field+".secret_env", CodeValidation, "is required for kind json: generic payloads are signed")
	}
}
