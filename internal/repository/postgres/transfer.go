package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Nevana/cloudipam/internal/domain"
)

// ─── Import and export ──────────────────────────────────────────────────────

// Savepoint runs fn in a nested transaction. If fn fails, only its writes are
// rolled back and the outer transaction stays usable, so an import can report
// every failing item instead of stopping at the first one.
func (r *Repo) Savepoint(ctx context.Context, fn func(*Repo) error) error {
	tx, ok := r.q.(pgx.Tx)
	if !ok {
		return errors.New("savepoint outside a transaction")
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	if err := fn(&Repo{q: sp}); err != nil {
		_ = sp.Rollback(ctx)
		return err
	}
	return mapErr(sp.Commit(ctx))
}

// ChildByName returns the id of the node of level called name under parentID
// (orgs have no parent), or "" if there is none. Stages are named by type.
func (r *Repo) ChildByName(ctx context.Context, level domain.Level, parentID, name string) (string, error) {
	m := levels[level]
	sql := fmt.Sprintf(`SELECT id::text FROM %s WHERE %s = $1`, m.table, m.nameExpr)
	args := []any{name}
	if m.parentCol != "" {
		sql += ` AND ` + m.parentCol + ` = $2::uuid`
		args = append(args, parentID)
	}
	var id string
	err := r.q.QueryRow(ctx, sql, args...).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, mapErr(err)
}

// ExportRows is every node of the estate (optionally of one org) with all
// fields, for building an export document.
type ExportRows struct {
	Orgs            []*domain.Org
	Blocks          []*domain.Block
	Stages          []*domain.Stage
	Subnetworks     []*domain.Subnetwork
	SecondaryRanges []*domain.SecondaryRange
}

// ExportData loads the estate in five queries, ordered as the tree shows it.
func (r *Repo) ExportData(ctx context.Context, orgID string) (*ExportRows, error) {
	org := nilIfEmpty(orgID)
	var x ExportRows
	var err error
	rows, err := r.q.Query(ctx, orgSelect+` WHERE $1::uuid IS NULL OR o.id = $1::uuid ORDER BY o.name`, org)
	if x.Orgs, err = collect(rows, err, scanOrg); err != nil {
		return nil, err
	}
	rows, err = r.q.Query(ctx, blockSelect+` WHERE $1::uuid IS NULL OR b.org_id = $1::uuid ORDER BY b.cidr`, org)
	if x.Blocks, err = collect(rows, err, scanBlock); err != nil {
		return nil, err
	}
	rows, err = r.q.Query(ctx, stageSelect+` JOIN ipam.ip_blocks b ON b.id = s.block_id
		WHERE $1::uuid IS NULL OR b.org_id = $1::uuid ORDER BY s.cidr`, org)
	if x.Stages, err = collect(rows, err, scanStage); err != nil {
		return nil, err
	}
	rows, err = r.q.Query(ctx, subnetworkSelect+` WHERE $1::uuid IS NULL OR b.org_id = $1::uuid ORDER BY n.cidr`, org)
	if x.Subnetworks, err = collect(rows, err, scanSubnetwork); err != nil {
		return nil, err
	}
	rows, err = r.q.Query(ctx, secondarySelect+` JOIN ipam.subnetworks n ON n.id = r.subnetwork_id
		JOIN ipam.stages s ON s.id = n.stage_id JOIN ipam.ip_blocks b ON b.id = s.block_id
		WHERE $1::uuid IS NULL OR b.org_id = $1::uuid ORDER BY r.cidr`, org)
	if x.SecondaryRanges, err = collect(rows, err, scanSecondary); err != nil {
		return nil, err
	}
	return &x, nil
}

// NodeBindings returns the bindings on hierarchy nodes (not the root),
// optionally only those inside one org.
func (r *Repo) NodeBindings(ctx context.Context, orgID string) ([]BindingRow, error) {
	rows, err := r.q.Query(ctx, bindingCols+`
		LEFT JOIN ipam.node_paths np ON np.node_id = coalesce(b.org_id, b.block_id, b.stage_id, b.subnetwork_id)
		WHERE num_nonnulls(b.org_id, b.block_id, b.stage_id, b.subnetwork_id) > 0
		  AND ($1::uuid IS NULL OR np.org_id = $1::uuid)
		ORDER BY b.role, 6`, nilIfEmpty(orgID))
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []BindingRow
	for rows.Next() {
		var b BindingRow
		var level string
		var id *string
		if err := rows.Scan(&level, &id, &b.Role, &b.Member.Type, &b.Member.ID, &b.Member.Display); err != nil {
			return nil, mapErr(err)
		}
		b.Level, b.ID = domain.Level(level), deref(id)
		out = append(out, b)
	}
	return out, mapErr(rows.Err())
}

// PrincipalIDs resolves a binding member written as an email (users), a
// group name, or an id. More than one match (the same email at two
// identity providers) is returned as is, for the caller to reject.
func (r *Repo) PrincipalIDs(ctx context.Context, typ, ref string) ([]string, error) {
	var sql string
	switch typ {
	case "user":
		sql = `SELECT id::text FROM ipam.users WHERE lower(email) = lower($1) OR id::text = lower($1) ORDER BY 1`
	case "group":
		sql = `SELECT id::text FROM ipam.groups WHERE name::text = $1 OR id::text = lower($1) ORDER BY 1`
	default:
		return nil, fmt.Errorf("unknown member type %q", typ)
	}
	rows, err := r.q.Query(ctx, sql, strings.TrimSpace(ref))
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, mapErr(err)
		}
		ids = append(ids, id)
	}
	return ids, mapErr(rows.Err())
}
