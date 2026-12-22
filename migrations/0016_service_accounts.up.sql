-- 0016_service_accounts: automation principals. A service account is a local
-- user row flagged is_service_account: it cannot sign in (no password), is never
-- a super admin and cannot be a group member. Its API tokens are ordinary
-- sessions of kind api_token, and IAM bindings use its user_id.
ALTER TABLE ipam.users ADD COLUMN is_service_account boolean NOT NULL DEFAULT false;
ALTER TABLE ipam.users ADD CONSTRAINT users_service_shape
    CHECK (NOT is_service_account OR (provider = 'local' AND password_hash IS NULL AND NOT is_super_admin));

CREATE FUNCTION ipam.refuse_service_group_member() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM ipam.users WHERE id = NEW.user_id AND is_service_account) THEN
        RAISE EXCEPTION 'service accounts cannot be group members' USING ERRCODE = 'IP006', TABLE = 'group_members';
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER group_members_no_service_accounts BEFORE INSERT OR UPDATE ON ipam.group_members
    FOR EACH ROW EXECUTE FUNCTION ipam.refuse_service_group_member();
