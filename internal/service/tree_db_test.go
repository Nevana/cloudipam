package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Nevana/cloudipam/internal/domain"
)

// find returns the node with id anywhere in the forest.
func find(nodes []*domain.TreeNode, id string) *domain.TreeNode {
	for _, n := range nodes {
		if n.ID == id {
			return n
		}
		if f := find(n.Children, id); f != nil {
			return f
		}
	}
	return nil
}

func TestTreeChildrenMatchTheFullTree(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	org, blk, stg := tree(t, s)
	prefix := 24
	net, err := s.CreateSubnetwork(ctx, stg.ID, domain.SubnetworkCreate{Name: "web", SubnetType: "internal", PrefixLength: &prefix})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSecondaryRange(ctx, net.ID, domain.SecondaryRangeCreate{Name: "pods", Kind: "pods", CIDR: "100.64.0.0/20"}); err != nil {
		t.Fatal(err)
	}
	// A second org and block that a lazy read must not touch.
	org2, err := s.CreateOrg(ctx, domain.OrgCreate{Name: "other", Hyperscaler: "aws"})
	if err != nil {
		t.Fatal(err)
	}
	blk2, err := s.CreateBlock(ctx, org2.ID, domain.BlockCreate{Name: "main", CIDR: "10.0.0.0/16"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateStage(ctx, blk2.ID, domain.StageCreate{StageType: "prod", CIDR: "10.0.0.0/20"}); err != nil {
		t.Fatal(err)
	}

	full, err := s.Tree(ctx, "", 5, domain.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		kind  domain.Level
		id    string
		depth int
	}{
		{domain.LevelOrg, org.ID, 1}, {domain.LevelOrg, org.ID, 4}, {domain.LevelBlock, blk.ID, 1},
		{domain.LevelBlock, blk.ID, 3}, {domain.LevelStage, stg.ID, 1}, {domain.LevelStage, stg.ID, 2}, {domain.LevelSubnetwork, net.ID, 1},
	} {
		got, err := s.TreeChildren(ctx, c.kind, c.id, c.depth)
		if err != nil {
			t.Fatalf("%s depth %d: %v", c.kind, c.depth, err)
		}
		// The same subtree of the full tree, cut to depth levels below the parent.
		want := json.RawMessage(mustJSON(t, cut(find(full, c.id).Children, c.depth)))
		if g := mustJSON(t, got); g != string(want) {
			t.Errorf("%s depth %d:\n got %s\nwant %s", c.kind, c.depth, g, want)
		}
	}

	rows, err := s.store.Read().TreeData(ctx, domain.NodePath{Org: org.ID, Block: blk.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows.Orgs) != 1 || len(rows.Blocks) != 1 || len(rows.Stages) != 1 || len(rows.Subnetworks) != 1 || len(rows.SecondaryRanges) != 1 {
		t.Errorf("a block's subtree read %d/%d/%d/%d/%d orgs/blocks/stages/subnetworks/ranges, want 1 of each",
			len(rows.Orgs), len(rows.Blocks), len(rows.Stages), len(rows.Subnetworks), len(rows.SecondaryRanges))
	}
	if _, err := s.TreeChildren(ctx, domain.LevelSecondaryRange, net.ID, 1); !domain.IsCode(err, domain.CodeMalformed) {
		t.Errorf("secondary range parent: %v", err)
	}
}

// cut keeps depth levels of nodes.
func cut(nodes []*domain.TreeNode, depth int) []*domain.TreeNode {
	out := make([]*domain.TreeNode, len(nodes))
	for i, n := range nodes {
		c := *n
		if depth <= 1 {
			c.Children = []*domain.TreeNode{}
		} else {
			c.Children = cut(n.Children, depth-1)
		}
		out[i] = &c
	}
	return out
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
