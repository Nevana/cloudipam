package service

import (
	"testing"

	"github.com/Nevana/cloudipam/internal/domain"
)

// vis is a Visibility that sees only the levels in see and limits those in limited.
type vis struct {
	super        bool
	see, limited map[domain.Level]bool
}

func (v vis) SuperAdmin() bool                                 { return v.super }
func (v vis) CanSee(l domain.Level, _ domain.NodePath) bool    { return v.see[l] }
func (v vis) Scope(domain.Level, domain.NodePath) domain.Scope { return domain.Scope{All: v.super} }
func (v vis) Limited(l domain.Level, _ domain.NodePath) bool   { return v.limited[l] }

func TestCountableAndShowsCapacity(t *testing.T) {
	p := domain.NodePath{}
	lv := func(ls ...domain.Level) map[domain.Level]bool {
		m := map[domain.Level]bool{}
		for _, l := range ls {
			m[l] = true
		}
		return m
	}
	tests := []struct {
		name            string
		v               Visibility
		level           domain.Level
		countable, show bool
	}{
		{"super admin", vis{super: true}, domain.LevelBlock, true, true},
		{"read grant on node and children", vis{see: lv(domain.LevelBlock, domain.LevelStage)}, domain.LevelBlock, true, true},
		{"ancestor only is limited", vis{see: lv(domain.LevelBlock), limited: lv(domain.LevelBlock)}, domain.LevelBlock, false, false},
		{"custom role cannot read the child level", vis{see: lv(domain.LevelBlock)}, domain.LevelBlock, true, false},
		{"leaf level has no children to sum", vis{see: lv(domain.LevelSecondaryRange)}, domain.LevelSecondaryRange, true, true},
		{"not visible", vis{}, domain.LevelBlock, false, false},
	}
	for _, tc := range tests {
		if got := countable(tc.v, tc.level, p); got != tc.countable {
			t.Errorf("%s: countable = %v, want %v", tc.name, got, tc.countable)
		}
		if got := showsCapacity(tc.v, tc.level, p); got != tc.show {
			t.Errorf("%s: showsCapacity = %v, want %v", tc.name, got, tc.show)
		}
	}
}

// orgVis sees only the orgs in its set, so filterVisible must really filter.
type orgVis struct {
	vis
	orgs map[string]bool
}

func (v orgVis) CanSee(_ domain.Level, p domain.NodePath) bool { return v.orgs[p.Org] }

func TestFilterVisible(t *testing.T) {
	items := []string{"a", "b", "c"}
	path := func(s string) domain.NodePath { return domain.NodePath{Org: s} }
	if got := filterVisible(vis{super: true}, domain.LevelOrg, items, path); len(got) != 3 {
		t.Errorf("super admin sees all, got %v", got)
	}
	got := filterVisible(orgVis{orgs: map[string]bool{"a": true, "c": true}}, domain.LevelOrg, items, path)
	if len(got) != 2 || got[0] != "a" || got[1] != "c" {
		t.Errorf("want [a c], got %v", got)
	}
	if got := filterVisible(vis{}, domain.LevelOrg, items, path); len(got) != 0 {
		t.Errorf("no grants sees nothing, got %v", got)
	}
}

func TestVerdictAndMore(t *testing.T) {
	if (verdict{}).err() != nil {
		t.Error("no violations must be no error")
	}
	var v verdict
	v.violations.Add("cidr", domain.CodeCIDROverlap, "first")
	v.violations.Add("cidr", domain.CodeCIDRNotContained, "second")
	if !domain.IsCode(v.err(), domain.CodeCIDROverlap) {
		t.Errorf("first violation must decide the code, got %v", v.err())
	}
	if more(1) != "" || more(3) != " and 2 more" {
		t.Errorf("more: %q %q", more(1), more(3))
	}
}
