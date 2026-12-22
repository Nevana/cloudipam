package service

import (
	"context"
	"testing"

	"github.com/Nevana/cloudIPAM/internal/domain"
	"github.com/Nevana/cloudIPAM/internal/repository/postgres"
	"github.com/Nevana/cloudIPAM/internal/testdb"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	return New(postgres.New(testdb.New(t)), nil, nil, nil)
}

// tree creates org corp > block 10.0.0.0/16 > stage prod 10.0.0.0/20.
func tree(t *testing.T, s *Service) (*domain.Org, *domain.Block, *domain.Stage) {
	t.Helper()
	ctx := context.Background()
	org, err := s.CreateOrg(ctx, domain.OrgCreate{Name: "corp", DisplayName: "Corp", Hyperscaler: "aws"})
	if err != nil {
		t.Fatal(err)
	}
	blk, err := s.CreateBlock(ctx, org.ID, domain.BlockCreate{Name: "main", CIDR: "10.0.0.0/16"})
	if err != nil {
		t.Fatal(err)
	}
	stg, err := s.CreateStage(ctx, blk.ID, domain.StageCreate{StageType: "prod", CIDR: "10.0.0.0/20"})
	if err != nil {
		t.Fatal(err)
	}
	return org, blk, stg
}

func TestCIDRRulesAreEnforced(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	org, blk, stg := tree(t, s)

	for name, tc := range map[string]struct {
		run  func() error
		code domain.Code
	}{
		"block overlaps a sibling block": {func() error {
			_, err := s.CreateBlock(ctx, org.ID, domain.BlockCreate{Name: "dup", CIDR: "10.0.128.0/17"})
			return err
		}, domain.CodeCIDROverlap},
		"not a CIDR": {func() error {
			_, err := s.CreateBlock(ctx, org.ID, domain.BlockCreate{Name: "x", CIDR: "banana"})
			return err
		}, domain.CodeCIDRInvalid},
		"host bits set": {func() error {
			_, err := s.CreateBlock(ctx, org.ID, domain.BlockCreate{Name: "x", CIDR: "10.1.0.1/16"})
			return err
		}, domain.CodeCIDRNotCanonical},
		"stage outside its block": {func() error {
			_, err := s.CreateStage(ctx, blk.ID, domain.StageCreate{StageType: "dev", CIDR: "192.168.0.0/24"})
			return err
		}, domain.CodeCIDRNotContained},
		"stage overlaps a sibling stage": {func() error {
			_, err := s.CreateStage(ctx, blk.ID, domain.StageCreate{StageType: "dev", CIDR: "10.0.8.0/21"})
			return err
		}, domain.CodeCIDROverlap},
		"subnetwork outside its stage": {func() error {
			_, err := s.CreateSubnetwork(ctx, stg.ID, domain.SubnetworkCreate{SubnetType: "internal", Name: "n", CIDR: "10.0.16.0/24"})
			return err
		}, domain.CodeCIDRNotContained},
		"neither cidr nor prefix_length": {func() error {
			_, err := s.CreateSubnetwork(ctx, stg.ID, domain.SubnetworkCreate{SubnetType: "internal", Name: "n"})
			return err
		}, domain.CodeValidation},
		"both cidr and prefix_length": {func() error {
			n := 24
			_, err := s.CreateSubnetwork(ctx, stg.ID, domain.SubnetworkCreate{SubnetType: "internal", Name: "n", CIDR: "10.0.0.0/24", PrefixLength: &n})
			return err
		}, domain.CodeValidation},
	} {
		if err := tc.run(); !domain.IsCode(err, tc.code) {
			t.Errorf("%s: got %v, want %s", name, err, tc.code)
		}
	}
}

func TestAutoAllocationAndExhaustion(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	_, _, stg := tree(t, s) // stage 10.0.0.0/20 holds sixteen /24

	n := 24
	var got []string
	for i := 0; i < 16; i++ {
		sn, err := s.CreateSubnetwork(ctx, stg.ID, domain.SubnetworkCreate{SubnetType: "internal", Name: "sn" + string(rune('a'+i)), PrefixLength: &n})
		if err != nil {
			t.Fatalf("allocation %d: %v", i, err)
		}
		got = append(got, sn.CIDR.String())
	}
	if got[0] != "10.0.0.0/24" || got[1] != "10.0.1.0/24" || got[15] != "10.0.15.0/24" {
		t.Errorf("allocation must take the lowest free block first, got %v", got)
	}
	if _, err := s.CreateSubnetwork(ctx, stg.ID, domain.SubnetworkCreate{SubnetType: "internal", Name: "full", PrefixLength: &n}); !domain.IsCode(err, domain.CodeCapacityExhausted) {
		t.Errorf("a full stage: got %v, want CAPACITY_EXHAUSTED", err)
	}
	big := 8
	if _, err := s.CreateSubnetwork(ctx, stg.ID, domain.SubnetworkCreate{SubnetType: "internal", Name: "huge", PrefixLength: &big}); err == nil {
		t.Error("a prefix larger than the stage must fail")
	}
}

func TestShrinkingAParentMustNotOrphanChildren(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	_, blk, stg := tree(t, s)
	if _, err := s.CreateSubnetwork(ctx, stg.ID, domain.SubnetworkCreate{SubnetType: "internal", Name: "a", CIDR: "10.0.8.0/24"}); err != nil {
		t.Fatal(err)
	}
	shrink := domain.StageUpdate{CIDR: domain.Optional[string]{Set: true, Value: "10.0.0.0/21"}} // drops 10.0.8.0/24
	if _, err := s.UpdateStage(ctx, stg.ID, 0, shrink); !domain.IsCode(err, domain.CodeCIDROrphans) {
		t.Errorf("shrinking a stage over its subnetwork: %v", err)
	}
	moveBlock := domain.BlockUpdate{CIDR: domain.Optional[string]{Set: true, Value: "10.9.0.0/16"}}
	if _, err := s.UpdateBlock(ctx, blk.ID, 0, moveBlock); !domain.IsCode(err, domain.CodeCIDROrphans) {
		t.Errorf("moving a block away from its stage: %v", err)
	}
}

func TestDeleteNeedsRecursiveAndRevision(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	org, blk, _ := tree(t, s)

	if err := s.DeleteBlock(ctx, blk.ID, 0, false); !domain.IsCode(err, domain.CodeHasChildren) {
		t.Errorf("deleting a block with stages: %v", err)
	}
	if err := s.DeleteBlock(ctx, blk.ID, blk.Revision+5, true); !domain.IsCode(err, domain.CodeRevisionMismatch) {
		t.Errorf("stale revision: %v", err)
	}
	if !blk.DeletionProtection {
		t.Error("a new block follows protect_new_blocks, which defaults to on")
	}
	if err := s.DeleteOrg(ctx, org.ID, 0, true); !domain.IsCode(err, domain.CodeInUse) {
		t.Errorf("recursive delete over a protected block: %v", err)
	}
	off := domain.BlockUpdate{DeletionProtection: domain.Optional[bool]{Set: true}}
	if _, err := s.UpdateBlock(ctx, blk.ID, 0, off); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteOrg(ctx, org.ID, 0, true); err != nil {
		t.Fatalf("recursive delete: %v", err)
	}
	if _, err := s.GetBlock(ctx, blk.ID); !domain.IsCode(err, domain.CodeNotFound) {
		t.Errorf("the block must go with its org: %v", err)
	}
}

func TestIPv4AndIPv6AreNeverMixed(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	org, _, _ := tree(t, s)
	v6, err := s.CreateBlock(ctx, org.ID, domain.BlockCreate{Name: "v6", CIDR: "2001:db8::/32"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateStage(ctx, v6.ID, domain.StageCreate{StageType: "prod", CIDR: "10.0.0.0/20"}); !domain.IsCode(err, domain.CodeCIDRNotContained) {
		t.Errorf("an IPv4 stage in an IPv6 block: %v", err)
	}
}

func TestTrashRestoresDeletedSubtree(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	_, blk, stg := tree(t, s)
	off := domain.BlockUpdate{DeletionProtection: domain.Optional[bool]{Set: true}}
	if _, err := s.UpdateBlock(ctx, blk.ID, 0, off); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBlock(ctx, blk.ID, 0, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetStage(ctx, stg.ID); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatalf("stage must be gone: %v", err)
	}
	list, err := s.ListTrash(ctx)
	if err != nil || len(list) != 1 || list[0].Kind != "block" || list[0].NodeID != blk.ID {
		t.Fatalf("trash: %+v, %v", list, err)
	}
	if _, err := s.RestoreTrash(ctx, list[0].ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := s.GetStage(ctx, stg.ID); err != nil {
		t.Errorf("stage must be back: %v", err)
	}
	if list, _ = s.ListTrash(ctx); len(list) != 0 {
		t.Errorf("restored entry stays in the trash: %+v", list)
	}
	if err := s.PurgeTrash(ctx, "00000000-0000-0000-0000-000000000000"); !domain.IsCode(err, domain.CodeNotFound) {
		t.Errorf("purge of an unknown entry: %v", err)
	}
}
