package service

import (
	"context"

	"github.com/Nevana/cloudIPAM/internal/domain"
	"github.com/Nevana/cloudIPAM/internal/repository/postgres"
)

// restorePerm is what the caller needs on the parent to bring an entry back,
// the same as creating it there.
func (s *Service) restorePerm(ctx context.Context, e *domain.TrashEntry) error {
	switch e.Kind {
	case "org":
		return s.authz.Require(ctx, domain.PermsFor[domain.LevelOrg].Create, domain.LevelRoot, "")
	case "block":
		return s.authz.Require(ctx, domain.PermsFor[domain.LevelBlock].Create, domain.LevelOrg, *e.ParentID)
	default:
		return s.authz.Require(ctx, domain.PermsFor[domain.LevelStage].Create, domain.LevelBlock, *e.ParentID)
	}
}

// ListTrash returns the deleted subtrees the caller could restore.
func (s *Service) ListTrash(ctx context.Context) ([]*domain.TrashEntry, error) {
	all, err := s.store.Read().ListTrash(ctx)
	if err != nil {
		return nil, err
	}
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	if vis.SuperAdmin() {
		return all, nil
	}
	out := []*domain.TrashEntry{}
	for _, e := range all {
		if s.restorePerm(ctx, e) == nil {
			out = append(out, e)
		}
	}
	return out, nil
}

// RestoreTrash brings a deleted subtree back with its ids, revisions and labels.
func (s *Service) RestoreTrash(ctx context.Context, id string) (*domain.TrashEntry, error) {
	e, err := s.store.Read().GetTrash(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.restorePerm(ctx, e); err != nil {
		return nil, err
	}
	err = s.store.InTx(ctx, func(r *postgres.Repo) error { return r.RestoreTrash(ctx, e) })
	return e, err
}

// PurgeTrash deletes an entry for good.
func (s *Service) PurgeTrash(ctx context.Context, id string) error {
	e, err := s.store.Read().GetTrash(ctx, id)
	if err != nil {
		return err
	}
	if err := s.restorePerm(ctx, e); err != nil {
		return err
	}
	return s.store.InTx(ctx, func(r *postgres.Repo) error { return r.PurgeTrash(ctx, id) })
}

// PurgeExpiredTrash applies trash_retention_days.
func (s *Service) PurgeExpiredTrash(ctx context.Context) (int64, error) {
	return s.store.Read().PurgeExpiredTrash(ctx)
}
