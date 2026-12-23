package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Helpers for the IAM objects the deployment declares (IPAM_MANAGED_IAM).
// Each writes only what differs, so the audit log shows real changes.

// LockManagedIAM serialises the replicas that apply IPAM_MANAGED_IAM at startup.
func (r *Repo) LockManagedIAM(ctx context.Context) error {
	_, err := r.q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ipam.managed-iam'))`)
	return mapErr(err)
}

// GroupIDByName returns the group's id, or "" when there is none.
func (r *Repo) GroupIDByName(ctx context.Context, name string) (string, error) {
	var id string
	err := r.q.QueryRow(ctx, `SELECT id::text FROM ipam.groups WHERE name = $1`, name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, mapErr(err)
}

// ServiceAccountIDByEmail returns the service account's id, or "" when there is none.
func (r *Repo) ServiceAccountIDByEmail(ctx context.Context, email string) (string, error) {
	var id string
	err := r.q.QueryRow(ctx, `SELECT id::text FROM ipam.users WHERE provider = 'local' AND is_service_account AND lower(email) = lower($1)`,
		email).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, mapErr(err)
}

// SyncMappings makes a group's IdP mappings exactly providers[i]/groups[i].
func (r *Repo) SyncMappings(ctx context.Context, groupID string, providers, groups []string) error {
	if _, err := r.q.Exec(ctx, `
		DELETE FROM ipam.group_mappings m WHERE m.group_id = $1::uuid
		AND (m.provider::text, m.external_group) NOT IN (SELECT * FROM unnest($2::text[], $3::text[]))`,
		groupID, providers, groups); err != nil {
		return mapErr(err)
	}
	_, err := r.q.Exec(ctx, `
		INSERT INTO ipam.group_mappings (group_id, provider, external_group)
		SELECT $1::uuid, p, g FROM unnest($2::text[], $3::text[]) AS x(p, g) ON CONFLICT DO NOTHING`,
		groupID, providers, groups)
	return mapErr(err)
}

// SyncRootRoles makes the root bindings of one principal (col user_id or
// group_id) exactly roles.
func (r *Repo) SyncRootRoles(ctx context.Context, col, principalID string, roles []string) error {
	if col != "user_id" && col != "group_id" {
		return errors.New("SyncRootRoles: bad column " + col)
	}
	root := `num_nonnulls(org_id, block_id, stage_id, subnetwork_id) = 0`
	if _, err := r.q.Exec(ctx, `DELETE FROM ipam.iam_bindings WHERE `+root+` AND `+col+` = $1::uuid AND NOT (role = ANY($2::text[]))`,
		principalID, roles); err != nil {
		return mapErr(err)
	}
	_, err := r.q.Exec(ctx, `
		INSERT INTO ipam.iam_bindings (role, `+col+`)
		SELECT x, $1::uuid FROM unnest($2::text[]) AS x
		WHERE NOT EXISTS (SELECT 1 FROM ipam.iam_bindings b WHERE `+root+` AND b.`+col+` = $1::uuid AND b.role = x)`,
		principalID, roles)
	return mapErr(err)
}

// SyncManagedToken makes hash the one live API token called name of the
// user: other live tokens with that name are revoked (a rotated Secret),
// and the token is created, or its expiry pushed out and a revocation
// undone, since the deployment owns it. created reports a new token.
func (r *Repo) SyncManagedToken(ctx context.Context, userID, name string, hash []byte, expires time.Time) (created bool, err error) {
	if _, err := r.q.Exec(ctx, `
		UPDATE ipam.sessions SET revoked_at = now()
		WHERE user_id = $1::uuid AND kind = 'api_token' AND name = $2 AND revoked_at IS NULL AND token_hash <> $3`,
		userID, name, hash); err != nil {
		return false, mapErr(err)
	}
	tag, err := r.q.Exec(ctx, `
		UPDATE ipam.sessions SET expires_at = $3, revoked_at = NULL
		WHERE user_id = $1::uuid AND kind = 'api_token' AND token_hash = $2`, userID, hash, expires)
	if err != nil || tag.RowsAffected() > 0 {
		return false, mapErr(err)
	}
	_, err = r.CreateSession(ctx, userID, "api_token", &name, "", hash, expires)
	return err == nil, err
}
