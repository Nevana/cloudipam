package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Nevana/cloudIPAM/internal/domain"
	"github.com/Nevana/cloudIPAM/internal/repository/postgres"
	"github.com/Nevana/cloudIPAM/internal/reqctx"
)

// ManageSettings applies the settings the deployment owns (IPAM_MANAGED_SETTINGS:
// a JSON object with the fields of PATCH /v1/settings) and makes those fields
// read-only through the API. Every replica calls it at startup with the same
// value; only a replica that finds a difference writes, as system:deployment.
func (s *Service) ManageSettings(ctx context.Context, raw string) error {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &keys); err != nil {
		return fmt.Errorf("IPAM_MANAGED_SETTINGS: %w", err)
	}
	var in domain.SettingsUpdate
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return fmt.Errorf("IPAM_MANAGED_SETTINGS: %w", err)
	}
	// An empty object is valid: the chart sends one to lock the Integrations page alone.
	if len(keys) > 0 {
		if err := checkSettingsUpdate(in); err != nil {
			return fmt.Errorf("IPAM_MANAGED_SETTINGS: %w", err)
		}
	}
	ctx = reqctx.WithActor(ctx, "system:deployment")
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		cur, err := r.GetSettings(ctx, true)
		if err != nil {
			return err
		}
		if err := loadWebhooks(ctx, r, cur, in); err != nil {
			return err
		}
		before := *cur
		mergeSettings(cur, in)
		if err := validateSettings(cur); err != nil {
			return err
		}
		if len(changedFields(&before, cur, slices.Collect(maps.Keys(keys)))) == 0 {
			return nil
		}
		if err := r.UpdateSettings(ctx, cur); err != nil {
			return err
		}
		if in.Webhooks.Set {
			return r.SetWebhooks(ctx, in.Webhooks.Value)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("IPAM_MANAGED_SETTINGS: %w", err)
	}
	s.managed = managedSet(keys)
	return nil
}

// integrationFields are the settings behind the Integrations page (Alertmanager,
// Elastic, Splunk and their export pace).
var integrationFields = []string{
	"alertmanager_url",
	"elastic_url", "elastic_index", "elastic_api_key_env",
	"splunk_hec_url", "splunk_index", "splunk_sourcetype", "splunk_token_env",
	"log_export_batch_size", "log_export_interval_seconds",
}

// managedSet is the fields the deployment owns: the given ones, plus the
// Integrations page, which the chart always sets.
func managedSet(keys map[string]json.RawMessage) []string {
	fields := map[string]bool{}
	for _, k := range integrationFields {
		fields[k] = true
	}
	for k := range keys {
		fields[k] = true
	}
	return slices.Sorted(maps.Keys(fields))
}

func (s *Service) managedFields() []string { return append([]string{}, s.managed...) }

// checkManaged refuses an update that changes a field the deployment owns.
// Sending a managed field with its current value is fine, so forms can send
// every field they show.
func (s *Service) checkManaged(before, after *domain.Settings) error {
	var f domain.FieldErrors
	for _, k := range changedFields(before, after, s.managed) {
		f.Add(k, domain.CodeValidation, "is managed by the deployment (IPAM_MANAGED_SETTINGS) and cannot be changed here")
	}
	return f.Err()
}

// loadWebhooks puts the stored webhook targets into cur when in replaces
// them, so changedFields and checkManaged compare the lists.
func loadWebhooks(ctx context.Context, r *postgres.Repo, cur *domain.Settings, in domain.SettingsUpdate) error {
	if !in.Webhooks.Set {
		return nil
	}
	ws, err := r.Webhooks(ctx)
	cur.Webhooks = normWebhooks(ws)
	return err
}

// normWebhooks drops the read-only status and sorts by name, so two lists
// with the same targets compare equal.
func normWebhooks(ws []domain.Webhook) []domain.Webhook {
	out := make([]domain.Webhook, len(ws))
	for i, w := range ws {
		w.Status = nil
		if w.Events == nil {
			w.Events = []string{}
		}
		out[i] = w
	}
	slices.SortFunc(out, func(a, b domain.Webhook) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// changedFields returns the JSON fields among keys whose values differ.
func changedFields(a, b *domain.Settings, keys []string) []string {
	ja, jb := settingsJSON(a), settingsJSON(b)
	var out []string
	for _, k := range keys {
		if !bytes.Equal(ja[k], jb[k]) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func settingsJSON(st *domain.Settings) map[string]json.RawMessage {
	b, _ := json.Marshal(st) // plain fields; cannot fail
	var m map[string]json.RawMessage
	_ = json.Unmarshal(b, &m)
	return m
}
