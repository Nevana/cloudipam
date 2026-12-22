-- 0015_deletion_protection: orgs, blocks and stages can be protected from
-- deletion. The trigger also blocks deletes that cascade from a parent
-- (SQLSTATE IP005); turn the flag off first.
ALTER TABLE ipam.orgs      ADD COLUMN deletion_protection boolean NOT NULL DEFAULT false;
ALTER TABLE ipam.ip_blocks ADD COLUMN deletion_protection boolean NOT NULL DEFAULT false;
ALTER TABLE ipam.stages    ADD COLUMN deletion_protection boolean NOT NULL DEFAULT false;

CREATE FUNCTION ipam.refuse_protected_delete() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.deletion_protection THEN
        RAISE EXCEPTION 'deletion protection is on' USING ERRCODE = 'IP005', TABLE = TG_TABLE_NAME;
    END IF;
    RETURN OLD;
END
$$;

CREATE TRIGGER orgs_protected_delete      BEFORE DELETE ON ipam.orgs      FOR EACH ROW EXECUTE FUNCTION ipam.refuse_protected_delete();
CREATE TRIGGER ip_blocks_protected_delete BEFORE DELETE ON ipam.ip_blocks FOR EACH ROW EXECUTE FUNCTION ipam.refuse_protected_delete();
CREATE TRIGGER stages_protected_delete    BEFORE DELETE ON ipam.stages    FOR EACH ROW EXECUTE FUNCTION ipam.refuse_protected_delete();
