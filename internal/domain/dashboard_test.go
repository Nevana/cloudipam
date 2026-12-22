package domain

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"testing"
)

// DashboardPanels must list exactly the panels of DASH_PANELS in app.js.
func TestDashboardPanelsMatchTheUI(t *testing.T) {
	js, err := os.ReadFile("../../web/static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)const DASH_PANELS = \[(.*?)\n\];`).FindSubmatch(js)
	if block == nil {
		t.Fatal("DASH_PANELS not found in app.js")
	}
	var ui []string
	for _, m := range regexp.MustCompile(`(?:kpiTile\('|id: ')([^']+)'`).FindAllSubmatch(block[1], -1) {
		ui = append(ui, string(m[1]))
	}
	if !slices.Equal(ui, DashboardPanels) {
		t.Errorf("app.js panels %q\ndomain panels %q", ui, DashboardPanels)
	}
	raw, err := os.ReadFile("../../deploy/helm/cloud-ipam/schema/settings.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Defs struct {
			DashboardLayout struct {
				Items struct {
					Properties struct {
						Panel struct {
							Enum []string `json:"enum"`
						} `json:"panel"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"dashboardLayout"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	if chart := schema.Defs.DashboardLayout.Items.Properties.Panel.Enum; !slices.Equal(chart, DashboardPanels) {
		t.Errorf("schema/settings.json panels %q\ndomain panels %q", chart, DashboardPanels)
	}
}

func TestCheckDefaultDashboard(t *testing.T) {
	for name, tc := range map[string]struct {
		in  []DashboardPanel
		bad bool
	}{
		"built-in panel":  {[]DashboardPanel{{Panel: "Alerts", W: 12, H: 4}}, false},
		"typo":            {[]DashboardPanel{{Panel: "Alert", W: 12, H: 4}}, true},
		"empty":           {[]DashboardPanel{}, true},
		"off the grid":    {[]DashboardPanel{{Panel: "Alerts", X: 6, W: 12, H: 4}}, true},
		"duplicate panel": {[]DashboardPanel{{Panel: "Alerts", W: 6, H: 4}, {Panel: "Alerts", X: 6, W: 6, H: 4}}, true},
	} {
		if got := CheckDefaultDashboard(tc.in) != ""; got != tc.bad {
			t.Errorf("%s: invalid = %v, want %v", name, got, tc.bad)
		}
	}
}
