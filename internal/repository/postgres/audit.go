package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/reqctx"
)

const auditSelect = `
	SELECT a.id, a.occurred_at, a.actor, a.request_id, a.op, coalesce(a.resource_kind, a.table_name),
	       a.row_key, coalesce(a.resource_name, ''),
	       a.org_id::text, a.block_id::text, a.stage_id::text, a.subnetwork_id::text,
	       a.old_row, a.new_row,
	       coalesce(mu.email, mg.name::text, coalesce(a.new_row, a.old_row) ->> 'user_id', coalesce(a.new_row, a.old_row) ->> 'group_id')
	FROM ipam.audit_log a
	LEFT JOIN ipam.users mu ON a.resource_kind IN ('iam_binding', 'group_member')
	     AND mu.id::text = coalesce(a.new_row, a.old_row) ->> 'user_id'
	LEFT JOIN ipam.groups mg ON a.resource_kind = 'iam_binding'
	     AND mu.id IS NULL AND mg.id::text = coalesce(a.new_row, a.old_row) ->> 'group_id'`

func scanAudit(row pgx.Row) (*domain.AuditEvent, error) {
	var e domain.AuditEvent
	var op string
	var before, after []byte
	var member *string
	err := row.Scan(&e.ID, &e.OccurredAt, &e.Actor, &e.RequestID, &op, &e.Resource.Kind,
		&e.Resource.ID, &e.Resource.Name,
		&e.Path.OrgID, &e.Path.BlockID, &e.Path.StageID, &e.Path.SubnetworkID,
		&before, &after, &member)
	if err != nil {
		return nil, err
	}
	e.Action = domain.ActionOf(op)
	if e.Resource.Kind == "iam_binding" || e.Resource.Kind == "group_member" {
		e.Member = deref(member)
	}
	e.Before, e.After = before, after
	return &e, nil
}

var auditAnchorCol = map[string]string{
	"org": "a.org_id", "block": "a.block_id", "stage": "a.stage_id", "subnetwork": "a.subnetwork_id",
}

// ListAudit returns events newest first. The scope is applied in SQL so that
// pages stay full for callers who can only see part of the hierarchy.
func (r *Repo) ListAudit(ctx context.Context, q domain.AuditQuery, scope domain.AuditScope) ([]*domain.AuditEvent, error) {
	var where []string
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if !scope.All {
		cond := "a.resource_kind = ANY(" + arg(domain.HierarchyAuditKinds) + ")"
		if !scope.Hierarchy {
			cond += fmt.Sprintf(` AND (a.org_id = ANY(%s::text[]::uuid[]) OR a.block_id = ANY(%s::text[]::uuid[])
				OR a.stage_id = ANY(%s::text[]::uuid[]) OR a.subnetwork_id = ANY(%s::text[]::uuid[]))`,
				arg(nonEmpty(scope.Orgs)), arg(nonEmpty(scope.Blocks)), arg(nonEmpty(scope.Stages)), arg(nonEmpty(scope.Subnetworks)))
		}
		where = append(where, "("+cond+")")
	}

	switch {
	case q.ResourceKind == "root":
		where = append(where, "a.resource_kind = 'iam_binding' AND num_nonnulls(a.org_id, a.block_id, a.stage_id, a.subnetwork_id) = 0")
	case q.ResourceKind != "" && q.Descendants && auditAnchorCol[q.ResourceKind] != "":
		where = append(where, auditAnchorCol[q.ResourceKind]+" = "+arg(q.ResourceID)+"::uuid")
	case q.ResourceKind != "":
		where = append(where, "a.resource_kind = "+arg(q.ResourceKind)+" AND a.row_key = "+arg(q.ResourceID))
	}
	if len(q.Kinds) > 0 {
		where = append(where, "a.resource_kind = ANY("+arg(q.Kinds)+")")
	}
	if len(q.Actions) > 0 {
		ops := make([]string, len(q.Actions))
		for i, a := range q.Actions {
			ops[i] = domain.AuditActions[a]
		}
		where = append(where, "a.op = ANY("+arg(ops)+")")
	}
	if q.Actor != "" {
		where = append(where, "a.actor ILIKE '%' || "+arg(q.Actor)+" || '%'")
	}
	if q.RequestID != "" {
		where = append(where, "a.request_id = "+arg(q.RequestID))
	}
	if q.Since != nil {
		where = append(where, "a.occurred_at >= "+arg(*q.Since))
	}
	if q.Until != nil {
		where = append(where, "a.occurred_at < "+arg(*q.Until))
	}
	if q.Query != "" {
		p := arg(q.Query)
		where = append(where, "(a.resource_name ILIKE '%' || "+p+" || '%' OR a.actor ILIKE '%' || "+p+" || '%' OR a.row_key = "+p+")")
	}
	if q.Cursor != "" {
		id, err := strconv.ParseInt(q.Cursor, 10, 64)
		if err != nil {
			return nil, domain.Errorf(domain.CodeMalformed, "invalid cursor")
		}
		where = append(where, "a.id < "+arg(id))
	}

	sql := auditSelect
	if len(where) > 0 {
		sql += " WHERE " + strings.Join(where, " AND ")
	}
	sql += " ORDER BY a.id DESC LIMIT " + arg(q.Limit+1)
	rows, err := r.q.Query(ctx, sql, args...)
	return collect(rows, err, scanAudit)
}

func (r *Repo) GetAudit(ctx context.Context, id int64) (*domain.AuditEvent, error) {
	e, err := scanAudit(r.q.QueryRow(ctx, auditSelect+` WHERE a.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.Errorf(domain.CodeNotFound, "audit event %d not found", id)
	}
	return e, mapErr(err)
}

// InsertSecurityEvent records a sign-in, sign-out or token event. These have
// no hierarchy anchor, so only super admins can read them.
func (r *Repo) InsertSecurityEvent(ctx context.Context, op, actor, userKey, name string, detail map[string]any) error {
	b, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = r.q.Exec(ctx, `
		INSERT INTO ipam.audit_log (actor, request_id, table_name, op, row_key, new_row, resource_kind, resource_name)
		VALUES ($1, $2, 'auth', $3, $4, $5, 'user', $6)`,
		actor, nilIfEmpty(reqctx.RequestID(ctx)), op, userKey, b, name)
	return mapErr(err)
}

// PurgeAudit applies the retention setting; it returns the deleted count.
func (r *Repo) PurgeAudit(ctx context.Context) (int64, error) {
	var n int64
	err := r.q.QueryRow(ctx, `SELECT ipam.purge_audit()`).Scan(&n)
	return n, mapErr(err)
}

// nonEmpty keeps ANY() parameters typed as text[] even when empty.
func nonEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
