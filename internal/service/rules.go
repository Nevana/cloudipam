package service

import (
	"context"
	"fmt"
	"net/netip"

	"github.com/Nevana/cloudipam/internal/cidr"
	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

// target describes where a candidate CIDR would live and which rules apply.
type target struct {
	level    domain.Level // level of the candidate node
	parentID string

	// container, when set, must contain the candidate (stage ⊆ block, subnetwork ⊆ stage).
	container    *netip.Prefix
	containerRef domain.Conflict

	// primary, when set, must not overlap the candidate (secondary range vs subnetwork).
	primary    *netip.Prefix
	primaryRef domain.Conflict
}

func blockTarget(org *domain.Org) target {
	return target{level: domain.LevelBlock, parentID: org.ID}
}

func stageTarget(b *domain.Block) target {
	return target{level: domain.LevelStage, parentID: b.ID, container: &b.CIDR,
		containerRef: domain.Conflict{Kind: domain.LevelBlock, ID: b.ID, Name: b.Name, CIDR: b.CIDR.String()}}
}

func subnetworkTarget(s *domain.Stage) target {
	return target{level: domain.LevelSubnetwork, parentID: s.ID, container: &s.CIDR,
		containerRef: domain.Conflict{Kind: domain.LevelStage, ID: s.ID, Name: s.Name, CIDR: s.CIDR.String()}}
}

func secondaryTarget(n *domain.Subnetwork) target {
	return target{level: domain.LevelSecondaryRange, parentID: n.ID, primary: &n.CIDR,
		primaryRef: domain.Conflict{Kind: domain.LevelSubnetwork, ID: n.ID, Name: n.Name, CIDR: n.CIDR.String()}}
}

// childLevel is the level whose nodes must stay consistent when a node of
// level changes its CIDR.
var childLevel = map[domain.Level]domain.Level{
	domain.LevelOrg:        domain.LevelBlock,
	domain.LevelBlock:      domain.LevelStage,
	domain.LevelStage:      domain.LevelSubnetwork,
	domain.LevelSubnetwork: domain.LevelSecondaryRange,
}

// verdict is the outcome of evaluating a candidate CIDR. Violations are
// ordered from most to least fundamental, so the first one decides the code.
type verdict struct {
	canonical  *netip.Prefix
	violations domain.FieldErrors
	conflicts  []domain.Conflict
}

func (v verdict) ok() bool { return len(v.violations) == 0 }

func (v verdict) err() error {
	if v.ok() {
		return nil
	}
	return &domain.Error{
		Code:      v.violations[0].Code,
		Detail:    v.violations[0].Message,
		Fields:    v.violations,
		Conflicts: v.conflicts,
	}
}

// evaluate runs every CIDR rule for a candidate. ignoreID names the node being
// edited: it is excluded from sibling checks, and its own children must still
// fit the new CIDR.
func (s *Service) evaluate(ctx context.Context, r *postgres.Repo, t target, field, raw, ignoreID string) (verdict, error) {
	var v verdict
	p, canonical, err := cidr.Parse(raw)
	if err != nil {
		v.violations.Add(field, domain.CodeCIDRInvalid, "%q is not a valid CIDR: %v", raw, err)
		return v, nil
	}
	v.canonical = &p
	if !canonical {
		v.violations.Add(field, domain.CodeCIDRNotCanonical, "%s has host bits set; did you mean %s?", raw, p)
	}

	if t.container != nil && !cidr.Contains(*t.container, p) {
		c := t.containerRef
		v.violations.Add(field, domain.CodeCIDRNotContained, "%s is outside %s %q (%s)", p, c.Kind, c.Name, c.CIDR)
	}

	siblings, err := r.Overlapping(ctx, t.level, t.parentID, p, ignoreID)
	if err != nil {
		return v, err
	}
	for _, n := range siblings {
		v.conflicts = append(v.conflicts, conflictOf(t.level, n, cidr.Relation(n.CIDR, p)))
	}
	if len(siblings) > 0 {
		v.violations.Add(field, domain.CodeCIDROverlap, "%s overlaps %s %q (%s)%s",
			p, t.level, siblings[0].Name, siblings[0].CIDR, more(len(siblings)))
	}

	if t.primary != nil && t.primary.Overlaps(p) {
		c := t.primaryRef
		c.Relation = cidr.Relation(*t.primary, p)
		v.conflicts = append(v.conflicts, c)
		v.violations.Add(field, domain.CodeCIDROverlap, "%s overlaps the primary CIDR %s of subnetwork %q", p, c.CIDR, c.Name)
	}

	if ignoreID != "" {
		if err := s.checkOwnChildren(ctx, r, t.level, ignoreID, p, field, &v); err != nil {
			return v, err
		}
	}
	return v, nil
}

// checkOwnChildren verifies that a node's children still fit after its CIDR
// changes to p: blocks and stages must still contain their children, and a
// subnetwork must not grow over its own secondary ranges.
func (s *Service) checkOwnChildren(ctx context.Context, r *postgres.Repo, level domain.Level, id string, p netip.Prefix, field string, v *verdict) error {
	cl, ok := childLevel[level]
	if !ok {
		return nil
	}
	kids, err := r.Children(ctx, cl, []string{id})
	if err != nil {
		return err
	}
	var bad []postgres.Node
	for _, k := range kids[id] {
		switch {
		case level == domain.LevelSubnetwork && k.CIDR.Overlaps(p):
			bad = append(bad, k)
			v.conflicts = append(v.conflicts, conflictOf(cl, k, cidr.Relation(k.CIDR, p)))
		case level != domain.LevelSubnetwork && !cidr.Contains(p, k.CIDR):
			bad = append(bad, k)
			v.conflicts = append(v.conflicts, conflictOf(cl, k, "outside"))
		}
	}
	if len(bad) == 0 {
		return nil
	}
	if level == domain.LevelSubnetwork {
		v.violations.Add(field, domain.CodeCIDROverlap, "%s would overlap secondary range %q (%s)%s",
			p, bad[0].Name, bad[0].CIDR, more(len(bad)))
	} else {
		v.violations.Add(field, domain.CodeCIDROrphans, "%s would leave %s %q (%s) outside%s",
			p, cl, bad[0].Name, bad[0].CIDR, more(len(bad)))
	}
	return nil
}

// resolve turns the "exactly one of cidr | prefix_length" input into a
// prefix: explicit CIDRs are evaluated, prefix lengths are auto-allocated.
func (s *Service) resolve(ctx context.Context, r *postgres.Repo, t target, raw string, prefixLen *int) (netip.Prefix, error) {
	switch {
	case raw != "" && prefixLen != nil, raw == "" && prefixLen == nil:
		return netip.Prefix{}, (&domain.FieldErrors{{Field: "cidr", Code: domain.CodeValidation,
			Message: "provide exactly one of cidr or prefix_length"}}).Err()
	case prefixLen != nil:
		return s.allocate(ctx, r, t, *prefixLen)
	}
	return s.resolveExplicit(ctx, r, t, raw, "")
}

// allocate picks the lowest free aligned prefix of length bits in the target's
// container. The caller holds the parent row lock, so concurrent allocations
// under the same parent serialise.
func (s *Service) allocate(ctx context.Context, r *postgres.Repo, t target, bits int) (netip.Prefix, error) {
	free, err := s.freeIn(ctx, r, t.level, t.parentID, *t.container, bits, 1)
	if err != nil {
		return netip.Prefix{}, err
	}
	return free[0], nil
}

func (s *Service) freeIn(ctx context.Context, r *postgres.Repo, level domain.Level, parentID string, parent netip.Prefix, bits, count int) ([]netip.Prefix, error) {
	kids, err := r.Children(ctx, level, []string{parentID})
	if err != nil {
		return nil, err
	}
	used := make([]netip.Prefix, len(kids[parentID]))
	for i, k := range kids[parentID] {
		used[i] = k.CIDR
	}
	free, err := cidr.FreeBlocks(parent, used, bits, count)
	if err != nil {
		return nil, (&domain.FieldErrors{{Field: "prefix_length", Code: domain.CodeValidation, Message: err.Error()}}).Err()
	}
	if len(free) == 0 {
		return nil, domain.Errorf(domain.CodeCapacityExhausted, "no free /%d left in %s", bits, parent)
	}
	return free, nil
}

func conflictOf(kind domain.Level, n postgres.Node, relation string) domain.Conflict {
	return domain.Conflict{Kind: kind, ID: n.ID, Name: n.Name, CIDR: n.CIDR.String(), Relation: relation}
}

func more(n int) string {
	if n <= 1 {
		return ""
	}
	return fmt.Sprintf(" and %d more", n-1)
}
