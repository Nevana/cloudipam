-- 0018_custom_roles: super admins can create roles from single permissions.
-- The database refuses unknown permissions and any change to a built-in role
-- (SQLSTATE IP007); custom roles are named roles/custom.<name>. Keep the list in
-- step with domain.AllPermissions.
ALTER TABLE ipam.roles ADD CONSTRAINT roles_known_permissions CHECK (
    cardinality(permissions) >= 1 AND permissions <@ ARRAY[
    'ipam.iam.getPolicy', 'ipam.iam.setPolicy', 'ipam.audit.list',
    'ipam.orgs.get', 'ipam.orgs.create', 'ipam.orgs.update',
    'ipam.orgs.delete', 'ipam.blocks.get', 'ipam.blocks.create',
    'ipam.blocks.update', 'ipam.blocks.delete', 'ipam.stages.get',
    'ipam.stages.create', 'ipam.stages.update', 'ipam.stages.delete',
    'ipam.subnetworks.get', 'ipam.subnetworks.create', 'ipam.subnetworks.update',
    'ipam.subnetworks.delete', 'ipam.secondaryRanges.get', 'ipam.secondaryRanges.create',
    'ipam.secondaryRanges.update', 'ipam.secondaryRanges.delete']::text[]);
ALTER TABLE ipam.roles ADD CONSTRAINT roles_custom_id CHECK (builtin OR id ~ '^roles/custom\.[a-z0-9][a-z0-9-]{0,62}$');

CREATE FUNCTION ipam.refuse_builtin_role_change() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.builtin THEN
        RAISE EXCEPTION 'built-in roles cannot be changed or deleted' USING ERRCODE = 'IP007', TABLE = 'roles';
    END IF;
    RETURN CASE TG_OP WHEN 'DELETE' THEN OLD ELSE NEW END;
END
$$;
CREATE TRIGGER roles_builtin_immutable BEFORE UPDATE OR DELETE ON ipam.roles
    FOR EACH ROW EXECUTE FUNCTION ipam.refuse_builtin_role_change();

CREATE OR REPLACE FUNCTION ipam.audit_kind(tbl text) RETURNS text
LANGUAGE sql IMMUTABLE
RETURN CASE tbl
    WHEN 'orgs'               THEN 'org'
    WHEN 'ip_blocks'          THEN 'block'
    WHEN 'stages'             THEN 'stage'
    WHEN 'subnetworks'        THEN 'subnetwork'
    WHEN 'secondary_ranges'   THEN 'secondary_range'
    WHEN 'iam_bindings'       THEN 'iam_binding'
    WHEN 'users'              THEN 'user'
    WHEN 'groups'             THEN 'group'
    WHEN 'group_members'      THEN 'group_member'
    WHEN 'group_mappings'     THEN 'group_mapping'
    WHEN 'identity_providers' THEN 'identity_provider'
    WHEN 'hyperscalers'       THEN 'hyperscaler'
    WHEN 'stage_types'        THEN 'stage_type'
    WHEN 'subnet_types'       THEN 'subnet_type'
    WHEN 'settings'           THEN 'settings'
    WHEN 'roles'              THEN 'role'
    ELSE tbl END;

CREATE TRIGGER roles_audit AFTER INSERT OR UPDATE OR DELETE ON ipam.roles
    FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
