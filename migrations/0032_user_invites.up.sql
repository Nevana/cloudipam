-- 0032_user_invites: a super admin invites a local user by mail instead of
-- passing on a first password. The link itself is a row in password_resets.

-- Set while an invitation is open; NULL once the user has a password.
ALTER TABLE ipam.users ADD COLUMN invite_expires_at timestamptz;
ALTER TABLE ipam.users ADD CONSTRAINT users_invite_shape
    CHECK (invite_expires_at IS NULL OR (provider = 'local' AND password_hash IS NULL AND NOT is_service_account));

-- How long an invitation is valid.
ALTER TABLE ipam.settings
    ADD COLUMN invite_valid_hours integer NOT NULL DEFAULT 24
        CONSTRAINT settings_invite_valid_hours CHECK (invite_valid_hours BETWEEN 1 AND 720);
