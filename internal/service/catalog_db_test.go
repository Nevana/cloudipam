package service

import (
	"context"
	"testing"

	"github.com/Nevana/cloudipam/internal/domain"
)

func TestHyperscalerLifecycle(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()

	if _, err := s.CreateHyperscaler(ctx, domain.HyperscalerCreate{Slug: "Bad Slug", DisplayName: "x"}); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("bad slug: %v", err)
	}
	h, err := s.CreateHyperscaler(ctx, domain.HyperscalerCreate{Slug: "colo", DisplayName: "On-prem"})
	if err != nil {
		t.Fatal(err)
	}
	if !h.Enabled {
		t.Error("a new hyperscaler is enabled by default")
	}
	if _, err := s.CreateHyperscaler(ctx, domain.HyperscalerCreate{Slug: "colo", DisplayName: "Again"}); !domain.IsCode(err, domain.CodeDuplicate) {
		t.Errorf("duplicate slug: %v", err)
	}

	rename := domain.HyperscalerUpdate{DisplayName: domain.Optional[string]{Set: true, Value: "Datacenter"}}
	if _, err := s.UpdateHyperscaler(ctx, "colo", h.Revision+9, rename); !domain.IsCode(err, domain.CodeRevisionMismatch) {
		t.Errorf("stale revision: %v", err)
	}
	if _, err := s.UpdateHyperscaler(ctx, "colo", 0, domain.HyperscalerUpdate{}); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("empty update: %v", err)
	}
	up, err := s.UpdateHyperscaler(ctx, "colo", h.Revision, rename)
	if err != nil || up.DisplayName != "Datacenter" || up.Revision <= h.Revision {
		t.Fatalf("update: %+v, %v", up, err)
	}

	// An org that uses it blocks the delete.
	if _, err := s.CreateOrg(ctx, domain.OrgCreate{Name: "dc", DisplayName: "DC", Hyperscaler: "colo"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteHyperscaler(ctx, "colo", 0); !domain.IsCode(err, domain.CodeInUse) {
		t.Errorf("delete while in use: %v", err)
	}
	if err := s.DeleteHyperscaler(ctx, "nope", 0); !domain.IsCode(err, domain.CodeNotFound) {
		t.Errorf("delete unknown: %v", err)
	}
}

func TestCatalogLifecycle(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	kind := domain.CatalogStageTypes

	if _, err := s.CreateCatalog(ctx, kind, domain.CatalogCreate{Slug: "qa", DisplayName: "QA"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetCatalog(ctx, kind, "qa")
	if err != nil || got.SortOrder != 100 {
		t.Fatalf("default sort order: %+v, %v", got, err)
	}
	if _, err := s.CreateCatalog(ctx, kind, domain.CatalogCreate{Slug: "qa", DisplayName: "QA"}); !domain.IsCode(err, domain.CodeDuplicate) {
		t.Errorf("duplicate: %v", err)
	}
	if _, err := s.CreateCatalog(ctx, kind, domain.CatalogCreate{Slug: "z", DisplayName: ""}); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("missing display name: %v", err)
	}
	up, err := s.UpdateCatalog(ctx, kind, "qa", got.Revision, domain.CatalogUpdate{Description: domain.Optional[string]{Set: true, Value: "quality"}})
	if err != nil || up.Description != "quality" {
		t.Fatalf("update: %+v, %v", up, err)
	}
	if _, err := s.UpdateCatalog(ctx, kind, "qa", got.Revision, domain.CatalogUpdate{Description: domain.Optional[string]{Set: true, Value: "x"}}); !domain.IsCode(err, domain.CodeRevisionMismatch) {
		t.Errorf("stale revision: %v", err)
	}

	// A stage that uses the type blocks its delete; an unused one goes.
	_, blk, _ := tree(t, s)
	if _, err := s.CreateStage(ctx, blk.ID, domain.StageCreate{StageType: "qa", CIDR: "10.0.32.0/20"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCatalog(ctx, kind, "qa", 0); !domain.IsCode(err, domain.CodeInUse) {
		t.Errorf("delete while in use: %v", err)
	}
	if _, err := s.CreateCatalog(ctx, domain.CatalogSubnetTypes, domain.CatalogCreate{Slug: "edge", DisplayName: "Edge"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCatalog(ctx, domain.CatalogSubnetTypes, "edge", 0); err != nil {
		t.Errorf("delete unused: %v", err)
	}
	list, err := s.ListCatalog(ctx, kind)
	if err != nil || len(list) == 0 {
		t.Errorf("list: %d, %v", len(list), err)
	}
}

func TestSettingsUpdate(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	cur, err := s.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	set := func(w float64) domain.SettingsUpdate {
		return domain.SettingsUpdate{UtilizationWarningThreshold: domain.Optional[float64]{Set: true, Value: w}}
	}
	out, err := s.UpdateSettings(ctx, cur.Revision, set(0.5))
	if err != nil || out.UtilizationWarningThreshold != 0.5 {
		t.Fatalf("update: %+v, %v", out, err)
	}
	if _, err := s.UpdateSettings(ctx, cur.Revision, set(0.6)); !domain.IsCode(err, domain.CodeRevisionMismatch) {
		t.Errorf("stale revision: %v", err)
	}
	// Warning must stay below critical.
	if _, err := s.UpdateSettings(ctx, 0, set(0.99)); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("warning above critical: %v", err)
	}
}

func TestDashboardDefaultLayoutSetting(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	layout := func(l []domain.DashboardPanel, null bool) domain.SettingsUpdate {
		return domain.SettingsUpdate{DashboardDefaultLayout: domain.Optional[[]domain.DashboardPanel]{Set: true, Null: null, Value: l}}
	}
	alerts := []domain.DashboardPanel{{Panel: "Alerts", W: 12, H: 4}}
	st, err := s.UpdateSettings(ctx, 0, layout(alerts, false))
	if err != nil || len(st.DashboardDefaultLayout) != 1 || st.DashboardDefaultLayout[0].Panel != "Alerts" {
		t.Fatalf("set the default: %+v, %v", st, err)
	}
	if _, err := s.UpdateSettings(ctx, 0, layout([]domain.DashboardPanel{{Panel: "Alertz", W: 12, H: 4}}, false)); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("unknown panel: %v, want a validation error", err)
	}
	if st, err := s.UpdateSettings(ctx, 0, layout(nil, true)); err != nil || st.DashboardDefaultLayout != nil {
		t.Errorf("null restores the built-in layout: %+v, %v", st.DashboardDefaultLayout, err)
	}
	if err := s.ManageSettings(ctx, `{"dashboard_default_layout": [{"panel": "Typo", "x": 0, "y": 0, "w": 12, "h": 4}]}`); err == nil {
		t.Error("a typo in the managed default must stop startup")
	}
	if err := s.ManageSettings(ctx, `{"dashboard_default_layout": [{"panel": "Alerts", "x": 0, "y": 0, "w": 12, "h": 4}]}`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateSettings(ctx, 0, layout(nil, true)); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("changing the managed default: %v, want a validation error", err)
	}
}
