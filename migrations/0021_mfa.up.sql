-- 0021_mfa: TOTP as a second factor for local users. The secret is stored
-- encrypted (IPAM_MFA_KEY); recovery codes and sign-in challenges only as hashes.
CREATE TABLE ipam.user_mfa (
    user_id    uuid        PRIMARY KEY REFERENCES ipam.users (id) ON DELETE CASCADE,
    secret_enc bytea       NOT NULL,
    confirmed  boolean     NOT NULL DEFAULT false,
    last_step  bigint      NOT NULL DEFAULT 0, -- the last accepted 30 s step: a code works once
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ipam.mfa_recovery_codes (
    user_id   uuid  NOT NULL REFERENCES ipam.users (id) ON DELETE CASCADE,
    code_hash bytea NOT NULL,
    used_at   timestamptz,
    PRIMARY KEY (user_id, code_hash)
);

-- Between the password and the code: single use, five minutes.
CREATE TABLE ipam.mfa_challenges (
    token_hash bytea       PRIMARY KEY,
    user_id    uuid        NOT NULL REFERENCES ipam.users (id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);

ALTER TABLE ipam.settings ADD COLUMN require_mfa_local_admins boolean NOT NULL DEFAULT false;

ALTER TABLE ipam.audit_log DROP CONSTRAINT audit_log_op_check;
ALTER TABLE ipam.audit_log ADD CONSTRAINT audit_log_op_check CHECK (op IN (
    'INSERT', 'UPDATE', 'DELETE',
    'SIGN_IN', 'SIGN_IN_FAILED', 'SIGN_OUT', 'TOKEN_CREATED', 'TOKEN_REVOKED', 'MFA_ENABLED', 'MFA_RESET'));
