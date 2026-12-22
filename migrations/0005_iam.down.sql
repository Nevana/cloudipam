DROP TRIGGER IF EXISTS iam_bindings_audit       ON ipam.iam_bindings;
DROP TRIGGER IF EXISTS group_mappings_audit     ON ipam.group_mappings;
DROP TRIGGER IF EXISTS group_members_audit      ON ipam.group_members;
DROP TRIGGER IF EXISTS groups_audit             ON ipam.groups;
DROP TRIGGER IF EXISTS users_audit              ON ipam.users;
DROP TRIGGER IF EXISTS identity_providers_audit ON ipam.identity_providers;
DROP TRIGGER IF EXISTS users_keep_super_admin   ON ipam.users;
DROP FUNCTION IF EXISTS ipam.enforce_super_admin_exists();
DROP TABLE IF EXISTS ipam.oidc_states;
DROP TABLE IF EXISTS ipam.sessions;
DROP VIEW  IF EXISTS ipam.node_paths;
DROP TABLE IF EXISTS ipam.iam_bindings;
DROP TABLE IF EXISTS ipam.roles;
DROP TABLE IF EXISTS ipam.group_mappings;
DROP TABLE IF EXISTS ipam.group_members;
DROP TABLE IF EXISTS ipam.groups;
DROP TABLE IF EXISTS ipam.users;
DROP TABLE IF EXISTS ipam.identity_providers;

-- Restore the 0004 audit function (no secret redaction needed without users).
CREATE OR REPLACE FUNCTION ipam.audit_row() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    old_j jsonb := CASE WHEN TG_OP <> 'INSERT' THEN to_jsonb(OLD) END;
    new_j jsonb := CASE WHEN TG_OP <> 'DELETE' THEN to_jsonb(NEW) END;
    j     jsonb := coalesce(new_j, old_j);
BEGIN
    INSERT INTO ipam.audit_log (actor, request_id, table_name, op, row_key, old_row, new_row)
    VALUES (
        coalesce(nullif(current_setting('ipam.actor', true), ''), 'system'),
        nullif(current_setting('ipam.request_id', true), ''),
        TG_TABLE_NAME, TG_OP, coalesce(j ->> 'id', j ->> 'slug'), old_j, new_j);
    RETURN NULL;
END
$$;
