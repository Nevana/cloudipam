-- Invited users stay, without a password; their links work as password resets until they expire.
ALTER TABLE ipam.users DROP CONSTRAINT users_invite_shape;
ALTER TABLE ipam.users DROP COLUMN invite_expires_at;
ALTER TABLE ipam.settings DROP COLUMN invite_valid_hours;
