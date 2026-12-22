package domain

import (
	"fmt"
	"slices"
)

// DashboardPanel is one box of a dashboard layout.
type DashboardPanel struct {
	Panel string `json:"panel"`
	X     int    `json:"x"` // column, 0-11
	Y     int    `json:"y"` // row, 0-1000
	W     int    `json:"w"` // columns of the 12-column grid, 1-12
	H     int    `json:"h"` // rows, 1-100
}

// DashboardPanels are the panels the UI knows (DASH_PANELS in web/static/app.js).
var DashboardPanels = []string{
	"Total capacity", "IPv4 utilization", "IPv6 utilization", "Active alerts",
	"Closest to full", "Allocation map", "Alerts", "Recent changes", "Stage utilization by type", "Links",
	"Running out soonest", "Utilization by org", "Most free space", "Utilization by hyperscaler", "Busiest stages",
	"Stages without subnetworks", "Blocks without stages", "Most active people", "Sign-ins and tokens",
}

// CheckDashboard reports why a layout is not valid, or "" when it is.
func CheckDashboard(l []DashboardPanel) string {
	if len(l) > 32 {
		return "at most 32 panels"
	}
	seen := map[string]bool{}
	for _, x := range l {
		if x.Panel == "" || len(x.Panel) > 64 || seen[x.Panel] || x.X < 0 || x.W < 1 || x.X+x.W > 12 ||
			x.Y < 0 || x.Y > 1000 || x.H < 1 || x.H > 100 {
			return "each panel needs a unique name, x from 0 and w from 1 with x+w at most 12, y from 0 to 1000 and h from 1 to 100"
		}
		seen[x.Panel] = true
	}
	return ""
}

// CheckDefaultDashboard is CheckDashboard plus known panel names, so a typo
// in the deployment's default stops the rollout instead of showing an empty
// dashboard. A user's own layout may keep panels a newer UI dropped.
func CheckDefaultDashboard(l []DashboardPanel) string {
	if len(l) == 0 {
		return "needs at least one panel; null restores the built-in layout"
	}
	if msg := CheckDashboard(l); msg != "" {
		return msg
	}
	for _, x := range l {
		if !slices.Contains(DashboardPanels, x.Panel) {
			return fmt.Sprintf("unknown panel %q", x.Panel)
		}
	}
	return ""
}
