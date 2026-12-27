-- Email targets go: the version before cannot deliver them.
DELETE FROM ipam.webhook_targets WHERE kind = 'email';
ALTER TABLE ipam.webhook_targets DROP CONSTRAINT webhook_targets_recipients_check;
ALTER TABLE ipam.webhook_targets DROP CONSTRAINT webhook_targets_url_env_check;
ALTER TABLE ipam.webhook_targets ADD CONSTRAINT webhook_targets_url_env_check CHECK (url_env ~ '^IPAM_WEBHOOK_[A-Z0-9_]{1,115}$');
ALTER TABLE ipam.webhook_targets DROP CONSTRAINT webhook_targets_kind_check;
ALTER TABLE ipam.webhook_targets ADD CONSTRAINT webhook_targets_kind_check CHECK (kind IN ('slack', 'teams', 'json'));
ALTER TABLE ipam.webhook_targets DROP COLUMN recipients;

DELETE FROM ipam.audit_log WHERE op = 'PASSWORD_RESET';
ALTER TABLE ipam.audit_log DROP CONSTRAINT audit_log_op_check;
ALTER TABLE ipam.audit_log ADD CONSTRAINT audit_log_op_check CHECK (op IN (
    'INSERT', 'UPDATE', 'DELETE',
    'SIGN_IN', 'SIGN_IN_FAILED', 'SIGN_OUT', 'TOKEN_CREATED', 'TOKEN_REVOKED', 'MFA_ENABLED', 'MFA_RESET',
    'ALERT_FIRING', 'ALERT_RESOLVED', 'ALERT_SILENCED', 'ALERT_UNSILENCED'));

DROP TABLE ipam.password_resets;
