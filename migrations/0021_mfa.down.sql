DELETE FROM ipam.audit_log WHERE op IN ('MFA_ENABLED', 'MFA_RESET');
ALTER TABLE ipam.audit_log DROP CONSTRAINT audit_log_op_check;
ALTER TABLE ipam.audit_log ADD CONSTRAINT audit_log_op_check CHECK (op IN (
    'INSERT', 'UPDATE', 'DELETE',
    'SIGN_IN', 'SIGN_IN_FAILED', 'SIGN_OUT', 'TOKEN_CREATED', 'TOKEN_REVOKED'));
ALTER TABLE ipam.settings DROP COLUMN require_mfa_local_admins;
DROP TABLE ipam.mfa_challenges;
DROP TABLE ipam.mfa_recovery_codes;
DROP TABLE ipam.user_mfa;
