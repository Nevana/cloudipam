package service

import (
	"context"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

// restorePerm is what the caller needs on the parent to bring an entry back,
// the same as creating it there.
func (s *Service) restorePerm(ctx context.Context, e *domain.TrashEntry) error {
	switch e.Kind {
	case "org":
		return s.authz.Require(ctx, domain.PermsFor[domain.LevelOrg].Create, domain.LevelRoot, "")
	case "block":
		return s.authz.Require(ctx, domain.PermsFor[domain.LevelBlock].Create, domain.LevelOrg, *e.ParentID)
	case "stage":
		return s.authz.Require(ctx, domain.PermsFor[domain.LevelStage].Create, domain.LevelBlock, *e.ParentID)
	default:
		return s.authz.Require(ctx, domain.PermsFor[domain.LevelSubnetwork].Create, domain.LevelStage, *e.ParentID)
	}
}

const (
	trashListed = 500    // entries ListTrash returns at most
	trashRead   = 20_000 // entries it looks at for a caller who may see few
)

// ListTrash returns the newest deleted subtrees the caller could restore.
func (s *Service) ListTrash(ctx context.Context) ([]*domain.TrashEntry, error) {
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	out := []*domain.TrashEntry{}
	allowed := map[string]bool{} // by kind and parent: many subnetworks share a stage
	for offset := 0; offset < trashRead; offset += trashListed {
		page, err := s.store.Read().ListTrash(ctx, trashListed, offset)
		if err != nil {
			return nil, err
		}
		if vis.SuperAdmin() {
			return page, nil
		}
		for _, e := range page {
			key := e.Kind
			if e.ParentID != nil {
				key += *e.ParentID
			}
			ok, known := allowed[key]
			if !known {
				ok = s.restorePerm(ctx, e) == nil
				allowed[key] = ok
			}
			if ok {
				out = append(out, e)
			}
		}
		if len(page) < trashListed || len(out) >= trashListed {
			break
		}
	}
	return out[:min(len(out), trashListed)], nil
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
