package postgres

import (
	"context"
	"errors"
	"net/netip"

	"github.com/jackc/pgx/v5"

	"github.com/Nevana/cloudipam/internal/domain"
)

const silenceSelect = `
	SELECT s.id::text, s.alertname, coalesce(s.stage_id, s.block_id)::text,
	       CASE WHEN s.stage_id IS NULL THEN 'block' ELSE 'stage' END,
	       o.id::text, b.id::text, coalesce(s.stage_id::text, ''),
	       o.name::text, b.name::text || coalesce('/' || st.name::text, ''),
	       ob.id::text, ob.org_id::text, oo.name::text, ob.name::text, s.cidr::text,
	       s.reason, s.enabled, s.expires_at,
	       CASE WHEN NOT s.enabled THEN 'disabled' WHEN s.expires_at <= now() THEN 'expired' ELSE 'active' END,
	       s.created_by, s.updated_by, s.revision, s.created_at, s.updated_at
	FROM ipam.alert_silences s
	LEFT JOIN ipam.stages st ON st.id = s.stage_id
	JOIN ipam.ip_blocks b ON b.id = coalesce(s.block_id, st.block_id)
	JOIN ipam.orgs o ON o.id = b.org_id
	LEFT JOIN ipam.ip_blocks ob ON ob.id = s.other_block_id
	LEFT JOIN ipam.orgs oo ON oo.id = ob.org_id`

func scanSilence(row pgx.Row) (*domain.AlertSilence, error) {
	var s domain.AlertSilence
	var kind string
	var otherID, otherOrgID, otherOrg, otherName *string
	if err := row.Scan(&s.ID, &s.Alertname, &s.Node, &kind, &s.Path.Org, &s.Path.Block, &s.Path.Stage,
		&s.Org, &s.NodeName, &otherID, &otherOrgID, &otherOrg, &otherName, &s.CIDR,
		&s.Reason, &s.Enabled, &s.ExpiresAt, &s.State, &s.CreatedBy, &s.UpdatedBy,
		&s.Revision, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return nil, err
	}
	s.NodeKind = domain.Level(kind)
	if otherID != nil {
		s.OtherNode, s.OtherOrg, s.OtherNodeName = *otherID, *otherOrg, *otherName
		s.OtherPath = &domain.NodePath{Org: *otherOrgID, Block: *otherID}
	}
	return &s, nil
}

// AlertSilences returns every silence, oldest first.
func (r *Repo) AlertSilences(ctx context.Context) ([]*domain.AlertSilence, error) {
	rows, err := r.q.Query(ctx, silenceSelect+` ORDER BY s.created_at, s.id`)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := []*domain.AlertSilence{}
	for rows.Next() {
		s, err := scanSilence(rows)
		if err != nil {
			return nil, mapErr(err)
		}
		out = append(out, s)
	}
	return out, mapErr(rows.Err())
}

// AlertSilence loads one silence; forUpdate locks it.
func (r *Repo) AlertSilence(ctx context.Context, id string, forUpdate bool) (*domain.AlertSilence, error) {
	q := silenceSelect + ` WHERE s.id = $1::uuid`
	if forUpdate {
		q += ` FOR UPDATE OF s`
	}
	s, err := scanSilence(r.q.QueryRow(ctx, q, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.Errorf(domain.CodeNotFound, "alert silence %q not found", id)
	}
	return s, mapErr(err)
}

// CreateAlertSilence stores a silence on the node at level and returns its id.
func (r *Repo) CreateAlertSilence(ctx context.Context, level domain.Level, in domain.AlertSilenceCreate) (string, error) {
	var block, stage *string
	if level == domain.LevelStage {
		stage = &in.Node
	} else {
		block = &in.Node
	}
	enabled := in.Enabled == nil || *in.Enabled
	var id string
	err := r.q.QueryRow(ctx, `
		INSERT INTO ipam.alert_silences (alertname, block_id, stage_id, other_block_id, reason, expires_at, enabled, cidr)
		VALUES ($1, $2::uuid, $3::uuid, $4::uuid, $5, $6, $7, $8::text::cidr) RETURNING id::text`,
		in.Alertname, block, stage, in.OtherNode, in.Reason, in.ExpiresAt, enabled, in.CIDR).Scan(&id)
	return id, mapErr(err)
}

// UpdateAlertSilence writes the editable fields; the caller is recorded as the last editor.
func (r *Repo) UpdateAlertSilence(ctx context.Context, s *domain.AlertSilence) error {
	_, err := r.q.Exec(ctx, `
		UPDATE ipam.alert_silences SET reason = $2, enabled = $3, expires_at = $4,
		       updated_by = coalesce(nullif(current_setting('ipam.actor', true), ''), 'system')
		WHERE id = $1::uuid`, s.ID, s.Reason, s.Enabled, s.ExpiresAt)
	return mapErr(err)
}

func (r *Repo) DeleteAlertSilence(ctx context.Context, id string) error {
	_, err := r.q.Exec(ctx, `DELETE FROM ipam.alert_silences WHERE id = $1::uuid`, id)
	return mapErr(err)
}

// NodeKind reports whether id is a block or a stage.
func (r *Repo) NodeKind(ctx context.Context, id string) (domain.Level, bool, error) {
	var kind string
	err := r.q.QueryRow(ctx, `
		SELECT 'stage' FROM ipam.stages WHERE id = $1::uuid
		UNION ALL SELECT 'block' FROM ipam.ip_blocks WHERE id = $1::uuid`, id).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return domain.Level(kind), err == nil, mapErr(err)
}

// activeSilences are the silences in force now, for the evaluator.
func (r *Repo) activeSilences(ctx context.Context) ([]domain.SilenceRule, error) {
	rows, err := r.q.Query(ctx, `
		SELECT id::text, alertname, coalesce(stage_id, block_id)::text, coalesce(other_block_id::text, ''), cidr::text
		FROM ipam.alert_silences WHERE enabled AND (expires_at IS NULL OR expires_at > now())`)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []domain.SilenceRule
	for rows.Next() {
		var s domain.SilenceRule
		var cidr *string
		if err := rows.Scan(&s.ID, &s.Alertname, &s.Node, &s.OtherNode, &cidr); err != nil {
			return nil, mapErr(err)
		}
		if cidr != nil {
			if s.CIDR, err = netip.ParsePrefix(*cidr); err != nil {
				return nil, err
			}
		}
		out = append(out, s)
	}
	return out, mapErr(rows.Err())
}
