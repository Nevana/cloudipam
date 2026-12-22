UPDATE ipam.roles SET permissions = array_remove(permissions, 'ipam.audit.list') WHERE builtin;
DROP FUNCTION IF EXISTS ipam.purge_audit();
ALTER TABLE ipam.settings DROP COLUMN IF EXISTS audit_retention_days;

-- Restore the 0005 audit function.
CREATE OR REPLACE FUNCTION ipam.audit_row() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    old_j jsonb := CASE WHEN TG_OP <> 'INSERT' THEN to_jsonb(OLD) - 'password_hash' END;
    new_j jsonb := CASE WHEN TG_OP <> 'DELETE' THEN to_jsonb(NEW) - 'password_hash' END;
    j     jsonb := coalesce(new_j, old_j);
BEGIN
    INSERT INTO ipam.audit_log (actor, request_id, table_name, op, row_key, old_row, new_row)
    VALUES (
        coalesce(nullif(current_setting('ipam.actor', true), ''), 'system'),
        nullif(current_setting('ipam.request_id', true), ''),
        TG_TABLE_NAME, TG_OP,
        coalesce(j ->> 'id', j ->> 'slug', concat_ws('/', j ->> 'group_id', j ->> 'user_id')),
        old_j, new_j);
    RETURN NULL;
END
$$;
DROP FUNCTION IF EXISTS ipam.audit_path(text, uuid);
DROP FUNCTION IF EXISTS ipam.audit_kind(text);

DELETE FROM ipam.audit_log WHERE op NOT IN ('INSERT', 'UPDATE', 'DELETE');
ALTER TABLE ipam.audit_log DROP CONSTRAINT audit_log_op_check;
ALTER TABLE ipam.audit_log ADD CONSTRAINT audit_log_op_check CHECK (op IN ('INSERT', 'UPDATE', 'DELETE'));

DROP INDEX IF EXISTS ipam.audit_log_request_idx;
DROP INDEX IF EXISTS ipam.audit_log_kind_idx;
DROP INDEX IF EXISTS ipam.audit_log_actor_idx;
DROP INDEX IF EXISTS ipam.audit_log_subnet_idx;
DROP INDEX IF EXISTS ipam.audit_log_stage_idx;
DROP INDEX IF EXISTS ipam.audit_log_block_idx;
DROP INDEX IF EXISTS ipam.audit_log_org_idx;
DROP INDEX IF EXISTS ipam.audit_log_id_desc_idx;
ALTER TABLE ipam.audit_log
    DROP COLUMN IF EXISTS subnetwork_id,
    DROP COLUMN IF EXISTS stage_id,
    DROP COLUMN IF EXISTS block_id,
    DROP COLUMN IF EXISTS org_id,
    DROP COLUMN IF EXISTS resource_name,
    DROP COLUMN IF EXISTS resource_kind;
