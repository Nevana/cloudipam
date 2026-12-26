-- 0031_mail: password reset links and alerts by mail (IPAM_SMTP_*).

-- A mailed reset link: single use, one hour, stored only as a hash. The email
-- it went to is kept, so the link dies when the account gets another one.
CREATE TABLE ipam.password_resets (
    token_hash bytea       PRIMARY KEY,
    user_id    uuid        NOT NULL REFERENCES ipam.users (id) ON DELETE CASCADE,
    email      text        NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX password_resets_user_idx ON ipam.password_resets (user_id);

ALTER TABLE ipam.audit_log DROP CONSTRAINT audit_log_op_check;
ALTER TABLE ipam.audit_log ADD CONSTRAINT audit_log_op_check CHECK (op IN (
    'INSERT', 'UPDATE', 'DELETE',
    'SIGN_IN', 'SIGN_IN_FAILED', 'SIGN_OUT', 'TOKEN_CREATED', 'TOKEN_REVOKED', 'MFA_ENABLED', 'MFA_RESET', 'PASSWORD_RESET',
    'ALERT_FIRING', 'ALERT_RESOLVED', 'ALERT_SILENCED', 'ALERT_UNSILENCED'));

-- An email target has recipients instead of a URL variable.
ALTER TABLE ipam.webhook_targets ADD COLUMN recipients text[] NOT NULL DEFAULT '{}';
ALTER TABLE ipam.webhook_targets DROP CONSTRAINT webhook_targets_kind_check;
ALTER TABLE ipam.webhook_targets ADD CONSTRAINT webhook_targets_kind_check CHECK (kind IN ('slack', 'teams', 'json', 'email'));
ALTER TABLE ipam.webhook_targets DROP CONSTRAINT webhook_targets_url_env_check;
ALTER TABLE ipam.webhook_targets ADD CONSTRAINT webhook_targets_url_env_check
    CHECK (CASE WHEN kind = 'email' THEN url_env = '' ELSE url_env ~ '^IPAM_WEBHOOK_[A-Z0-9_]{1,115}$' END);
ALTER TABLE ipam.webhook_targets ADD CONSTRAINT webhook_targets_recipients_check
    CHECK (CASE WHEN kind = 'email' THEN cardinality(recipients) BETWEEN 1 AND 50 ELSE cardinality(recipients) = 0 END);
