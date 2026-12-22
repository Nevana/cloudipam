package postgres

import (
	"context"
	"errors"

	"github.com/Nevana/cloudIPAM/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// TrashSubtree keeps a copy of the node's subtree for restore, unless
// trash_retention_days is 0. Call it before Delete, in the same transaction.
func (r *Repo) TrashSubtree(ctx context.Context, level domain.Level, id string) error {
	_, err := r.q.Exec(ctx, `
		SELECT ipam.trash_subtree($1, $2::uuid)
		FROM ipam.settings WHERE id AND trash_retention_days > 0`, string(level), id)
	return mapErr(err)
}

const trashSelect = `
	SELECT t.id::text, t.kind, t.node_id::text, t.parent_id::text, t.name, t.cidr::text, t.deleted_at, t.deleted_by,
	       t.deleted_at + make_interval(days => s.trash_retention_days)
	FROM ipam.trash t, ipam.settings s`

func scanTrash(row pgx.Row) (*domain.TrashEntry, error) {
	var e domain.TrashEntry
	err := row.Scan(&e.ID, &e.Kind, &e.NodeID, &e.ParentID, &e.Name, &e.CIDR, &e.DeletedAt, &e.DeletedBy, &e.ExpiresAt)
	return &e, err
}

func (r *Repo) ListTrash(ctx context.Context) ([]*domain.TrashEntry, error) {
	rows, err := r.q.Query(ctx, trashSelect+` ORDER BY t.deleted_at DESC LIMIT 500`)
	return collect(rows, err, scanTrash)
}

func (r *Repo) GetTrash(ctx context.Context, id string) (*domain.TrashEntry, error) {
	e, err := scanTrash(r.q.QueryRow(ctx, trashSelect+` WHERE t.id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &domain.Error{Code: domain.CodeNotFound, Detail: "trash entry " + id + " not found"}
	}
	return e, mapErr(err)
}

// RestoreTrash puts the entry back. A missing parent is a conflict; overlaps
// and duplicate names come back as the usual errors.
func (r *Repo) RestoreTrash(ctx context.Context, e *domain.TrashEntry) error {
	if e.ParentID != nil {
		table := map[string]string{"block": "ipam.orgs", "stage": "ipam.ip_blocks"}[e.Kind]
		var ok bool
		if err := r.q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE id = $1::uuid)`, *e.ParentID).Scan(&ok); err != nil {
			return mapErr(err)
		}
		if !ok {
			return domain.Errorf(domain.CodeInUse, "the parent of %s %s is deleted; restore it first", e.Kind, e.Name)
		}
	}
	_, err := r.q.Exec(ctx, `SELECT ipam.restore_trash($1::uuid)`, e.ID)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" && e.Kind != "org" {
		return domain.Errorf(domain.CodeDuplicate, "%s %s cannot be restored: %s", e.Kind, e.Name, pg.Detail)
	}
	return mapErr(err)
}

func (r *Repo) PurgeTrash(ctx context.Context, id string) error {
	tag, err := r.q.Exec(ctx, `DELETE FROM ipam.trash WHERE id = $1::uuid`, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return &domain.Error{Code: domain.CodeNotFound, Detail: "trash entry " + id + " not found"}
	}
	return nil
}

// PurgeExpiredTrash removes entries older than trash_retention_days.
func (r *Repo) PurgeExpiredTrash(ctx context.Context) (int64, error) {
	tag, err := r.q.Exec(ctx, `
		DELETE FROM ipam.trash t USING ipam.settings s
		WHERE t.deleted_at < now() - make_interval(days => s.trash_retention_days)`)
	return tag.RowsAffected(), mapErr(err)
}
