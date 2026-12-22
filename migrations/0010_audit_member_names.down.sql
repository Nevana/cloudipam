-- Back to unnamed membership events (0006's trigger).
CREATE OR REPLACE FUNCTION ipam.audit_row() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    old_j jsonb := CASE WHEN TG_OP <> 'INSERT' THEN to_jsonb(OLD) - 'password_hash' END;
    new_j jsonb := CASE WHEN TG_OP <> 'DELETE' THEN to_jsonb(NEW) - 'password_hash' END;
    j     jsonb := coalesce(new_j, old_j);
    kind  text  := ipam.audit_kind(TG_TABLE_NAME);
    noise text[] := ARRAY['updated_at', 'revision', 'last_login_at'];
    p     record;
    o uuid; b uuid; s uuid; n uuid;
BEGIN
    -- A sign-in only bumps last_login_at; it is logged as SIGN_IN instead.
    IF TG_OP = 'UPDATE' AND (old_j - noise) = (new_j - noise) THEN
        RETURN NULL;
    END IF;

    CASE kind
    WHEN 'org' THEN
        o := (j ->> 'id')::uuid;
    WHEN 'block' THEN
        o := (j ->> 'org_id')::uuid; b := (j ->> 'id')::uuid;
    WHEN 'stage' THEN
        p := ipam.audit_path('block', (j ->> 'block_id')::uuid);
        o := p.org_id; b := (j ->> 'block_id')::uuid; s := (j ->> 'id')::uuid;
    WHEN 'subnetwork' THEN
        p := ipam.audit_path('stage', (j ->> 'stage_id')::uuid);
        o := p.org_id; b := p.block_id; s := (j ->> 'stage_id')::uuid; n := (j ->> 'id')::uuid;
    WHEN 'secondary_range' THEN
        p := ipam.audit_path('subnetwork', (j ->> 'subnetwork_id')::uuid);
        o := p.org_id; b := p.block_id; s := p.stage_id; n := (j ->> 'subnetwork_id')::uuid;
    WHEN 'iam_binding' THEN
        p := CASE
            WHEN j ->> 'org_id' IS NOT NULL        THEN ipam.audit_path('org', (j ->> 'org_id')::uuid)
            WHEN j ->> 'block_id' IS NOT NULL      THEN ipam.audit_path('block', (j ->> 'block_id')::uuid)
            WHEN j ->> 'stage_id' IS NOT NULL      THEN ipam.audit_path('stage', (j ->> 'stage_id')::uuid)
            WHEN j ->> 'subnetwork_id' IS NOT NULL THEN ipam.audit_path('subnetwork', (j ->> 'subnetwork_id')::uuid)
            ELSE ipam.audit_path('org', NULL) END;
        o := p.org_id; b := p.block_id; s := p.stage_id; n := p.subnetwork_id;
    ELSE
        NULL;
    END CASE;

    INSERT INTO ipam.audit_log (actor, request_id, table_name, op, row_key, old_row, new_row,
                                resource_kind, resource_name, org_id, block_id, stage_id, subnetwork_id)
    VALUES (
        coalesce(nullif(current_setting('ipam.actor', true), ''), 'system'),
        nullif(current_setting('ipam.request_id', true), ''),
        TG_TABLE_NAME,
        TG_OP,
        coalesce(j ->> 'id', j ->> 'slug', concat_ws('/', j ->> 'group_id', j ->> 'user_id', j ->> 'external_group')),
        old_j,
        new_j,
        kind,
        coalesce(j ->> 'name', j ->> 'stage_type', j ->> 'email', j ->> 'role', j ->> 'display_name', j ->> 'slug',
                 j ->> 'external_group', CASE WHEN kind = 'settings' THEN 'global settings' END),
        o, b, s, n
    );
    RETURN NULL;
END
$$;

UPDATE ipam.audit_log SET resource_name = NULL WHERE resource_kind = 'group_member';
DROP FUNCTION ipam.audit_member_name(jsonb);
