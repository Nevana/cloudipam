package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// MFA is a user's authenticator secret, still sealed.
type MFA struct {
	SecretEnc []byte
	Confirmed bool
	LastStep  int64
}

// GetMFA returns the user's authenticator, or nil when none was started.
func (r *Repo) GetMFA(ctx context.Context, userID string) (*MFA, error) {
	var m MFA
	err := r.q.QueryRow(ctx, `SELECT secret_enc, confirmed, last_step FROM ipam.user_mfa WHERE user_id = $1::uuid`, userID).
		Scan(&m.SecretEnc, &m.Confirmed, &m.LastStep)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &m, mapErr(err)
}

// StartMFA stores a new, unconfirmed secret in place of an earlier unconfirmed
// one. It reports false when a confirmed authenticator exists.
func (r *Repo) StartMFA(ctx context.Context, userID string, secretEnc []byte) (bool, error) {
	tag, err := r.q.Exec(ctx, `
		INSERT INTO ipam.user_mfa (user_id, secret_enc) VALUES ($1::uuid, $2)
		ON CONFLICT (user_id) DO UPDATE SET secret_enc = EXCLUDED.secret_enc, last_step = 0, created_at = now()
		WHERE NOT ipam.user_mfa.confirmed`, userID, secretEnc)
	return tag.RowsAffected() == 1, mapErr(err)
}

// ConfirmMFA turns the authenticator on and replaces the recovery codes.
func (r *Repo) ConfirmMFA(ctx context.Context, userID string, step int64, hashes [][]byte) error {
	if _, err := r.q.Exec(ctx, `UPDATE ipam.user_mfa SET confirmed = true, last_step = $2 WHERE user_id = $1::uuid`, userID, step); err != nil {
		return mapErr(err)
	}
	if _, err := r.q.Exec(ctx, `DELETE FROM ipam.mfa_recovery_codes WHERE user_id = $1::uuid`, userID); err != nil {
		return mapErr(err)
	}
	for _, h := range hashes {
		if _, err := r.q.Exec(ctx, `INSERT INTO ipam.mfa_recovery_codes (user_id, code_hash) VALUES ($1::uuid, $2)`, userID, h); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

// AdvanceMFAStep records an accepted step; false means it was used already.
func (r *Repo) AdvanceMFAStep(ctx context.Context, userID string, step int64) (bool, error) {
	tag, err := r.q.Exec(ctx, `UPDATE ipam.user_mfa SET last_step = $2 WHERE user_id = $1::uuid AND confirmed AND last_step < $2`, userID, step)
	return tag.RowsAffected() == 1, mapErr(err)
}

// UseRecoveryCode spends a recovery code; false means unknown or already used.
func (r *Repo) UseRecoveryCode(ctx context.Context, userID string, hash []byte) (bool, error) {
	tag, err := r.q.Exec(ctx, `
		UPDATE ipam.mfa_recovery_codes SET used_at = now()
		WHERE user_id = $1::uuid AND code_hash = $2 AND used_at IS NULL`, userID, hash)
	return tag.RowsAffected() == 1, mapErr(err)
}

// RecoveryCodesLeft counts the unused codes.
func (r *Repo) RecoveryCodesLeft(ctx context.Context, userID string) (int, error) {
	var n int
	err := r.q.QueryRow(ctx, `SELECT count(*) FROM ipam.mfa_recovery_codes WHERE user_id = $1::uuid AND used_at IS NULL`, userID).Scan(&n)
	return n, mapErr(err)
}

// DeleteMFA removes the authenticator and its recovery codes; false when there was none.
func (r *Repo) DeleteMFA(ctx context.Context, userID string) (bool, error) {
	tag, err := r.q.Exec(ctx, `DELETE FROM ipam.user_mfa WHERE user_id = $1::uuid`, userID)
	if err != nil {
		return false, mapErr(err)
	}
	_, err = r.q.Exec(ctx, `DELETE FROM ipam.mfa_recovery_codes WHERE user_id = $1::uuid`, userID)
	return tag.RowsAffected() == 1, mapErr(err)
}

func (r *Repo) CreateMFAChallenge(ctx context.Context, hash []byte, userID string, expires time.Time) error {
	_, err := r.q.Exec(ctx, `INSERT INTO ipam.mfa_challenges (token_hash, user_id, expires_at) VALUES ($1, $2::uuid, $3)`, hash, userID, expires)
	return mapErr(err)
}

// TakeMFAChallenge consumes a challenge and returns its user, or "" when it is unknown or expired.
func (r *Repo) TakeMFAChallenge(ctx context.Context, hash []byte) (string, error) {
	var id string
	err := r.q.QueryRow(ctx, `DELETE FROM ipam.mfa_challenges WHERE token_hash = $1 AND expires_at > now() RETURNING user_id::text`, hash).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, mapErr(err)
}

// RequireMFAForLocalAdmins reads the policy setting.
func (r *Repo) RequireMFAForLocalAdmins(ctx context.Context) (bool, error) {
	var on bool
	err := r.q.QueryRow(ctx, `SELECT require_mfa_local_admins FROM ipam.settings WHERE id`).Scan(&on)
	return on, mapErr(err)
}

// MFAChallengeUser returns the user a live challenge belongs to, or "" when it is unknown or expired.
func (r *Repo) MFAChallengeUser(ctx context.Context, hash []byte) (string, error) {
	var id string
	err := r.q.QueryRow(ctx, `SELECT user_id::text FROM ipam.mfa_challenges WHERE token_hash = $1 AND expires_at > now()`, hash).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, mapErr(err)
}
