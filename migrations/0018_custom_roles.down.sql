DROP TRIGGER roles_audit ON ipam.roles;
DROP TRIGGER roles_builtin_immutable ON ipam.roles;
DROP FUNCTION ipam.refuse_builtin_role_change();
DELETE FROM ipam.roles WHERE NOT builtin;
ALTER TABLE ipam.roles DROP CONSTRAINT roles_custom_id;
ALTER TABLE ipam.roles DROP CONSTRAINT roles_known_permissions;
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
    ELSE tbl END;
