package service

import (
	"context"
	"maps"
	"math/big"
	"net/netip"
	"time"

	"github.com/Nevana/cloudipam/internal/cidr"
	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

// ─── Tree ───────────────────────────────────────────────────────────────────

// Tree returns the hierarchy as a forest of org nodes, at most depth levels deep.
func (s *Service) Tree(ctx context.Context, orgID string, depth int, f domain.ListFilter) ([]*domain.TreeNode, error) {
	if orgID != "" {
		if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelOrg].Get, domain.LevelOrg, orgID); err != nil {
			return nil, err
		}
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.Read().TreeData(ctx, domain.NodePath{Org: orgID})
	if err != nil {
		return nil, err
	}
	if orgID != "" && len(rows.Orgs) == 0 {
		return nil, domain.NotFound(domain.LevelOrg, orgID)
	}
	nodes := buildTree(rows, depth, vis)
	if f.Empty() {
		return nodes, nil
	}
	attrs, err := s.store.Read().TreeFilterRows(ctx)
	if err != nil {
		return nil, err
	}
	return pruneTree(nodes, attrs, f), nil
}

// pruneTree keeps the nodes that match f. Each filter applies where it has a
// meaning: region to subnetworks, stage_type to stages, family to blocks and
// below, labels to every node, read as the labels of the node merged over those
// of its ancestors. A node and its ancestors must pass the filters that apply to
// them. It stays when every filter has applied on its path (it and what lies
// below it match), or when something below it stays.
func pruneTree(nodes []*domain.TreeNode, attrs []*postgres.FilterRow, f domain.ListFilter) []*domain.TreeNode {
	byID := make(map[string]*postgres.FilterRow, len(attrs))
	for _, a := range attrs {
		byID[a.ID] = a
	}
	const (
		fLabel = 1 << iota
		fRegion
		fStageType
		fFamily
	)
	active := 0
	if len(f.Labels.Equals)+len(f.Labels.Exists)+len(f.Labels.Not) > 0 {
		active |= fLabel
	}
	if f.Region != "" {
		active |= fRegion
	}
	if f.StageType != "" {
		active |= fStageType
	}
	if f.Family != 0 {
		active |= fFamily
	}
	applied := func(l domain.Level) int {
		m := active & fLabel
		switch l {
		case domain.LevelSubnetwork:
			m |= active & (fRegion | fFamily)
		case domain.LevelStage:
			m |= active & (fStageType | fFamily)
		case domain.LevelBlock, domain.LevelSecondaryRange:
			m |= active & fFamily
		}
		return m
	}
	var walk func(n *domain.TreeNode, inherited map[string]string, sat int) bool
	walk = func(n *domain.TreeNode, inherited map[string]string, sat int) bool {
		a := byID[n.ID]
		if a == nil {
			return false
		}
		labels := maps.Clone(inherited)
		if labels == nil {
			labels = map[string]string{}
		}
		maps.Copy(labels, a.Labels)
		pass := f.Labels.Matches(labels) &&
			(f.Region == "" || a.Level != domain.LevelSubnetwork || a.Region == f.Region) &&
			(f.StageType == "" || a.Level != domain.LevelStage || a.StageType == f.StageType) &&
			(f.Family == 0 || a.Level == domain.LevelOrg || a.Family == f.Family)
		if !pass {
			return false
		}
		sat |= applied(a.Level)
		kept := n.Children[:0]
		for _, c := range n.Children {
			if walk(c, labels, sat) {
				kept = append(kept, c)
			}
		}
		n.Children = kept
		n.ChildCount = len(kept)
		return sat == active || len(kept) > 0
	}
	out := nodes[:0]
	for _, n := range nodes {
		if walk(n, nil, 0) {
			out = append(out, n)
		}
	}
	return out
}

// treeLevel numbers the levels that can have children, as buildTree's depth counts them.
var treeLevel = map[domain.Level]int{domain.LevelOrg: 1, domain.LevelBlock: 2, domain.LevelStage: 3, domain.LevelSubnetwork: 4}

// TreeChildren returns the children of one node, depth levels deep, reading only
// that node's subtree. Visibility and limited nodes work as in Tree.
func (s *Service) TreeChildren(ctx context.Context, kind domain.Level, id string, depth int) ([]*domain.TreeNode, error) {
	level, ok := treeLevel[kind]
	if !ok {
		return nil, &domain.Error{Code: domain.CodeMalformed, Detail: "parent must be an org, block, stage or subnetwork"}
	}
	path, err := s.store.Read().PathOf(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	if !vis.CanSee(kind, path) {
		return nil, domain.Errorf(domain.CodePermissionDenied, "you cannot see this node")
	}
	rows, err := s.store.Read().TreeData(ctx, path)
	if err != nil {
		return nil, err
	}
	nodes := buildTree(rows, min(level+depth, 5), vis)
	for _, want := range []string{path.Org, path.Block, path.Stage, path.Subnetwork}[:level] {
		var next *domain.TreeNode
		for _, n := range nodes {
			if n.ID == want {
				next = n
			}
		}
		if next == nil {
			return []*domain.TreeNode{}, nil
		}
		if want == id {
			return next.Children, nil
		}
		nodes = next.Children
	}
	return []*domain.TreeNode{}, nil
}

// buildTree assembles the forest, keeping only nodes the caller may see.
// Nodes visible only as ancestors of a grant are marked limited and carry no
// capacity, which would reveal allocations the caller cannot see.
func buildTree(t *postgres.TreeRows, depth int, vis Visibility) []*domain.TreeNode {
	blocks, stages := groupRows(t.Blocks), groupRows(t.Stages)
	subnets, secondaries := groupRows(t.Subnetworks), groupRows(t.SecondaryRanges)
	visible := func(level domain.Level, rows []postgres.TreeRow, path func(postgres.TreeRow) domain.NodePath) []postgres.TreeRow {
		return filterVisible(vis, level, rows, path)
	}

	out := []*domain.TreeNode{}
	for _, o := range t.Orgs {
		oPath := domain.NodePath{Org: o.ID}
		if !vis.CanSee(domain.LevelOrg, oPath) {
			continue
		}
		oBlocks := visible(domain.LevelBlock, blocks[o.ID], func(r postgres.TreeRow) domain.NodePath {
			return domain.NodePath{Org: o.ID, Block: r.ID}
		})
		org := newTreeNode(domain.LevelOrg, o, len(oBlocks))
		org.Limited = vis.Limited(domain.LevelOrg, oPath)
		totals := map[string][2]*big.Int{}
		for _, b := range oBlocks {
			bPath := domain.NodePath{Org: o.ID, Block: b.ID}
			fam := domain.FamilyOf(b.CIDR)
			t, ok := totals[fam]
			if !ok {
				t = [2]*big.Int{new(big.Int), new(big.Int)}
				totals[fam] = t
			}
			t[0].Add(t[0], cidr.Size(b.CIDR))
			t[1].Add(t[1], cidr.SumSizes(rowPrefixes(stages[b.ID])))
			if depth < 2 {
				continue
			}
			bStages := visible(domain.LevelStage, stages[b.ID], func(r postgres.TreeRow) domain.NodePath {
				return domain.NodePath{Org: o.ID, Block: b.ID, Stage: r.ID}
			})
			block := newTreeNode(domain.LevelBlock, b, len(bStages))
			if block.Limited = vis.Limited(domain.LevelBlock, bPath); showsCapacity(vis, domain.LevelBlock, bPath) {
				c := domain.NewCapacity(b.CIDR, rowPrefixes(stages[b.ID]))
				block.Capacity = &c
			}
			org.Children = append(org.Children, block)
			if depth < 3 {
				continue
			}
			for _, st := range bStages {
				sPath := domain.NodePath{Org: o.ID, Block: b.ID, Stage: st.ID}
				sSubnets := visible(domain.LevelSubnetwork, subnets[st.ID], func(r postgres.TreeRow) domain.NodePath {
					return domain.NodePath{Org: o.ID, Block: b.ID, Stage: st.ID, Subnetwork: r.ID}
				})
				stage := newTreeNode(domain.LevelStage, st, len(sSubnets))
				if stage.Limited = vis.Limited(domain.LevelStage, sPath); showsCapacity(vis, domain.LevelStage, sPath) {
					c := domain.NewCapacity(st.CIDR, rowPrefixes(subnets[st.ID]))
					stage.Capacity = &c
				}
				block.Children = append(block.Children, stage)
				if depth < 4 {
					continue
				}
				for _, n := range sSubnets {
					nPath := domain.NodePath{Org: o.ID, Block: b.ID, Stage: st.ID, Subnetwork: n.ID}
					nSecondaries := visible(domain.LevelSecondaryRange, secondaries[n.ID], func(postgres.TreeRow) domain.NodePath { return nPath })
					subnet := newTreeNode(domain.LevelSubnetwork, n, len(nSecondaries))
					subnet.Limited = vis.Limited(domain.LevelSubnetwork, nPath)
					stage.Children = append(stage.Children, subnet)
					if depth < 5 {
						continue
					}
					for _, x := range nSecondaries {
						subnet.Children = append(subnet.Children, newTreeNode(domain.LevelSecondaryRange, x, 0))
					}
				}
			}
		}
		if showsCapacity(vis, domain.LevelOrg, oPath) {
			fc := &domain.FamilyCapacity{}
			for fam, t := range totals {
				c := domain.CapacityForFamily(fam, t[0], t[1])
				if fam == "ipv4" {
					fc.IPv4 = &c
				} else {
					fc.IPv6 = &c
				}
			}
			org.CapacityByFamily = fc
		}
		out = append(out, org)
	}
	return out
}

func newTreeNode(level domain.Level, row postgres.TreeRow, childCount int) *domain.TreeNode {
	n := &domain.TreeNode{
		NodeRef:    domain.NodeRef{Kind: level, ID: row.ID, Name: row.Name},
		ChildCount: childCount,
		Children:   []*domain.TreeNode{},
	}
	if row.CIDR.IsValid() {
		c := row.CIDR.String()
		n.CIDR = &c
	}
	if row.Tag != "" {
		tag := row.Tag
		n.Tag = &tag
	}
	return n
}

func groupRows(rows []postgres.TreeRow) map[string][]postgres.TreeRow {
	out := make(map[string][]postgres.TreeRow)
	for _, r := range rows {
		out[r.Parent] = append(out[r.Parent], r)
	}
	return out
}

func rowPrefixes(rows []postgres.TreeRow) []netip.Prefix {
	out := make([]netip.Prefix, len(rows))
	for i, r := range rows {
		out[i] = r.CIDR
	}
	return out
}

// ─── Lookup ─────────────────────────────────────────────────────────────────

func (s *Service) Lookup(ctx context.Context, q string) (*domain.LookupResult, error) {
	p, err := cidr.ParseQuery(q)
	if err != nil {
		return nil, &domain.Error{Code: domain.CodeCIDRInvalid, Detail: "q must be an IP address or CIDR",
			Fields: []domain.FieldError{{Field: "q", Code: domain.CodeCIDRInvalid, Message: err.Error()}}}
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	matches, err := s.store.Read().Lookup(ctx, p)
	if err != nil {
		return nil, err
	}
	kept := matches[:0]
	for _, m := range matches {
		if canSeeMatch(vis, m) {
			kept = append(kept, m)
		}
	}
	return &domain.LookupResult{Query: p.String(), Matches: kept}, nil
}

// canSeeMatch reports whether the caller may see the last node of a match.
func canSeeMatch(vis Visibility, m domain.LookupMatch) bool {
	var path domain.NodePath
	for _, n := range m.Path {
		switch n.Kind {
		case domain.LevelOrg:
			path.Org = n.ID
		case domain.LevelBlock:
			path.Block = n.ID
		case domain.LevelStage:
			path.Stage = n.ID
		case domain.LevelSubnetwork:
			path.Subnetwork = n.ID
		}
	}
	return vis.CanSee(m.Path[len(m.Path)-1].Kind, path)
}

// Search finds nodes on every level by a part of their name or the start of
// their CIDR, as far as the caller can see them.
func (s *Service) Search(ctx context.Context, q string, limit int) (*domain.SearchResult, error) {
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	res := &domain.SearchResult{Query: q, Matches: []domain.LookupMatch{}}
	err = s.store.Read().Search(ctx, q, func(m domain.LookupMatch) bool {
		if !canSeeMatch(vis, m) {
			return true
		}
		if len(res.Matches) == limit {
			res.Truncated = true
			return false
		}
		res.Matches = append(res.Matches, m)
		return true
	})
	return res, err
}

// ─── Next available ─────────────────────────────────────────────────────────

// NextAvailable suggests free prefixes inside a block (for stages) or a stage
// (for subnetworks).
func (s *Service) NextAvailable(ctx context.Context, level domain.Level, id string, bits, count int) (*domain.NextAvailable, error) {
	if get, ok := domain.PermsFor[level]; ok {
		if err := s.authz.Require(ctx, get.Get, level, id); err != nil {
			return nil, err
		}
	}
	r := s.store.Read()
	var parent netip.Prefix
	var ref domain.NodeRef
	switch level {
	case domain.LevelBlock:
		b, err := r.GetBlock(ctx, id)
		if err != nil {
			return nil, err
		}
		parent, ref = b.CIDR, domain.NodeRef{Kind: level, ID: b.ID, Name: b.Name}
	case domain.LevelStage:
		st, err := r.GetStage(ctx, id)
		if err != nil {
			return nil, err
		}
		parent, ref = st.CIDR, domain.NodeRef{Kind: level, ID: st.ID, Name: st.Name}
	default:
		return nil, domain.Errorf(domain.CodeValidation, "next-available is only defined for blocks and stages")
	}
	c := parent.String()
	ref.CIDR = &c
	free, err := s.freeIn(ctx, r, childLevel[level], id, parent, bits, count)
	if err != nil {
		return nil, err
	}
	return &domain.NextAvailable{Parent: ref, PrefixLength: bits, Candidates: free}, nil
}

// CapacityHistory returns the daily capacity of a block or stage with its
// forecast. Like the capacity figures it is for callers who may read the
// node and everything it sums over; limited nodes have none.
func (s *Service) CapacityHistory(ctx context.Context, level domain.Level, id string, from, to *time.Time) (*domain.CapacityHistory, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[level].Get, level, id); err != nil {
		return nil, err
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	path, err := s.authz.PathOf(ctx, level, id)
	if err != nil {
		return nil, err
	}
	if !showsCapacity(vis, level, path) {
		return nil, domain.Errorf(domain.CodePermissionDenied, "no capacity history for a node you can only see as an ancestor of a grant")
	}
	return s.store.Read().CapacityHistory(ctx, id, from, to)
}

// ─── Validate ───────────────────────────────────────────────────────────────

// ValidateCIDR is the dry run behind POST /v1/validate/cidr. It always
// returns a verdict for well-formed requests; only a missing parent errors.
func (s *Service) ValidateCIDR(ctx context.Context, req domain.ValidateCIDRRequest) (*domain.ValidateCIDRResult, error) {
	var f domain.FieldErrors
	if !domain.IsUUID(req.Parent.ID) {
		f.Add("parent.id", domain.CodeValidation, "must be a UUID")
	}
	if req.IgnoreID != "" && !domain.IsUUID(req.IgnoreID) {
		f.Add("ignore_id", domain.CodeValidation, "must be a UUID")
	}
	if err := f.Err(); err != nil {
		return nil, err
	}

	if get, ok := domain.PermsFor[req.Parent.Kind]; ok {
		if err := s.authz.Require(ctx, get.Get, req.Parent.Kind, req.Parent.ID); err != nil {
			return nil, err
		}
	}
	r := s.store.Read()
	var t target
	switch req.Parent.Kind {
	case domain.LevelOrg:
		org, err := r.GetOrg(ctx, req.Parent.ID)
		if err != nil {
			return nil, err
		}
		t = blockTarget(org)
	case domain.LevelBlock:
		b, err := r.GetBlock(ctx, req.Parent.ID)
		if err != nil {
			return nil, err
		}
		t = stageTarget(b)
	case domain.LevelStage:
		st, err := r.GetStage(ctx, req.Parent.ID)
		if err != nil {
			return nil, err
		}
		t = subnetworkTarget(st)
	case domain.LevelSubnetwork:
		n, err := r.GetSubnetwork(ctx, req.Parent.ID)
		if err != nil {
			return nil, err
		}
		t = secondaryTarget(n)
	default:
		return nil, (&domain.FieldErrors{{Field: "parent.kind", Code: domain.CodeValidation,
			Message: "must be one of org, block, stage, subnetwork"}}).Err()
	}

	v, err := s.evaluate(ctx, r, t, "cidr", req.CIDR, req.IgnoreID)
	if err != nil {
		return nil, err
	}
	res := &domain.ValidateCIDRResult{
		Valid:         v.ok(),
		CanonicalCIDR: v.canonical,
		Violations:    v.violations,
		Conflicts:     v.conflicts,
	}
	if res.Violations == nil {
		res.Violations = []domain.FieldError{}
	}
	if res.Conflicts == nil {
		res.Conflicts = []domain.Conflict{}
	}
	if v.canonical != nil {
		total := cidr.Size(*v.canonical).String()
		res.TotalAddresses = &total
	}
	return res, nil
}
