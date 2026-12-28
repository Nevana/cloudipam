package service

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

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

// targetBelow describes a new or moved child of a node: a block of an org, a
// stage of a block, a subnetwork of a stage or a secondary range of a subnetwork.
func targetBelow(ctx context.Context, r *postgres.Repo, parent domain.Level, id string) (target, error) {
	n, err := r.NodeByID(ctx, parent, id)
	if err != nil {
		return target{}, err
	}
	t := target{level: childLevel[parent], parentID: id}
	ref := domain.Conflict{Kind: parent, ID: id, Name: n.Name, CIDR: n.CIDR.String()}
	switch parent {
	case domain.LevelBlock, domain.LevelStage:
		t.container, t.containerRef = &n.CIDR, ref
	case domain.LevelSubnetwork:
		t.primary, t.primaryRef = &n.CIDR, ref
	}
	return t, nil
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
	warnings   domain.FieldErrors // the write goes through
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

	if err := s.checkBlock(ctx, r, t, field, p, ignoreID, &v); err != nil {
		return v, err
	}
	if err := s.checkReleased(ctx, r, t, field, p, &v); err != nil {
		return v, err
	}
	if ignoreID != "" {
		if err := s.checkOwnChildren(ctx, r, t.level, ignoreID, p, field, &v); err != nil {
			return v, err
		}
	}
	return v, nil
}

// checkBlock compares a secondary range with the other subnetworks of its
// block and their secondary ranges, and a subnetwork with the latter. The
// setting secondary_range_overlap makes an overlap a violation or a warning.
// Networks the caller may not see count but are not named.
func (s *Service) checkBlock(ctx context.Context, r *postgres.Repo, t target, field string, p netip.Prefix, ignoreID string, v *verdict) error {
	stageID, netID := t.parentID, ignoreID
	switch t.level {
	case domain.LevelSubnetwork:
	case domain.LevelSecondaryRange:
		var err error
		if stageID, err = r.StageOf(ctx, t.parentID); err != nil {
			return err
		}
		netID = t.parentID
	default:
		return nil
	}
	nodes, err := r.OverlapsInBlock(ctx, stageID, netID, p, t.level == domain.LevelSecondaryRange)
	if err != nil || len(nodes) == 0 {
		return err
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return err
	}
	msg := fmt.Sprintf("%s overlaps a network of this block that you may not see", p)
	seen := 0
	for _, n := range nodes {
		if !vis.CanSee(n.Level, n.Path) {
			continue
		}
		if seen++; seen == 1 {
			msg = fmt.Sprintf("%s overlaps %s %q (%s) of the same block", p, strings.ReplaceAll(string(n.Level), "_", " "), n.Name, n.CIDR)
		}
		v.conflicts = append(v.conflicts, domain.Conflict{Kind: n.Level, ID: n.ID, Name: n.Name, CIDR: n.CIDR.String(), Relation: cidr.Relation(n.CIDR, p)})
	}
	msg += more(seen)

	reject, err := r.RejectsSecondaryOverlap(ctx)
	if err != nil {
		return err
	}
	if reject && ignoreID != "" { // an overlap from before the setting stays while the CIDR does
		cur, err := r.NodeByID(ctx, t.level, ignoreID)
		if err != nil {
			return err
		}
		reject = cur.CIDR != p
	}
	if reject {
		v.violations.Add(field, domain.CodeCIDROverlap, "%s", msg)
	} else {
		v.warnings.Add(field, domain.CodeCIDROverlap, "%s", msg)
	}
	return nil
}

// checkReleased warns about a subnetwork on a range that waits out
// reuse_delay_days.
func (s *Service) checkReleased(ctx context.Context, r *postgres.Repo, t target, field string, p netip.Prefix, v *verdict) error {
	if t.level != domain.LevelSubnetwork {
		return nil
	}
	released, err := r.ReleasedRanges(ctx, []string{t.parentID})
	if err != nil {
		return err
	}
	var hit *domain.WaitingRange
	for _, w := range released[t.parentID] {
		if w.CIDR.Overlaps(p) && (hit == nil || w.Until.After(hit.Until)) {
			hit = &w
		}
	}
	if hit != nil {
		v.warnings.Add(field, domain.CodeCIDRRecentlyUsed, "%s was in use until recently: auto-allocation leaves %s alone until %s", p, hit.CIDR, day(hit.Until))
	}
	return nil
}

func day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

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
	if level == domain.LevelSubnetwork {
		taken, err := s.takenBySecondaries(ctx, r, parentID, parent)
		if err != nil {
			return nil, err
		}
		used = append(used, taken...)
	}
	var waiting []domain.WaitingRange
	if level == domain.LevelSubnetwork {
		released, err := r.ReleasedRanges(ctx, []string{parentID})
		if err != nil {
			return nil, err
		}
		waiting = domain.FreeWaiting(parent, used, released[parentID])
	}
	free, err := cidr.FreeBlocks(parent, append(slices.Clone(used), domain.WaitingPrefixes(waiting)...), bits, count)
	if err != nil {
		return nil, (&domain.FieldErrors{{Field: "prefix_length", Code: domain.CodeValidation, Message: err.Error()}}).Err()
	}
	if len(free) == 0 {
		if until, ok := fitsAgain(parent, used, waiting, bits); ok {
			return nil, domain.Errorf(domain.CodeCapacityExhausted,
				"no free /%d left in %s: %s addresses of deleted subnetworks wait before they are reused (reuse_delay_days). A /%d is free again on %s; to use one now, give its cidr",
				bits, parent, domain.NewWaiting(waiting).Addresses, bits, day(until))
		}
		return nil, domain.Errorf(domain.CodeCapacityExhausted, "no free /%d left in %s", bits, parent)
	}
	return free, nil
}

// fitsAgain returns when a /bits fits into parent again because enough waiting
// ranges are over. ok is false when even all of them do not make room.
func fitsAgain(parent netip.Prefix, used []netip.Prefix, waiting []domain.WaitingRange, bits int) (until time.Time, ok bool) {
	waiting = slices.Clone(waiting)
	slices.SortFunc(waiting, func(a, b domain.WaitingRange) int { return a.Until.Compare(b.Until) })
	n := sort.Search(len(waiting), func(i int) bool { // the first i+1 are over
		free, err := cidr.FreeBlocks(parent, append(slices.Clone(used), domain.WaitingPrefixes(waiting[i+1:])...), bits, 1)
		return err == nil && len(free) > 0
	})
	if n == len(waiting) {
		return time.Time{}, false
	}
	return waiting[n].Until, true
}

// takenBySecondaries returns the parts of a stage that secondary ranges of the
// block use, when secondary_range_overlap refuses subnetworks there.
func (s *Service) takenBySecondaries(ctx context.Context, r *postgres.Repo, stageID string, stage netip.Prefix) ([]netip.Prefix, error) {
	if reject, err := r.RejectsSecondaryOverlap(ctx); err != nil || !reject {
		return nil, err
	}
	nodes, err := r.OverlapsInBlock(ctx, stageID, "", stage, false)
	if err != nil {
		return nil, err
	}
	out := make([]netip.Prefix, len(nodes))
	for i, n := range nodes {
		out[i] = cidr.Clip(n.CIDR, stage)
	}
	return out, nil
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
