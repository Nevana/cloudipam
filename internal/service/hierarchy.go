package service

import (
	"context"
	"net/netip"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

const (
	maxDisplayName = 128
	maxDescription = 2048
)

// ─── Orgs ───────────────────────────────────────────────────────────────────

func (s *Service) ListOrgs(ctx context.Context, p domain.PageRequest, hyperscaler string) (domain.Page[*domain.Org], error) {
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return domain.Page[*domain.Org]{}, err
	}
	sc := vis.Scope(domain.LevelOrg, domain.NodePath{})
	p.Scope = &sc
	page, err := s.store.Read().ListOrgs(ctx, p, hyperscaler)
	if err != nil {
		return page, err
	}
	for _, o := range page.Items {
		scopeOrg(vis, o)
	}
	return page, nil
}

func (s *Service) GetOrg(ctx context.Context, id string) (*domain.Org, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelOrg].Get, domain.LevelOrg, id); err != nil {
		return nil, err
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	o, err := s.store.Read().GetOrg(ctx, id)
	if err != nil {
		return nil, err
	}
	scopeOrg(vis, o)
	return o, nil
}

// scopeOrg, scopeBlock and scopeStage drop the capacity of nodes the caller
// sees only as ancestors of a grant, and mark them limited, as the tree does.
func scopeOrg(v Visibility, o *domain.Org) {
	o.Limited = v.Limited(domain.LevelOrg, domain.NodePath{Org: o.ID})
	if !showsCapacity(v, domain.LevelOrg, domain.NodePath{Org: o.ID}) {
		o.CapacityByFamily = nil
	}
}

func scopeBlock(v Visibility, b *domain.Block) {
	p := domain.NodePath{Org: b.OrgID, Block: b.ID}
	b.Limited = !countable(v, domain.LevelBlock, p)
	if !showsCapacity(v, domain.LevelBlock, p) {
		b.Capacity = nil
	}
}

func scopeStage(v Visibility, st *domain.Stage, org string) {
	p := domain.NodePath{Org: org, Block: st.BlockID, Stage: st.ID}
	st.Limited = !countable(v, domain.LevelStage, p)
	if !showsCapacity(v, domain.LevelStage, p) {
		st.Capacity = nil
	}
}

func (s *Service) CreateOrg(ctx context.Context, in domain.OrgCreate) (*domain.Org, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelOrg].Create, domain.LevelRoot, ""); err != nil {
		return nil, err
	}
	var out *domain.Org
	err := s.store.InTx(ctx, func(r *postgres.Repo) (err error) {
		out, err = s.createOrg(ctx, r, in)
		return err
	})
	return out, s.observe(domain.LevelOrg, "create", err)
}

func (s *Service) createOrg(ctx context.Context, r *postgres.Repo, in domain.OrgCreate) (*domain.Org, error) {
	var f domain.FieldErrors
	f.DNSName("name", in.Name)
	f.MaxLen("display_name", in.DisplayName, maxDisplayName)
	f.MaxLen("description", in.Description, maxDescription)
	f.Slug("hyperscaler", in.Hyperscaler)
	f.Labels("labels", in.Labels)
	if err := f.Err(); err != nil {
		return nil, err
	}
	if err := requireHyperscaler(ctx, r, in.Hyperscaler); err != nil {
		return nil, err
	}
	id, err := r.CreateOrg(ctx, &domain.Org{Name: in.Name, DisplayName: in.DisplayName,
		Description: in.Description, Hyperscaler: in.Hyperscaler, Labels: in.Labels, DeletionProtection: in.DeletionProtection})
	if err != nil {
		return nil, err
	}
	return r.GetOrg(ctx, id)
}

func (s *Service) UpdateOrg(ctx context.Context, id string, rev int64, in domain.OrgUpdate) (*domain.Org, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelOrg].Update, domain.LevelOrg, id); err != nil {
		return nil, err
	}
	if in.DeletionProtection.Set {
		if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelOrg].Delete, domain.LevelOrg, id); err != nil {
			return nil, err
		}
	}
	var out *domain.Org
	err := s.store.InTx(ctx, func(r *postgres.Repo) (err error) {
		out, err = s.updateOrg(ctx, r, id, rev, in)
		return err
	})
	return out, s.observe(domain.LevelOrg, "update", err)
}

func (s *Service) updateOrg(ctx context.Context, r *postgres.Repo, id string, rev int64, in domain.OrgUpdate) (*domain.Org, error) {
	var f domain.FieldErrors
	domain.AnySet(&f, in.Name.Set, in.DisplayName.Set, in.Description.Set, in.Hyperscaler.Set, in.Labels.Set, in.DeletionProtection.Set)
	domain.NotNull(&f, "name", in.Name)
	domain.NotNull(&f, "display_name", in.DisplayName)
	domain.NotNull(&f, "description", in.Description)
	domain.NotNull(&f, "hyperscaler", in.Hyperscaler)
	domain.NotNull(&f, "deletion_protection", in.DeletionProtection)
	if in.Name.Set && !in.Name.Null {
		f.DNSName("name", in.Name.Value)
	}
	f.MaxLen("display_name", in.DisplayName.Value, maxDisplayName)
	f.MaxLen("description", in.Description.Value, maxDescription)
	if in.Hyperscaler.Set && !in.Hyperscaler.Null {
		f.Slug("hyperscaler", in.Hyperscaler.Value)
	}
	f.Labels("labels", in.Labels.Value)
	if err := f.Err(); err != nil {
		return nil, err
	}
	if err := r.Lock(ctx, domain.LevelOrg, id); err != nil {
		return nil, err
	}
	cur, err := r.GetOrg(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := checkRevision(rev, cur.Revision); err != nil {
		return nil, err
	}
	if in.Hyperscaler.Set && in.Hyperscaler.Value != cur.Hyperscaler {
		if err := requireHyperscaler(ctx, r, in.Hyperscaler.Value); err != nil {
			return nil, err
		}
	}
	in.Name.Apply(&cur.Name)
	in.DisplayName.Apply(&cur.DisplayName)
	in.Description.Apply(&cur.Description)
	in.Hyperscaler.Apply(&cur.Hyperscaler)
	in.DeletionProtection.Apply(&cur.DeletionProtection)
	applyLabels(in.Labels, &cur.Labels)
	if err := r.UpdateOrg(ctx, cur); err != nil {
		return nil, err
	}
	return r.GetOrg(ctx, id)
}

func (s *Service) DeleteOrg(ctx context.Context, id string, rev int64, recursive bool) error {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelOrg].Delete, domain.LevelOrg, id); err != nil {
		return err
	}
	return s.deleteNode(ctx, domain.LevelOrg, domain.LevelBlock, id, rev, recursive, func(r *postgres.Repo) (int64, error) {
		o, err := r.GetOrg(ctx, id)
		if err != nil {
			return 0, err
		}
		return o.Revision, nil
	})
}

func requireHyperscaler(ctx context.Context, r *postgres.Repo, slug string) error {
	ok, err := r.HyperscalerUsable(ctx, slug)
	if err != nil {
		return err
	}
	if !ok {
		return &domain.Error{Code: domain.CodeReferenceInvalid, Detail: "unknown or disabled hyperscaler " + slug,
			Fields: []domain.FieldError{{Field: "hyperscaler", Code: domain.CodeReferenceInvalid, Message: "unknown or disabled"}}}
	}
	return nil
}

// ─── Blocks ─────────────────────────────────────────────────────────────────

func (s *Service) ListBlocks(ctx context.Context, orgID string, p domain.PageRequest) (domain.Page[*domain.Block], error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelOrg].Get, domain.LevelOrg, orgID); err != nil {
		return domain.Page[*domain.Block]{}, err
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return domain.Page[*domain.Block]{}, err
	}
	r := s.store.Read()
	if _, err := r.GetOrg(ctx, orgID); err != nil {
		return domain.Page[*domain.Block]{}, err
	}
	sc := vis.Scope(domain.LevelBlock, domain.NodePath{Org: orgID})
	p.Scope = &sc
	page, err := r.ListBlocks(ctx, orgID, p)
	if err != nil {
		return page, err
	}
	for _, b := range page.Items {
		scopeBlock(vis, b)
	}
	return page, nil
}

func (s *Service) GetBlock(ctx context.Context, id string) (*domain.Block, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelBlock].Get, domain.LevelBlock, id); err != nil {
		return nil, err
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.store.Read().GetBlock(ctx, id)
	if err != nil {
		return nil, err
	}
	scopeBlock(vis, b)
	return b, nil
}

func (s *Service) CreateBlock(ctx context.Context, orgID string, in domain.BlockCreate) (*domain.Block, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelBlock].Create, domain.LevelOrg, orgID); err != nil {
		return nil, err
	}
	var out *domain.Block
	err := s.store.InTx(ctx, func(r *postgres.Repo) (err error) {
		out, err = s.createBlock(ctx, r, orgID, in)
		return err
	})
	return out, s.observe(domain.LevelBlock, "create", err)
}

func (s *Service) createBlock(ctx context.Context, r *postgres.Repo, orgID string, in domain.BlockCreate) (*domain.Block, error) {
	var f domain.FieldErrors
	f.Slug("name", in.Name)
	f.Required("cidr", in.CIDR)
	f.MaxLen("description", in.Description, maxDescription)
	f.Labels("labels", in.Labels)
	if err := f.Err(); err != nil {
		return nil, err
	}
	if err := r.Lock(ctx, domain.LevelOrg, orgID); err != nil {
		return nil, err
	}
	t, err := targetBelow(ctx, r, domain.LevelOrg, orgID)
	if err != nil {
		return nil, err
	}
	p, err := s.resolveExplicit(ctx, r, t, in.CIDR, "")
	if err != nil {
		return nil, err
	}
	protect := in.DeletionProtection
	if protect == nil {
		st, err := r.GetSettings(ctx, false)
		if err != nil {
			return nil, err
		}
		protect = &st.ProtectNewBlocks
	}
	id, err := r.CreateBlock(ctx, &domain.Block{OrgID: orgID, Name: in.Name, CIDR: p,
		Description: in.Description, Labels: in.Labels, DeletionProtection: *protect})
	if err != nil {
		return nil, err
	}
	return r.GetBlock(ctx, id)
}

func (s *Service) UpdateBlock(ctx context.Context, id string, rev int64, in domain.BlockUpdate) (*domain.Block, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelBlock].Update, domain.LevelBlock, id); err != nil {
		return nil, err
	}
	if in.DeletionProtection.Set {
		if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelBlock].Delete, domain.LevelBlock, id); err != nil {
			return nil, err
		}
	}
	var out *domain.Block
	err := s.store.InTx(ctx, func(r *postgres.Repo) (err error) {
		out, err = s.updateBlock(ctx, r, id, rev, in)
		return err
	})
	return out, s.observe(domain.LevelBlock, "update", err)
}

func (s *Service) updateBlock(ctx context.Context, r *postgres.Repo, id string, rev int64, in domain.BlockUpdate) (*domain.Block, error) {
	var f domain.FieldErrors
	domain.AnySet(&f, in.Name.Set, in.CIDR.Set, in.Description.Set, in.Labels.Set, in.DeletionProtection.Set)
	domain.NotNull(&f, "name", in.Name)
	domain.NotNull(&f, "deletion_protection", in.DeletionProtection)
	domain.NotNull(&f, "cidr", in.CIDR)
	domain.NotNull(&f, "description", in.Description)
	if in.Name.Set && !in.Name.Null {
		f.Slug("name", in.Name.Value)
	}
	f.MaxLen("description", in.Description.Value, maxDescription)
	f.Labels("labels", in.Labels.Value)
	if err := f.Err(); err != nil {
		return nil, err
	}
	if err := r.Lock(ctx, domain.LevelBlock, id); err != nil {
		return nil, err
	}
	cur, err := r.GetBlock(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := checkRevision(rev, cur.Revision); err != nil {
		return nil, err
	}
	if in.CIDR.Set {
		t, err := targetBelow(ctx, r, domain.LevelOrg, cur.OrgID)
		if err != nil {
			return nil, err
		}
		if cur.CIDR, err = s.resolveExplicit(ctx, r, t, in.CIDR.Value, id); err != nil {
			return nil, err
		}
	}
	in.Name.Apply(&cur.Name)
	in.Description.Apply(&cur.Description)
	in.DeletionProtection.Apply(&cur.DeletionProtection)
	applyLabels(in.Labels, &cur.Labels)
	if err := r.UpdateBlock(ctx, cur); err != nil {
		return nil, err
	}
	return r.GetBlock(ctx, id)
}

func (s *Service) DeleteBlock(ctx context.Context, id string, rev int64, recursive bool) error {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelBlock].Delete, domain.LevelBlock, id); err != nil {
		return err
	}
	return s.deleteNode(ctx, domain.LevelBlock, domain.LevelStage, id, rev, recursive, func(r *postgres.Repo) (int64, error) {
		b, err := r.GetBlock(ctx, id)
		if err != nil {
			return 0, err
		}
		return b.Revision, nil
	})
}

// ─── Stages ─────────────────────────────────────────────────────────────────

func (s *Service) ListStages(ctx context.Context, blockID string, p domain.PageRequest) (domain.Page[*domain.Stage], error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelBlock].Get, domain.LevelBlock, blockID); err != nil {
		return domain.Page[*domain.Stage]{}, err
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return domain.Page[*domain.Stage]{}, err
	}
	path, err := s.authz.PathOf(ctx, domain.LevelBlock, blockID)
	if err != nil {
		return domain.Page[*domain.Stage]{}, err
	}
	r := s.store.Read()
	if _, err := r.GetBlock(ctx, blockID); err != nil {
		return domain.Page[*domain.Stage]{}, err
	}
	sc := vis.Scope(domain.LevelStage, domain.NodePath{Org: path.Org, Block: blockID})
	p.Scope = &sc
	page, err := r.ListStages(ctx, blockID, p)
	if err != nil {
		return page, err
	}
	for _, st := range page.Items {
		scopeStage(vis, st, path.Org)
	}
	return page, nil
}

func (s *Service) GetStage(ctx context.Context, id string) (*domain.Stage, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelStage].Get, domain.LevelStage, id); err != nil {
		return nil, err
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	path, err := s.authz.PathOf(ctx, domain.LevelStage, id)
	if err != nil {
		return nil, err
	}
	st, err := s.store.Read().GetStage(ctx, id)
	if err != nil {
		return nil, err
	}
	scopeStage(vis, st, path.Org)
	return st, nil
}

func (s *Service) CreateStage(ctx context.Context, blockID string, in domain.StageCreate) (*domain.Stage, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelStage].Create, domain.LevelBlock, blockID); err != nil {
		return nil, err
	}
	var out *domain.Stage
	err := s.store.InTx(ctx, func(r *postgres.Repo) (err error) {
		out, err = s.createStage(ctx, r, blockID, in)
		return err
	})
	return out, s.observe(domain.LevelStage, "create", err)
}

func (s *Service) createStage(ctx context.Context, r *postgres.Repo, blockID string, in domain.StageCreate) (*domain.Stage, error) {
	var f domain.FieldErrors
	f.Slug("stage_type", in.StageType)
	if in.Name != "" {
		f.Slug("name", in.Name)
	}
	f.MaxLen("description", in.Description, maxDescription)
	f.Labels("labels", in.Labels)
	if err := f.Err(); err != nil {
		return nil, err
	}
	if err := r.Lock(ctx, domain.LevelBlock, blockID); err != nil {
		return nil, err
	}
	t, err := targetBelow(ctx, r, domain.LevelBlock, blockID)
	if err != nil {
		return nil, err
	}
	p, err := s.resolve(ctx, r, t, in.CIDR, in.PrefixLength)
	if err != nil {
		return nil, err
	}
	name := in.Name
	if name == "" {
		// The block is locked, so the free name stays free until the insert.
		if name, err = r.FreeStageName(ctx, blockID, in.StageType); err != nil {
			return nil, err
		}
	}
	id, err := r.CreateStage(ctx, &domain.Stage{BlockID: blockID, Name: name, StageType: in.StageType, CIDR: p,
		Description: in.Description, Labels: in.Labels, DeletionProtection: in.DeletionProtection})
	if err != nil {
		return nil, err
	}
	return r.GetStage(ctx, id)
}

func (s *Service) UpdateStage(ctx context.Context, id string, rev int64, in domain.StageUpdate) (*domain.Stage, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelStage].Update, domain.LevelStage, id); err != nil {
		return nil, err
	}
	if in.DeletionProtection.Set {
		if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelStage].Delete, domain.LevelStage, id); err != nil {
			return nil, err
		}
	}
	var out *domain.Stage
	err := s.store.InTx(ctx, func(r *postgres.Repo) (err error) {
		out, err = s.updateStage(ctx, r, id, rev, in)
		return err
	})
	return out, s.observe(domain.LevelStage, "update", err)
}

func (s *Service) updateStage(ctx context.Context, r *postgres.Repo, id string, rev int64, in domain.StageUpdate) (*domain.Stage, error) {
	var f domain.FieldErrors
	domain.AnySet(&f, in.Name.Set, in.StageType.Set, in.CIDR.Set, in.Description.Set, in.Labels.Set, in.DeletionProtection.Set)
	domain.NotNull(&f, "deletion_protection", in.DeletionProtection)
	domain.NotNull(&f, "name", in.Name)
	domain.NotNull(&f, "stage_type", in.StageType)
	if in.Name.Set && !in.Name.Null {
		f.Slug("name", in.Name.Value)
	}
	domain.NotNull(&f, "cidr", in.CIDR)
	domain.NotNull(&f, "description", in.Description)
	if in.StageType.Set && !in.StageType.Null {
		f.Slug("stage_type", in.StageType.Value)
	}
	f.MaxLen("description", in.Description.Value, maxDescription)
	f.Labels("labels", in.Labels.Value)
	if err := f.Err(); err != nil {
		return nil, err
	}
	if err := r.Lock(ctx, domain.LevelStage, id); err != nil {
		return nil, err
	}
	cur, err := r.GetStage(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := checkRevision(rev, cur.Revision); err != nil {
		return nil, err
	}
	if in.CIDR.Set {
		t, err := targetBelow(ctx, r, domain.LevelBlock, cur.BlockID)
		if err != nil {
			return nil, err
		}
		if cur.CIDR, err = s.resolveExplicit(ctx, r, t, in.CIDR.Value, id); err != nil {
			return nil, err
		}
	}
	in.Name.Apply(&cur.Name)
	in.StageType.Apply(&cur.StageType)
	in.Description.Apply(&cur.Description)
	in.DeletionProtection.Apply(&cur.DeletionProtection)
	applyLabels(in.Labels, &cur.Labels)
	if err := r.UpdateStage(ctx, cur); err != nil {
		return nil, err
	}
	return r.GetStage(ctx, id)
}

func (s *Service) DeleteStage(ctx context.Context, id string, rev int64, recursive bool) error {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelStage].Delete, domain.LevelStage, id); err != nil {
		return err
	}
	return s.deleteNode(ctx, domain.LevelStage, domain.LevelSubnetwork, id, rev, recursive, func(r *postgres.Repo) (int64, error) {
		st, err := r.GetStage(ctx, id)
		if err != nil {
			return 0, err
		}
		return st.Revision, nil
	})
}

// ─── Subnetworks ────────────────────────────────────────────────────────────

func (s *Service) ListSubnetworks(ctx context.Context, stageID string, p domain.PageRequest, subnetType string) (domain.Page[*domain.Subnetwork], error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelStage].Get, domain.LevelStage, stageID); err != nil {
		return domain.Page[*domain.Subnetwork]{}, err
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return domain.Page[*domain.Subnetwork]{}, err
	}
	path, err := s.authz.PathOf(ctx, domain.LevelStage, stageID)
	if err != nil {
		return domain.Page[*domain.Subnetwork]{}, err
	}
	r := s.store.Read()
	if _, err := r.GetStage(ctx, stageID); err != nil {
		return domain.Page[*domain.Subnetwork]{}, err
	}
	sc := vis.Scope(domain.LevelSubnetwork, domain.NodePath{Org: path.Org, Block: path.Block, Stage: stageID})
	p.Scope = &sc
	return r.ListSubnetworks(ctx, stageID, p, subnetType)
}

func (s *Service) GetSubnetwork(ctx context.Context, id string) (*domain.Subnetwork, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelSubnetwork].Get, domain.LevelSubnetwork, id); err != nil {
		return nil, err
	}
	return s.store.Read().GetSubnetwork(ctx, id)
}

func (s *Service) CreateSubnetwork(ctx context.Context, stageID string, in domain.SubnetworkCreate) (*domain.Subnetwork, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelSubnetwork].Create, domain.LevelStage, stageID); err != nil {
		return nil, err
	}
	var out *domain.Subnetwork
	err := s.store.InTx(ctx, func(r *postgres.Repo) (err error) {
		out, err = s.createSubnetwork(ctx, r, stageID, in)
		return err
	})
	return out, s.observe(domain.LevelSubnetwork, "create", err)
}

func (s *Service) createSubnetwork(ctx context.Context, r *postgres.Repo, stageID string, in domain.SubnetworkCreate) (*domain.Subnetwork, error) {
	var f domain.FieldErrors
	f.Slug("name", in.Name)
	f.Slug("subnet_type", in.SubnetType)
	validateNullableText(&f, "region", in.Region, 64)
	validateNullableText(&f, "cloud_ref", in.CloudRef, 512)
	f.MaxLen("description", in.Description, maxDescription)
	f.Labels("labels", in.Labels)
	if err := f.Err(); err != nil {
		return nil, err
	}
	if err := r.Lock(ctx, domain.LevelStage, stageID); err != nil {
		return nil, err
	}
	t, err := targetBelow(ctx, r, domain.LevelStage, stageID)
	if err != nil {
		return nil, err
	}
	p, err := s.resolve(ctx, r, t, in.CIDR, in.PrefixLength)
	if err != nil {
		return nil, err
	}
	id, err := r.CreateSubnetwork(ctx, &domain.Subnetwork{StageID: stageID, Name: in.Name, SubnetType: in.SubnetType,
		CIDR: p, Region: in.Region, CloudRef: in.CloudRef, Description: in.Description, Labels: in.Labels})
	if err != nil {
		return nil, err
	}
	return r.GetSubnetwork(ctx, id)
}

func (s *Service) UpdateSubnetwork(ctx context.Context, id string, rev int64, in domain.SubnetworkUpdate) (*domain.Subnetwork, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelSubnetwork].Update, domain.LevelSubnetwork, id); err != nil {
		return nil, err
	}
	var out *domain.Subnetwork
	err := s.store.InTx(ctx, func(r *postgres.Repo) (err error) {
		out, err = s.updateSubnetwork(ctx, r, id, rev, in)
		return err
	})
	return out, s.observe(domain.LevelSubnetwork, "update", err)
}

func (s *Service) updateSubnetwork(ctx context.Context, r *postgres.Repo, id string, rev int64, in domain.SubnetworkUpdate) (*domain.Subnetwork, error) {
	var f domain.FieldErrors
	domain.AnySet(&f, in.Name.Set, in.SubnetType.Set, in.CIDR.Set, in.Region.Set, in.CloudRef.Set, in.Description.Set, in.Labels.Set)
	domain.NotNull(&f, "name", in.Name)
	domain.NotNull(&f, "subnet_type", in.SubnetType)
	domain.NotNull(&f, "cidr", in.CIDR)
	domain.NotNull(&f, "description", in.Description)
	if in.Name.Set && !in.Name.Null {
		f.Slug("name", in.Name.Value)
	}
	if in.SubnetType.Set && !in.SubnetType.Null {
		f.Slug("subnet_type", in.SubnetType.Value)
	}
	if in.Region.Set && !in.Region.Null {
		validateNullableText(&f, "region", &in.Region.Value, 64)
	}
	if in.CloudRef.Set && !in.CloudRef.Null {
		validateNullableText(&f, "cloud_ref", &in.CloudRef.Value, 512)
	}
	f.MaxLen("description", in.Description.Value, maxDescription)
	f.Labels("labels", in.Labels.Value)
	if err := f.Err(); err != nil {
		return nil, err
	}
	if err := r.Lock(ctx, domain.LevelSubnetwork, id); err != nil {
		return nil, err
	}
	cur, err := r.GetSubnetwork(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := checkRevision(rev, cur.Revision); err != nil {
		return nil, err
	}
	if in.CIDR.Set {
		t, err := targetBelow(ctx, r, domain.LevelStage, cur.StageID)
		if err != nil {
			return nil, err
		}
		if cur.CIDR, err = s.resolveExplicit(ctx, r, t, in.CIDR.Value, id); err != nil {
			return nil, err
		}
	}
	in.Name.Apply(&cur.Name)
	in.SubnetType.Apply(&cur.SubnetType)
	in.Region.ApplyNullable(&cur.Region)
	in.CloudRef.ApplyNullable(&cur.CloudRef)
	in.Description.Apply(&cur.Description)
	applyLabels(in.Labels, &cur.Labels)
	if err := r.UpdateSubnetwork(ctx, cur); err != nil {
		return nil, err
	}
	return r.GetSubnetwork(ctx, id)
}

func (s *Service) DeleteSubnetwork(ctx context.Context, id string, rev int64, recursive bool) error {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelSubnetwork].Delete, domain.LevelSubnetwork, id); err != nil {
		return err
	}
	return s.deleteNode(ctx, domain.LevelSubnetwork, domain.LevelSecondaryRange, id, rev, recursive, func(r *postgres.Repo) (int64, error) {
		n, err := r.GetSubnetwork(ctx, id)
		if err != nil {
			return 0, err
		}
		return n.Revision, nil
	})
}

// ─── Secondary ranges ───────────────────────────────────────────────────────

func (s *Service) ListSecondaryRanges(ctx context.Context, subnetworkID string, p domain.PageRequest, kind string) (domain.Page[*domain.SecondaryRange], error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelSubnetwork].Get, domain.LevelSubnetwork, subnetworkID); err != nil {
		return domain.Page[*domain.SecondaryRange]{}, err
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return domain.Page[*domain.SecondaryRange]{}, err
	}
	path, err := s.authz.PathOf(ctx, domain.LevelSubnetwork, subnetworkID)
	if err != nil {
		return domain.Page[*domain.SecondaryRange]{}, err
	}
	r := s.store.Read()
	if _, err := r.GetSubnetwork(ctx, subnetworkID); err != nil {
		return domain.Page[*domain.SecondaryRange]{}, err
	}
	page, err := r.ListSecondaryRanges(ctx, subnetworkID, p, kind)
	if err != nil {
		return page, err
	}
	page.Items = filterVisible(vis, domain.LevelSecondaryRange, page.Items, func(x *domain.SecondaryRange) domain.NodePath { return path })
	return page, nil
}

func (s *Service) GetSecondaryRange(ctx context.Context, id string) (*domain.SecondaryRange, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelSecondaryRange].Get, domain.LevelSecondaryRange, id); err != nil {
		return nil, err
	}
	return s.store.Read().GetSecondaryRange(ctx, id)
}

func (s *Service) CreateSecondaryRange(ctx context.Context, subnetworkID string, in domain.SecondaryRangeCreate) (*domain.SecondaryRange, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelSecondaryRange].Create, domain.LevelSubnetwork, subnetworkID); err != nil {
		return nil, err
	}
	var out *domain.SecondaryRange
	err := s.store.InTx(ctx, func(r *postgres.Repo) (err error) {
		out, err = s.createSecondaryRange(ctx, r, subnetworkID, in)
		return err
	})
	return out, s.observe(domain.LevelSecondaryRange, "create", err)
}

func (s *Service) createSecondaryRange(ctx context.Context, r *postgres.Repo, subnetworkID string, in domain.SecondaryRangeCreate) (*domain.SecondaryRange, error) {
	var f domain.FieldErrors
	f.Slug("name", in.Name)
	f.Kind("kind", in.Kind)
	f.Required("cidr", in.CIDR)
	f.MaxLen("description", in.Description, maxDescription)
	f.Labels("labels", in.Labels)
	if err := f.Err(); err != nil {
		return nil, err
	}
	if err := r.Lock(ctx, domain.LevelSubnetwork, subnetworkID); err != nil {
		return nil, err
	}
	t, err := targetBelow(ctx, r, domain.LevelSubnetwork, subnetworkID)
	if err != nil {
		return nil, err
	}
	p, err := s.resolveExplicit(ctx, r, t, in.CIDR, "")
	if err != nil {
		return nil, err
	}
	id, err := r.CreateSecondaryRange(ctx, &domain.SecondaryRange{SubnetworkID: subnetworkID, Name: in.Name,
		Kind: in.Kind, CIDR: p, Description: in.Description, Labels: in.Labels})
	if err != nil {
		return nil, err
	}
	return r.GetSecondaryRange(ctx, id)
}

func (s *Service) UpdateSecondaryRange(ctx context.Context, id string, rev int64, in domain.SecondaryRangeUpdate) (*domain.SecondaryRange, error) {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelSecondaryRange].Update, domain.LevelSecondaryRange, id); err != nil {
		return nil, err
	}
	var out *domain.SecondaryRange
	err := s.store.InTx(ctx, func(r *postgres.Repo) (err error) {
		out, err = s.updateSecondaryRange(ctx, r, id, rev, in)
		return err
	})
	return out, s.observe(domain.LevelSecondaryRange, "update", err)
}

func (s *Service) updateSecondaryRange(ctx context.Context, r *postgres.Repo, id string, rev int64, in domain.SecondaryRangeUpdate) (*domain.SecondaryRange, error) {
	var f domain.FieldErrors
	domain.AnySet(&f, in.Name.Set, in.Kind.Set, in.CIDR.Set, in.Description.Set, in.Labels.Set)
	domain.NotNull(&f, "name", in.Name)
	domain.NotNull(&f, "kind", in.Kind)
	domain.NotNull(&f, "cidr", in.CIDR)
	domain.NotNull(&f, "description", in.Description)
	if in.Name.Set && !in.Name.Null {
		f.Slug("name", in.Name.Value)
	}
	if in.Kind.Set && !in.Kind.Null {
		f.Kind("kind", in.Kind.Value)
	}
	f.MaxLen("description", in.Description.Value, maxDescription)
	f.Labels("labels", in.Labels.Value)
	if err := f.Err(); err != nil {
		return nil, err
	}
	if err := r.Lock(ctx, domain.LevelSecondaryRange, id); err != nil {
		return nil, err
	}
	cur, err := r.GetSecondaryRange(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := checkRevision(rev, cur.Revision); err != nil {
		return nil, err
	}
	if in.CIDR.Set {
		t, err := targetBelow(ctx, r, domain.LevelSubnetwork, cur.SubnetworkID)
		if err != nil {
			return nil, err
		}
		if cur.CIDR, err = s.resolveExplicit(ctx, r, t, in.CIDR.Value, id); err != nil {
			return nil, err
		}
	}
	in.Name.Apply(&cur.Name)
	in.Kind.Apply(&cur.Kind)
	in.Description.Apply(&cur.Description)
	applyLabels(in.Labels, &cur.Labels)
	if err := r.UpdateSecondaryRange(ctx, cur); err != nil {
		return nil, err
	}
	return r.GetSecondaryRange(ctx, id)
}

func (s *Service) DeleteSecondaryRange(ctx context.Context, id string, rev int64) error {
	if err := s.authz.Require(ctx, domain.PermsFor[domain.LevelSecondaryRange].Delete, domain.LevelSecondaryRange, id); err != nil {
		return err
	}
	return s.deleteNode(ctx, domain.LevelSecondaryRange, "", id, rev, false, func(r *postgres.Repo) (int64, error) {
		x, err := r.GetSecondaryRange(ctx, id)
		if err != nil {
			return 0, err
		}
		return x.Revision, nil
	})
}

// ─── Helpers ────────────────────────────────────────────────────────────────

// resolveExplicit evaluates a required, explicit CIDR. ignoreID is the node
// being edited ("" on create).
func (s *Service) resolveExplicit(ctx context.Context, r *postgres.Repo, t target, raw, ignoreID string) (netip.Prefix, error) {
	v, err := s.evaluate(ctx, r, t, "cidr", raw, ignoreID)
	if err != nil {
		return netip.Prefix{}, err
	}
	if err := v.err(); err != nil {
		return netip.Prefix{}, err
	}
	return *v.canonical, nil
}

// applyLabels replaces labels wholesale; null clears them.
func applyLabels(o domain.Optional[domain.Labels], dst *domain.Labels) {
	switch {
	case !o.Set:
	case o.Null:
		*dst = domain.Labels{}
	default:
		*dst = o.Value
	}
}

func validateNullableText(f *domain.FieldErrors, field string, v *string, max int) {
	if v == nil {
		return
	}
	if *v == "" || len(*v) > max {
		f.Add(field, domain.CodeValidation, "must be 1-%d characters or null", max)
	}
}
