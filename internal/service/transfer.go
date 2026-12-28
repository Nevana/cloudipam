package service

import (
	"context"
	"errors"
	"maps"
	"net/netip"
	"slices"
	"sort"
	"strings"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
	"github.com/Nevana/cloudipam/internal/reqctx"
	"github.com/Nevana/cloudipam/internal/transfer"
)

// ─── Import ─────────────────────────────────────────────────────────────────

// errRollback ends the import transaction without committing it.
var errRollback = errors.New("import rolled back")

// Import applies the items of a file in one transaction: either every item
// succeeds and the transaction commits, or nothing is written. A dry run
// does the same work and always rolls back, so its report (including the
// CIDRs that prefix_length would allocate) is exactly what an import does.
//
// Each item runs in a savepoint, so one failure does not stop the others
// from being checked, and the report lists every problem at once. Existing
// resources are matched by path and skipped unless opt.Update is set;
// nothing is ever deleted. Bindings only add members.
func (s *Service) Import(ctx context.Context, format string, items []transfer.Item, opt domain.ImportOptions) (*domain.ImportResult, error) {
	return s.importItems(ctx, format, items, opt, func() {}, nil)
}

// importItems calls onItem after each item, and commit (unless it is nil) in
// the import's transaction right before it commits.
func (s *Service) importItems(ctx context.Context, format string, items []transfer.Item, opt domain.ImportOptions,
	onItem func(), commit func(*postgres.Repo, *domain.ImportResult) error) (*domain.ImportResult, error) {
	if _, err := s.authz.Visibility(ctx); err != nil {
		return nil, err
	}
	res := &domain.ImportResult{DryRun: opt.DryRun, Format: format, RequestID: reqctx.RequestID(ctx),
		Summary: map[domain.ImportAction]int{}, Items: make([]domain.ImportItem, len(items))}
	// Parents before children, bindings after every node, file order otherwise.
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	rank := func(it transfer.Item) int {
		if it.Level == transfer.LevelBinding {
			return 9
		}
		return len(it.Path)
	}
	sort.SliceStable(order, func(a, b int) bool { return rank(items[order[a]]) < rank(items[order[b]]) })

	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		run := &importRun{s: s, r: r, opt: opt, nodes: map[string]*importNode{}, seen: map[string]int{}, failed: map[string]int{}}
		for _, i := range order {
			out, err := run.item(ctx, items[i])
			if err != nil {
				return err
			}
			res.Items[i] = out
			onItem()
		}
		for _, it := range res.Items {
			res.Summary[it.Action]++
		}
		if opt.DryRun || res.Summary[domain.ImportError] > 0 {
			return errRollback
		}
		res.Applied = true
		if commit != nil {
			return commit(r, res)
		}
		return nil
	})
	if err != nil && !errors.Is(err, errRollback) {
		return nil, err
	}
	if res.Applied {
		for _, it := range res.Items {
			if it.Kind != transfer.LevelBinding && (it.Action == domain.ImportCreate || it.Action == domain.ImportUpdate) {
				s.obs.AllocationOp(it.Kind, string(it.Action))
			}
		}
	}
	return res, nil
}

type importNode struct {
	level   domain.Level
	id      string
	path    domain.NodePath
	visible bool
}

type importRun struct {
	s      *Service
	r      *postgres.Repo
	opt    domain.ImportOptions
	nodes  map[string]*importNode // by path; nil means "does not exist"
	seen   map[string]int         // path → line of the item that named it
	failed map[string]int         // path → line of an item that could not create it
	roles  map[string]bool
}

// resolve finds the node at a path, from this import or the database.
func (run *importRun) resolve(ctx context.Context, names []string) (*importNode, error) {
	key := transfer.PathString(names)
	if n, ok := run.nodes[key]; ok {
		return n, nil
	}
	parentID := ""
	if len(names) > 1 {
		p, err := run.resolve(ctx, names[:len(names)-1])
		if err != nil || p == nil {
			return nil, err
		}
		parentID = p.id
	}
	level := transfer.LevelAt[len(names)]
	id, err := run.r.ChildByName(ctx, level, parentID, names[len(names)-1])
	if err != nil || id == "" {
		run.nodes[key] = nil
		return nil, err
	}
	path, err := run.r.PathOf(ctx, level, id)
	if err != nil {
		return nil, err
	}
	n := &importNode{level: level, id: id, path: path,
		visible: run.s.authz.RequirePath(ctx, domain.PermsFor[level].Get, level, path) == nil}
	run.nodes[key] = n
	return n, nil
}

// item imports one resource or binding. Errors of the item are reported in
// it; only infrastructure errors abort the whole import.
func (run *importRun) item(ctx context.Context, it transfer.Item) (domain.ImportItem, error) {
	out := domain.ImportItem{Line: it.Line, Kind: it.Level, Path: transfer.PathString(it.Path)}
	key := out.Path
	fail := func(err error) (domain.ImportItem, error) {
		e, ok := domain.AsError(err)
		if !ok || e.Code == domain.CodeInternal || e.Code == domain.CodeUnavailable {
			return out, err
		}
		if it.Level != transfer.LevelBinding && run.nodes[key] == nil {
			run.failed[key] = it.Line
		}
		out.Action = domain.ImportError
		out.Error = &domain.ImportFault{Code: e.Code, Detail: e.Detail, Errors: e.Fields, Conflicts: e.Conflicts}
		return out, nil
	}
	if it.Level == transfer.LevelBinding {
		return run.binding(ctx, it, out, fail)
	}
	if line, dup := run.seen[key]; dup {
		return fail(domain.Errorf(domain.CodeDuplicate, "%s is already on line %d", key, line))
	}
	run.seen[key] = it.Line

	parentLevel, parentPath, parentID := domain.LevelRoot, domain.NodePath{}, ""
	if len(it.Path) > 1 {
		names := it.Path[:len(it.Path)-1]
		pkey := transfer.PathString(names)
		if line, failed := run.failed[pkey]; failed {
			return fail(domain.Errorf(domain.CodeReferenceInvalid, "not attempted: its parent on line %d failed", line))
		}
		p, err := run.resolve(ctx, names)
		if err != nil {
			return fail(err)
		}
		if p == nil || !p.visible {
			return fail(domain.Errorf(domain.CodeNotFound, "parent %s does not exist (or you cannot see it); add it to the file", pkey))
		}
		parentLevel, parentPath, parentID = p.level, p.path, p.id
	}

	n, err := run.resolve(ctx, it.Path)
	if err != nil {
		return fail(err)
	}
	if n != nil {
		if !n.visible {
			return fail(run.s.authz.RequirePath(ctx, domain.PermsFor[it.Level].Get, it.Level, n.path))
		}
		out.ID = n.id
		return run.existing(ctx, it, n, out, fail)
	}

	if err := run.s.authz.RequirePath(ctx, domain.PermsFor[it.Level].Create, parentLevel, parentPath); err != nil {
		return fail(err)
	}
	var id, cidr string
	if err := run.r.Savepoint(ctx, func(sp *postgres.Repo) (err error) {
		id, cidr, err = run.create(ctx, sp, it, parentID)
		return err
	}); err != nil {
		return fail(err)
	}
	run.nodes[key] = &importNode{level: it.Level, id: id, path: withNode(parentPath, it.Level, id), visible: true}
	out.Action, out.ID, out.CIDR = domain.ImportCreate, id, cidr
	return out, nil
}

// withNode extends a parent's path by a child node.
func withNode(p domain.NodePath, level domain.Level, id string) domain.NodePath {
	switch level {
	case domain.LevelOrg:
		p.Org = id
	case domain.LevelBlock:
		p.Block = id
	case domain.LevelStage:
		p.Stage = id
	case domain.LevelSubnetwork:
		p.Subnetwork = id
	}
	return p
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (run *importRun) create(ctx context.Context, r *postgres.Repo, it transfer.Item, parentID string) (id, cidr string, err error) {
	s := run.s
	switch it.Level {
	case domain.LevelOrg:
		o, err := s.createOrg(ctx, r, domain.OrgCreate{Name: it.Name(), DisplayName: deref(it.DisplayName),
			Hyperscaler: deref(it.Hyperscaler), Description: deref(it.Description), Labels: it.Labels,
			DeletionProtection: it.DeletionProtection != nil && *it.DeletionProtection})
		if err != nil {
			return "", "", err
		}
		return o.ID, "", nil
	case domain.LevelBlock:
		b, err := s.createBlock(ctx, r, parentID, domain.BlockCreate{Name: it.Name(), CIDR: deref(it.CIDR),
			Description: deref(it.Description), Labels: it.Labels, DeletionProtection: it.DeletionProtection})
		if err != nil {
			return "", "", err
		}
		return b.ID, b.CIDR.String(), nil
	case domain.LevelStage:
		typ := it.Name()
		if it.Type != nil {
			typ = *it.Type
		}
		st, err := s.createStage(ctx, r, parentID, domain.StageCreate{Name: it.Name(), StageType: typ, CIDR: deref(it.CIDR),
			PrefixLength: it.PrefixLength, Description: deref(it.Description), Labels: it.Labels,
			DeletionProtection: it.DeletionProtection != nil && *it.DeletionProtection})
		if err != nil {
			return "", "", err
		}
		return st.ID, st.CIDR.String(), nil
	case domain.LevelSubnetwork:
		n, err := s.createSubnetwork(ctx, r, parentID, domain.SubnetworkCreate{Name: it.Name(), SubnetType: deref(it.Type),
			CIDR: deref(it.CIDR), PrefixLength: it.PrefixLength, Region: it.Region, CloudRef: it.CloudRef,
			Description: deref(it.Description), Labels: it.Labels})
		if err != nil {
			return "", "", err
		}
		return n.ID, n.CIDR.String(), nil
	default:
		x, err := s.createSecondaryRange(ctx, r, parentID, domain.SecondaryRangeCreate{Name: it.Name(), Kind: deref(it.Type),
			CIDR: deref(it.CIDR), Description: deref(it.Description), Labels: it.Labels})
		if err != nil {
			return "", "", err
		}
		return x.ID, x.CIDR.String(), nil
	}
}

// existing compares an existing node with the file and, with opt.Update,
// writes the fields that differ. Fields the file leaves out are kept.
func (run *importRun) existing(ctx context.Context, it transfer.Item, n *importNode, out domain.ImportItem,
	fail func(error) (domain.ImportItem, error)) (domain.ImportItem, error) {
	s, r := run.s, run.r
	var d diff
	var apply func(*postgres.Repo) (string, error)
	switch it.Level {
	case domain.LevelOrg:
		cur, err := r.GetOrg(ctx, n.id)
		if err != nil {
			return fail(err)
		}
		var in domain.OrgUpdate
		d.str("display_name", it.DisplayName, cur.DisplayName, &in.DisplayName)
		d.str("hyperscaler", it.Hyperscaler, cur.Hyperscaler, &in.Hyperscaler)
		d.str("description", it.Description, cur.Description, &in.Description)
		d.labels(it.Labels, cur.Labels, &in.Labels)
		d.protection(it.DeletionProtection, cur.DeletionProtection, &in.DeletionProtection)
		apply = func(sp *postgres.Repo) (string, error) {
			_, err := s.updateOrg(ctx, sp, n.id, 0, in)
			return "", err
		}
	case domain.LevelBlock:
		cur, err := r.GetBlock(ctx, n.id)
		if err != nil {
			return fail(err)
		}
		var in domain.BlockUpdate
		out.CIDR = cur.CIDR.String()
		d.cidr(it.CIDR, cur.CIDR, &in.CIDR)
		d.str("description", it.Description, cur.Description, &in.Description)
		d.labels(it.Labels, cur.Labels, &in.Labels)
		d.protection(it.DeletionProtection, cur.DeletionProtection, &in.DeletionProtection)
		apply = func(sp *postgres.Repo) (string, error) {
			b, err := s.updateBlock(ctx, sp, n.id, 0, in)
			if err != nil {
				return "", err
			}
			return b.CIDR.String(), nil
		}
	case domain.LevelStage:
		cur, err := r.GetStage(ctx, n.id)
		if err != nil {
			return fail(err)
		}
		var in domain.StageUpdate
		out.CIDR = cur.CIDR.String()
		d.str("stage_type", it.Type, cur.StageType, &in.StageType)
		d.cidr(it.CIDR, cur.CIDR, &in.CIDR)
		d.str("description", it.Description, cur.Description, &in.Description)
		d.labels(it.Labels, cur.Labels, &in.Labels)
		d.protection(it.DeletionProtection, cur.DeletionProtection, &in.DeletionProtection)
		apply = func(sp *postgres.Repo) (string, error) {
			st, err := s.updateStage(ctx, sp, n.id, 0, in)
			if err != nil {
				return "", err
			}
			return st.CIDR.String(), nil
		}
	case domain.LevelSubnetwork:
		cur, err := r.GetSubnetwork(ctx, n.id)
		if err != nil {
			return fail(err)
		}
		var in domain.SubnetworkUpdate
		out.CIDR = cur.CIDR.String()
		d.cidr(it.CIDR, cur.CIDR, &in.CIDR)
		d.str("subnet_type", it.Type, cur.SubnetType, &in.SubnetType)
		d.str("region", it.Region, deref(cur.Region), &in.Region)
		d.str("cloud_ref", it.CloudRef, deref(cur.CloudRef), &in.CloudRef)
		d.str("description", it.Description, cur.Description, &in.Description)
		d.labels(it.Labels, cur.Labels, &in.Labels)
		apply = func(sp *postgres.Repo) (string, error) {
			x, err := s.updateSubnetwork(ctx, sp, n.id, 0, in)
			if err != nil {
				return "", err
			}
			return x.CIDR.String(), nil
		}
	default:
		cur, err := r.GetSecondaryRange(ctx, n.id)
		if err != nil {
			return fail(err)
		}
		var in domain.SecondaryRangeUpdate
		out.CIDR = cur.CIDR.String()
		d.cidr(it.CIDR, cur.CIDR, &in.CIDR)
		d.str("kind", it.Type, cur.Kind, &in.Kind)
		d.str("description", it.Description, cur.Description, &in.Description)
		d.labels(it.Labels, cur.Labels, &in.Labels)
		apply = func(sp *postgres.Repo) (string, error) {
			x, err := s.updateSecondaryRange(ctx, sp, n.id, 0, in)
			if err != nil {
				return "", err
			}
			return x.CIDR.String(), nil
		}
	}
	out.Changes = d.fields
	switch {
	case len(d.fields) == 0:
		out.Action = domain.ImportUnchanged
		return out, nil
	case !run.opt.Update:
		out.Action = domain.ImportSkip
		return out, nil
	}
	if err := s.authz.RequirePath(ctx, domain.PermsFor[it.Level].Update, it.Level, n.path); err != nil {
		return fail(err)
	}
	if slices.Contains(d.fields, "deletion_protection") { // as in PATCH: for those who may delete the node
		if err := s.authz.RequirePath(ctx, domain.PermsFor[it.Level].Delete, it.Level, n.path); err != nil {
			return fail(err)
		}
	}
	var cidr string
	if err := r.Savepoint(ctx, func(sp *postgres.Repo) (err error) {
		cidr, err = apply(sp)
		return err
	}); err != nil {
		return fail(err)
	}
	out.Action = domain.ImportUpdate
	if cidr != "" {
		out.CIDR = cidr
	}
	return out, nil
}

// diff collects the fields where the file differs from a stored resource,
// and sets them on the update input.
type diff struct{ fields []string }

func (d *diff) str(field string, want *string, have string, dst *domain.Optional[string]) {
	if want != nil && *want != have {
		d.fields = append(d.fields, field)
		*dst = domain.Optional[string]{Set: true, Value: *want}
	}
}

func (d *diff) cidr(want *string, have netip.Prefix, dst *domain.Optional[string]) {
	if want == nil {
		return
	}
	if p, err := netip.ParsePrefix(*want); err != nil || p != have {
		d.fields = append(d.fields, "cidr")
		*dst = domain.Optional[string]{Set: true, Value: *want}
	}
}

func (d *diff) protection(want *bool, have bool, dst *domain.Optional[bool]) {
	if want != nil && *want != have {
		d.fields = append(d.fields, "deletion_protection")
		*dst = domain.Optional[bool]{Set: true, Value: *want}
	}
}

func (d *diff) labels(want, have domain.Labels, dst *domain.Optional[domain.Labels]) {
	if want != nil && !maps.Equal(want, have) {
		d.fields = append(d.fields, "labels")
		*dst = domain.Optional[domain.Labels]{Set: true, Value: want}
	}
}

// binding adds the members of one role on a node; it never removes any.
func (run *importRun) binding(ctx context.Context, it transfer.Item, out domain.ImportItem,
	fail func(error) (domain.ImportItem, error)) (domain.ImportItem, error) {
	out.Role = it.Role
	if !run.opt.IncludeIAM {
		out.Action = domain.ImportIgnored
		return out, nil
	}
	if line, failed := run.failed[out.Path]; failed {
		return fail(domain.Errorf(domain.CodeReferenceInvalid, "not attempted: the resource on line %d failed", line))
	}
	n, err := run.resolve(ctx, it.Path)
	if err != nil {
		return fail(err)
	}
	if n == nil || !n.visible {
		return fail(domain.Errorf(domain.CodeNotFound, "%s does not exist (or you cannot see it)", out.Path))
	}
	out.ID = n.id
	if err := run.s.authz.RequirePath(ctx, domain.PermIAMSetPolicy, n.level, n.path); err != nil {
		return fail(err)
	}
	if run.roles == nil {
		roles, err := run.r.ListRoles(ctx)
		if err != nil {
			return out, err
		}
		run.roles = map[string]bool{}
		for _, x := range roles {
			run.roles[x.ID] = true
		}
	}
	if !run.roles[it.Role] {
		return fail(domain.Errorf(domain.CodeReferenceInvalid, "unknown role %q", it.Role))
	}
	var want []domain.Member
	for _, m := range it.Members {
		typ, ref, _ := strings.Cut(m, ":")
		if typ != "user" && typ != "group" || ref == "" {
			return fail(domain.Errorf(domain.CodeValidation, "member %q must be user:<email> or group:<name>", m))
		}
		ids, err := run.r.PrincipalIDs(ctx, typ, ref)
		if err != nil {
			return fail(err)
		}
		switch len(ids) {
		case 0:
			return fail(domain.Errorf(domain.CodeReferenceInvalid, "unknown %s %q", typ, ref))
		case 1:
			want = append(want, domain.Member{Type: typ, ID: ids[0], Display: m})
		default:
			return fail(domain.Errorf(domain.CodeReferenceInvalid, "%q matches %d users at different identity providers; write user:<id>", ref, len(ids)))
		}
	}
	if err := run.r.Savepoint(ctx, func(sp *postgres.Repo) error {
		if err := sp.LockPolicy(ctx, n.level, n.id); err != nil {
			return err
		}
		rows, err := sp.BindingsOnPath(ctx, n.path)
		if err != nil {
			return err
		}
		byRole := map[string][]domain.Member{}
		for _, b := range rows {
			if b.Level == n.level && b.ID == n.id {
				byRole[b.Role] = append(byRole[b.Role], b.Member)
			}
		}
		for _, m := range want {
			if !slices.ContainsFunc(byRole[it.Role], func(x domain.Member) bool { return x.Type == m.Type && x.ID == m.ID }) {
				byRole[it.Role] = append(byRole[it.Role], m)
				out.Changes = append(out.Changes, m.Display)
			}
		}
		if len(out.Changes) == 0 {
			return nil
		}
		bindings := make([]domain.Binding, 0, len(byRole))
		for role, ms := range byRole {
			bindings = append(bindings, domain.Binding{Role: role, Members: ms})
		}
		return sp.ReplaceBindings(ctx, n.level, n.id, bindings)
	}); err != nil {
		return fail(err)
	}
	out.Action = domain.ImportCreate
	if len(out.Changes) == 0 {
		out.Action = domain.ImportUnchanged
	}
	return out, nil
}

// ─── Export ─────────────────────────────────────────────────────────────────

// Export returns the subtree of a node (everything, for the root) as an
// import document, as far as the caller can see it. The node's ancestors are
// included with their fields but without their other children, so the file
// imports into the same place elsewhere. With includeIAM, the direct
// bindings of the node and everything below it are added where the caller
// may read the policy.
func (s *Service) Export(ctx context.Context, level domain.Level, id string, includeIAM bool) (*transfer.Document, error) {
	var scope domain.NodePath
	if level != domain.LevelRoot {
		if err := s.authz.Require(ctx, domain.PermsFor[level].Get, level, id); err != nil {
			return nil, err
		}
		var err error
		if scope, err = s.authz.PathOf(ctx, level, id); err != nil {
			return nil, err
		}
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	var data *postgres.ExportRows
	var bindings []postgres.BindingRow
	if err := s.store.ReadConsistent(ctx, func(r *postgres.Repo) (err error) {
		if data, err = r.ExportData(ctx, scope.Org); err != nil || !includeIAM {
			return err
		}
		bindings, err = r.NodeBindings(ctx, scope.Org)
		return err
	}); err != nil {
		return nil, err
	}

	// keep reports whether a node is exported: on the scope's path, or below it.
	keep := func(l domain.Level, p domain.NodePath) bool {
		for _, x := range []domain.Level{domain.LevelOrg, domain.LevelBlock, domain.LevelStage, domain.LevelSubnetwork} {
			if domain.Depth[x] > domain.Depth[level] || domain.Depth[x] > domain.Depth[l] {
				break
			}
			if scope.At(x) != p.At(x) {
				return false
			}
		}
		return vis.CanSee(l, p)
	}
	type key struct {
		level domain.Level
		id    string
	}
	granted := map[key]map[string][]string{}
	for _, b := range bindings {
		k := key{b.Level, b.ID}
		if granted[k] == nil {
			granted[k] = map[string][]string{}
		}
		ref := b.Member.Display
		if ref == "" {
			ref = b.Member.ID
		}
		granted[k][b.Role] = append(granted[k][b.Role], b.Member.Type+":"+ref)
	}
	iam := func(l domain.Level, nodeID string, p domain.NodePath) []*transfer.Binding {
		if domain.Depth[l] < domain.Depth[level] || s.authz.RequirePath(ctx, domain.PermIAMGetPolicy, l, p) != nil {
			return nil
		}
		roles := granted[key{l, nodeID}]
		var out []*transfer.Binding
		for _, role := range slices.Sorted(maps.Keys(roles)) {
			out = append(out, &transfer.Binding{Role: role, Members: roles[role]})
		}
		return out
	}

	doc := &transfer.Document{Version: transfer.Version, Orgs: []*transfer.Org{}}
	paths := map[string]domain.NodePath{}
	orgs, blocks := map[string]*transfer.Org{}, map[string]*transfer.Block{}
	stages, subnets := map[string]*transfer.Stage{}, map[string]*transfer.Subnetwork{}
	for _, o := range data.Orgs {
		p := domain.NodePath{Org: o.ID}
		if !keep(domain.LevelOrg, p) {
			continue
		}
		x := &transfer.Org{Name: o.Name, DisplayName: nonEmpty(o.DisplayName), Hyperscaler: nonEmpty(o.Hyperscaler),
			Description: nonEmpty(o.Description), DeletionProtection: &o.DeletionProtection, Labels: nonEmptyLabels(o.Labels), IAM: iam(domain.LevelOrg, o.ID, p)}
		doc.Orgs = append(doc.Orgs, x)
		orgs[o.ID], paths[o.ID] = x, p
	}
	for _, b := range data.Blocks {
		parent, ok := orgs[b.OrgID]
		p := withNode(paths[b.OrgID], domain.LevelBlock, b.ID)
		if !ok || !keep(domain.LevelBlock, p) {
			continue
		}
		x := &transfer.Block{Name: b.Name, CIDR: nonEmpty(b.CIDR.String()), Description: nonEmpty(b.Description), DeletionProtection: &b.DeletionProtection,
			Labels: nonEmptyLabels(b.Labels), IAM: iam(domain.LevelBlock, b.ID, p)}
		parent.Blocks = append(parent.Blocks, x)
		blocks[b.ID], paths[b.ID] = x, p
	}
	for _, st := range data.Stages {
		parent, ok := blocks[st.BlockID]
		p := withNode(paths[st.BlockID], domain.LevelStage, st.ID)
		if !ok || !keep(domain.LevelStage, p) {
			continue
		}
		x := &transfer.Stage{Name: st.Name, StageType: st.StageType, CIDR: nonEmpty(st.CIDR.String()), Description: nonEmpty(st.Description), DeletionProtection: &st.DeletionProtection,
			Labels: nonEmptyLabels(st.Labels), IAM: iam(domain.LevelStage, st.ID, p)}
		parent.Stages = append(parent.Stages, x)
		stages[st.ID], paths[st.ID] = x, p
	}
	for _, n := range data.Subnetworks {
		parent, ok := stages[n.StageID]
		p := withNode(paths[n.StageID], domain.LevelSubnetwork, n.ID)
		if !ok || !keep(domain.LevelSubnetwork, p) {
			continue
		}
		x := &transfer.Subnetwork{Name: n.Name, SubnetType: nonEmpty(n.SubnetType), CIDR: nonEmpty(n.CIDR.String()),
			Region: n.Region, CloudRef: n.CloudRef, Description: nonEmpty(n.Description),
			Labels: nonEmptyLabels(n.Labels), IAM: iam(domain.LevelSubnetwork, n.ID, p)}
		parent.Subnetworks = append(parent.Subnetworks, x)
		subnets[n.ID], paths[n.ID] = x, p
	}
	for _, r := range data.SecondaryRanges {
		parent, ok := subnets[r.SubnetworkID]
		if !ok || !keep(domain.LevelSecondaryRange, paths[r.SubnetworkID]) {
			continue
		}
		parent.SecondaryRanges = append(parent.SecondaryRanges, &transfer.SecondaryRange{Name: r.Name, Kind: nonEmpty(r.Kind),
			CIDR: nonEmpty(r.CIDR.String()), Description: nonEmpty(r.Description), Labels: nonEmptyLabels(r.Labels)})
	}
	return doc, nil
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nonEmptyLabels(l domain.Labels) domain.Labels {
	if len(l) == 0 {
		return nil
	}
	return l
}
