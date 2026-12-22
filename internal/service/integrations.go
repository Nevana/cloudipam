package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Nevana/cloudipam/internal/auth"
	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/logexport"
	"github.com/Nevana/cloudipam/internal/webhook"
)

// TestIntegration checks the saved connection to Alertmanager, Elastic or
// Splunk. A failed check is a result, not an error.
func (s *Service) TestIntegration(ctx context.Context, name string) (*domain.IntegrationTest, error) {
	if err := s.authz.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	settings, err := s.store.Read().GetSettings(ctx, false)
	if err != nil {
		return nil, err
	}
	if target, ok := strings.CutPrefix(name, "webhook:"); ok {
		return s.testWebhook(ctx, settings, target)
	}
	var probe func() error
	url := ""
	switch name {
	case domain.IntegrationAlertmanager:
		url = deref(settings.AlertmanagerURL)
		probe = func() error { return probeAlertmanager(ctx, url) }
	case "google", "entra", "okta", "auth0", "keycloak", "gitlab", "oidc":
		p, err := s.signInProvider(ctx, name)
		if err != nil {
			return nil, err
		}
		url = auth.Issuer(p)
		probe = func() error { return probeDiscovery(ctx, url) }
	case domain.SinkElastic, domain.SinkSplunk:
		cfg := settings.LogSink(name)
		url = cfg.URL
		probe = func() error { return logexport.Probe(ctx, cfg) }
	default:
		return nil, domain.Errorf(domain.CodeNotFound, "integration %q not found", name)
	}
	if url == "" {
		return &domain.IntegrationTest{Message: "no URL is set; save one first"}, nil
	}
	if err := probe(); err != nil {
		return &domain.IntegrationTest{Message: err.Error()}, nil
	}
	return &domain.IntegrationTest{OK: true, Message: "connected"}, nil
}

// signInProvider returns the sign-in provider of a kind; there is at most one per kind.
func (s *Service) signInProvider(ctx context.Context, kind string) (*domain.IdentityProvider, error) {
	ps, err := s.store.Read().ListProviders(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		if p.Kind == kind {
			return p, nil
		}
	}
	return nil, domain.Errorf(domain.CodeNotFound, "no %s identity provider is set up", kind)
}

// probeDiscovery fetches the issuer's OIDC discovery document.
func probeDiscovery(ctx context.Context, issuer string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("discovery document rejected with HTTP %d", resp.StatusCode)
	}
	var doc struct {
		Issuer string `json:"issuer"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil || doc.Issuer == "" {
		return errors.New("not an OpenID Connect discovery document")
	}
	return nil
}

func probeAlertmanager(ctx context.Context, base string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/api/v2/status", nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("rejected with HTTP %d", resp.StatusCode)
	}
	return nil
}

// testWebhook sends a test event to one target and reports the result.
func (s *Service) testWebhook(ctx context.Context, settings *domain.Settings, name string) (*domain.IntegrationTest, error) {
	hooks, err := s.store.Read().Webhooks(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(hooks, func(w domain.Webhook) bool { return w.Name == name })
	if i < 0 {
		return nil, domain.Errorf(domain.CodeNotFound, "webhook %q not found", name)
	}
	now := time.Now().UTC()
	ev := webhook.Event{ID: "evt_test_" + strconv.FormatInt(now.UnixNano(), 36), Type: "test", OccurredAt: now, Actor: "test"}
	status, err := webhook.Deliver(ctx, webhook.NewClient(settings.WebhookAllowPrivateTargets), hooks[i], ev, now)
	if err != nil {
		return &domain.IntegrationTest{Message: err.Error()}, nil
	}
	return &domain.IntegrationTest{OK: true, Message: fmt.Sprintf("delivered, HTTP %d", status)}, nil
}
