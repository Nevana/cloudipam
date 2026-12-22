package iam

import (
	"slices"
	"testing"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

var (
	viewer    = []string{"ipam.orgs.get", "ipam.blocks.get", "ipam.stages.get", "ipam.subnetworks.get", "ipam.secondaryRanges.get", "ipam.iam.getPolicy"}
	allocator = append(append([]string{}, viewer...), "ipam.subnetworks.create", "ipam.subnetworks.update", "ipam.secondaryRanges.create")
)

// Org A has block B with stages S1 and S2; S1 has subnetwork N.
var (
	pOrgA  = domain.NodePath{Org: "A"}
	pOrgZ  = domain.NodePath{Org: "Z"}
	pBlock = domain.NodePath{Org: "A", Block: "B"}
	pS1    = domain.NodePath{Org: "A", Block: "B", Stage: "S1"}
	pS2    = domain.NodePath{Org: "A", Block: "B", Stage: "S2"}
	pNet   = domain.NodePath{Org: "A", Block: "B", Stage: "S1", Subnetwork: "N"}
)

func TestInheritanceFromOrg(t *testing.T) {
	a := NewAccess(false, []postgres.AccessRow{{Level: domain.LevelOrg, ID: "A", Path: pOrgA, Permissions: viewer}})
	for _, c := range []struct {
		level domain.Level
		p     domain.NodePath
	}{{domain.LevelOrg, pOrgA}, {domain.LevelBlock, pBlock}, {domain.LevelStage, pS2}, {domain.LevelSubnetwork, pNet}, {domain.LevelSecondaryRange, pNet}} {
		if !a.CanSee(c.level, c.p) {
			t.Errorf("org viewer must see %s %v", c.level, c.p)
		}
	}
	if a.CanSee(domain.LevelOrg, pOrgZ) {
		t.Error("org viewer must not see another org")
	}
	if a.Has("ipam.blocks.create", domain.LevelOrg, pOrgA) {
		t.Error("viewer must not create")
	}
}

func TestStageGrantDoesNotLeakSideways(t *testing.T) {
	a := NewAccess(false, []postgres.AccessRow{{Level: domain.LevelStage, ID: "S1", Path: pS1, Permissions: allocator}})
	if !a.Has("ipam.subnetworks.create", domain.LevelStage, pS1) {
		t.Error("allocator on S1 must create subnetworks in S1")
	}
	if a.Has("ipam.subnetworks.create", domain.LevelStage, pS2) {
		t.Error("grant on S1 must not apply to sibling S2")
	}
	if a.CanSee(domain.LevelStage, pS2) {
		t.Error("sibling stage must stay invisible")
	}
	if !a.Has("ipam.secondaryRanges.create", domain.LevelSubnetwork, pNet) {
		t.Error("grant on S1 must be inherited by its subnetwork")
	}
}

func TestAncestorsAreBrowsableButLimited(t *testing.T) {
	a := NewAccess(false, []postgres.AccessRow{{Level: domain.LevelStage, ID: "S1", Path: pS1, Permissions: viewer}})
	if !a.CanSee(domain.LevelOrg, pOrgA) || !a.CanSee(domain.LevelBlock, pBlock) {
		t.Error("ancestors of a grant must be browsable")
	}
	if !a.Limited(domain.LevelBlock, pBlock) || a.Limited(domain.LevelStage, pS1) {
		t.Error("ancestors are limited, the granted node is not")
	}
	if a.Has("ipam.blocks.update", domain.LevelBlock, pBlock) || a.Has(domain.PermIAMGetPolicy, domain.LevelBlock, pBlock) {
		t.Error("browsing an ancestor grants nothing but get")
	}
}

func TestRootAndSuperAdmin(t *testing.T) {
	root := NewAccess(false, []postgres.AccessRow{{Level: domain.LevelRoot, Permissions: viewer}})
	if !root.CanSee(domain.LevelOrg, pOrgZ) || !root.CanSee(domain.LevelSubnetwork, pNet) {
		t.Error("root binding applies everywhere")
	}
	if !NewAccess(true, nil).Has(domain.PermIAMSetPolicy, domain.LevelRoot, domain.NodePath{}) {
		t.Error("super admin has every permission")
	}
	if NewAccess(false, nil).CanSee(domain.LevelOrg, pOrgA) {
		t.Error("no bindings means no access")
	}
}

func TestGrantedSubset(t *testing.T) {
	a := NewAccess(false, []postgres.AccessRow{{Level: domain.LevelOrg, ID: "A", Path: pOrgA, Permissions: viewer}})
	got := a.Granted(domain.LevelBlock, pBlock, []domain.Permission{"ipam.blocks.get", "ipam.blocks.delete"})
	if len(got) != 1 || got[0] != "ipam.blocks.get" {
		t.Errorf("Granted = %v", got)
	}
}

func TestSafeRedirect(t *testing.T) {
	for in, want := range map[string]string{
		"/orgs/1": "/orgs/1", "": "/", "https://evil.example": "/", "//evil.example": "/", "/\\evil": "/", "relative": "/",
	} {
		if got := SafeRedirect(in); got != want {
			t.Errorf("SafeRedirect(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAuditScope(t *testing.T) {
	withAudit := append(append([]string{}, viewer...), "ipam.audit.list")
	a := NewAccess(false, []postgres.AccessRow{
		{Level: domain.LevelStage, ID: "S1", Path: pS1, Permissions: withAudit},
		{Level: domain.LevelOrg, ID: "Z", Path: pOrgZ, Permissions: viewer}, // no audit permission
	})
	s := a.AuditScope()
	if s.All || s.Hierarchy || len(s.Stages) != 1 || s.Stages[0] != "S1" || len(s.Orgs) != 0 {
		t.Errorf("scope = %+v", s)
	}
	s1, z := "S1", "Z"
	if !s.Allows("subnetwork", domain.AuditPath{StageID: &s1}) || s.Allows("org", domain.AuditPath{OrgID: &z}) {
		t.Error("Allows must follow the anchors")
	}
	if s.Allows("user", domain.AuditPath{StageID: &s1}) {
		t.Error("admin-only kinds are never in a non-admin scope")
	}
	if !NewAccess(true, nil).AuditScope().All {
		t.Error("super admins see everything")
	}
}

// Scope must accept exactly the children CanSee accepts.
func TestScopeMatchesCanSee(t *testing.T) {
	nodes := []struct {
		level         domain.Level
		parent, child domain.NodePath
		childID       string
	}{
		{domain.LevelOrg, domain.NodePath{}, pOrgA, "A"},
		{domain.LevelOrg, domain.NodePath{}, pOrgZ, "Z"},
		{domain.LevelBlock, pOrgA, pBlock, "B"},
		{domain.LevelStage, pBlock, pS1, "S1"},
		{domain.LevelStage, pBlock, pS2, "S2"},
		{domain.LevelSubnetwork, pS1, pNet, "N"},
	}
	for name, a := range map[string]*Access{
		"super":  NewAccess(true, nil),
		"none":   NewAccess(false, nil),
		"root":   NewAccess(false, []postgres.AccessRow{{Level: domain.LevelRoot, Permissions: viewer}}),
		"org":    NewAccess(false, []postgres.AccessRow{{Level: domain.LevelOrg, ID: "A", Path: pOrgA, Permissions: viewer}}),
		"stage":  NewAccess(false, []postgres.AccessRow{{Level: domain.LevelStage, ID: "S1", Path: pS1, Permissions: viewer}}),
		"subnet": NewAccess(false, []postgres.AccessRow{{Level: domain.LevelSubnetwork, ID: "N", Path: pNet, Permissions: viewer}}),
	} {
		for _, n := range nodes {
			sc := a.Scope(n.level, n.parent)
			if got, want := sc.All || slices.Contains(sc.IDs, n.childID), a.CanSee(n.level, n.child); got != want {
				t.Errorf("%s %s %s: scope %v, CanSee %v", name, n.level, n.childID, got, want)
			}
		}
	}
}
