package service

import (
	"math/big"
	"net/netip"
	"strings"
	"testing"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/iam"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

// Org A (acme) is dual-stack: IPv4 block B with stage S1 (half of B), and
// IPv6 block C. Org Z (zeta) has only the IPv4 block Y.
var treeRows = &postgres.TreeRows{
	Orgs: []postgres.TreeRow{{ID: "A", Name: "acme"}, {ID: "Z", Name: "zeta"}},
	Blocks: []postgres.TreeRow{
		{ID: "B", Parent: "A", Name: "core", CIDR: netip.MustParsePrefix("10.0.0.0/16")},
		{ID: "C", Parent: "A", Name: "v6", CIDR: netip.MustParsePrefix("fd00::/48")},
		{ID: "Y", Parent: "Z", Name: "edge", CIDR: netip.MustParsePrefix("10.0.128.0/20")},
	},
	Stages: []postgres.TreeRow{{ID: "S1", Parent: "B", Name: "prod", CIDR: netip.MustParsePrefix("10.0.0.0/17")}},
}

func orgNode(t *testing.T, rows ...postgres.AccessRow) func(id string) *domain.TreeNode {
	t.Helper()
	forest := buildTree(treeRows, 3, iam.NewAccess(false, rows))
	return func(id string) *domain.TreeNode {
		for _, n := range forest {
			if n.ID == id {
				return n
			}
		}
		t.Fatalf("org %s not in the tree", id)
		return nil
	}
}

func TestTreeDualStackOrgSumsEachFamily(t *testing.T) {
	org := orgNode(t, grant(domain.LevelOrg, pA, viewer))("A")
	fc := org.CapacityByFamily
	if fc == nil || fc.IPv4 == nil || fc.IPv6 == nil {
		t.Fatalf("dual-stack org: capacity_by_family = %+v, want both families", fc)
	}
	if org.Capacity != nil {
		t.Error("org node still carries the mixed capacity field")
	}
	if fc.IPv4.Family != "ipv4" || fc.IPv4.Total != "65536" || fc.IPv4.Allocated != "32768" {
		t.Errorf("IPv4 = %+v, want the sum of block B only (65536 total, 32768 in stages)", fc.IPv4)
	}
	if v6 := new(big.Int).Lsh(big.NewInt(1), 80).String(); fc.IPv6.Family != "ipv6" || fc.IPv6.Total != v6 || fc.IPv6.Allocated != "0" {
		t.Errorf("IPv6 = %+v, want block C only (%s total)", fc.IPv6, v6)
	}
}

func TestTreeSingleFamilyOrgHasNullOtherFamily(t *testing.T) {
	fc := orgNode(t, grant(domain.LevelOrg, pZ, viewer))("Z").CapacityByFamily
	if fc == nil || fc.IPv4 == nil || fc.IPv6 != nil {
		t.Fatalf("IPv4-only org: capacity_by_family = %+v, want ipv4 set and ipv6 null", fc)
	}
}

func TestTreeCustomRoleWithoutBlocksGetHasNoOrgFigures(t *testing.T) {
	org := orgNode(t, grant(domain.LevelOrg, pA, []string{"ipam.orgs.get"}))("A")
	if org.CapacityByFamily != nil || org.Capacity != nil {
		t.Fatalf("orgs.get without blocks.get: got figures %+v", org.CapacityByFamily)
	}
}

func TestTreeLimitedOrgHasNoFigures(t *testing.T) {
	org := orgNode(t, grant(domain.LevelBlock, pB, viewer))("A")
	if !org.Limited {
		t.Error("org above a block grant must be limited")
	}
	if org.CapacityByFamily != nil {
		t.Fatalf("limited org carries figures: %+v", org.CapacityByFamily)
	}
	if len(org.Children) != 1 || org.Children[0].ID != "B" || org.Children[0].Capacity == nil {
		t.Errorf("block grant: want only block B, with its capacity; got %+v", org.Children)
	}
}

func TestPruneTree(t *testing.T) {
	node := func(level domain.Level, id string, kids ...*domain.TreeNode) *domain.TreeNode {
		return &domain.TreeNode{NodeRef: domain.NodeRef{Kind: level, ID: id}, Children: kids, ChildCount: len(kids)}
	}
	build := func() []*domain.TreeNode {
		return []*domain.TreeNode{
			node(domain.LevelOrg, "o", node(domain.LevelBlock, "b",
				node(domain.LevelStage, "prod", node(domain.LevelSubnetwork, "eu", node(domain.LevelSecondaryRange, "pods")), node(domain.LevelSubnetwork, "us")),
				node(domain.LevelStage, "dev", node(domain.LevelSubnetwork, "dev-eu")))),
			node(domain.LevelOrg, "other"),
		}
	}
	attrs := []*postgres.FilterRow{
		{ID: "o", Level: domain.LevelOrg, Labels: map[string]string{"team": "payments"}},
		{ID: "b", Level: domain.LevelBlock, Parent: "o", Family: 4},
		{ID: "prod", Level: domain.LevelStage, Parent: "b", StageType: "prod", Family: 4},
		{ID: "dev", Level: domain.LevelStage, Parent: "b", StageType: "dev", Family: 4},
		{ID: "eu", Level: domain.LevelSubnetwork, Parent: "prod", Region: "eu", Family: 4},
		{ID: "us", Level: domain.LevelSubnetwork, Parent: "prod", Region: "us", Family: 4},
		{ID: "dev-eu", Level: domain.LevelSubnetwork, Parent: "dev", Region: "eu", Family: 4},
		{ID: "pods", Level: domain.LevelSecondaryRange, Parent: "eu", Family: 4},
		{ID: "other", Level: domain.LevelOrg},
	}
	ids := func(nodes []*domain.TreeNode) (out []string) {
		var walk func([]*domain.TreeNode)
		walk = func(ns []*domain.TreeNode) {
			for _, n := range ns {
				out = append(out, n.ID)
				walk(n.Children)
			}
		}
		walk(nodes)
		return out
	}
	sel, _ := domain.ParseLabelSelector("team=payments")
	for name, tc := range map[string]struct {
		f    domain.ListFilter
		want string
	}{
		"label on the org keeps its subtree":  {domain.ListFilter{Labels: sel}, "o b prod eu pods us dev dev-eu"},
		"region keeps the path and the range": {domain.ListFilter{Region: "eu"}, "o b prod eu pods dev dev-eu"},
		"stage type and region together":      {domain.ListFilter{StageType: "prod", Region: "eu"}, "o b prod eu pods"},
		"nothing matches":                     {domain.ListFilter{Region: "asia"}, ""},
	} {
		got := strings.Join(ids(pruneTree(build(), attrs, tc.f)), " ")
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}
