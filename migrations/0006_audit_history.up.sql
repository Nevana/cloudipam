-- 0006_audit_history: make the audit log queryable as change history.
--
-- Every event now records which resource it is about (resource_kind,
-- resource_name) and where that resource sits in the hierarchy (org_id …
-- subnetwork_id, the node itself included). The ancestry is captured at write
-- time, so the history of a deleted subnetwork still belongs to its stage, and
-- IAM inheritance can be applied to events with plain id comparisons.

ALTER TABLE ipam.audit_log
    ADD COLUMN resource_kind text,
    ADD COLUMN resource_name text,
    ADD COLUMN org_id        uuid,
    ADD COLUMN block_id      uuid,
    ADD COLUMN stage_id      uuid,
    ADD COLUMN subnetwork_id uuid;

-- Security events written by the service itself (not by triggers).
ALTER TABLE ipam.audit_log DROP CONSTRAINT audit_log_op_check;
ALTER TABLE ipam.audit_log ADD CONSTRAINT audit_log_op_check CHECK (op IN (
    'INSERT', 'UPDATE', 'DELETE',
    'SIGN_IN', 'SIGN_IN_FAILED', 'SIGN_OUT', 'TOKEN_CREATED', 'TOKEN_REVOKED'));

CREATE INDEX audit_log_id_desc_idx   ON ipam.audit_log (id DESC);
CREATE INDEX audit_log_org_idx       ON ipam.audit_log (org_id, id DESC)        WHERE org_id IS NOT NULL;
CREATE INDEX audit_log_block_idx     ON ipam.audit_log (block_id, id DESC)      WHERE block_id IS NOT NULL;
CREATE INDEX audit_log_stage_idx     ON ipam.audit_log (stage_id, id DESC)      WHERE stage_id IS NOT NULL;
CREATE INDEX audit_log_subnet_idx    ON ipam.audit_log (subnetwork_id, id DESC) WHERE subnetwork_id IS NOT NULL;
CREATE INDEX audit_log_actor_idx     ON ipam.audit_log (actor, id DESC);
CREATE INDEX audit_log_kind_idx      ON ipam.audit_log (resource_kind, id DESC);
CREATE INDEX audit_log_request_idx   ON ipam.audit_log (request_id) WHERE request_id IS NOT NULL;

-- Kind of resource per audited table.
CREATE FUNCTION ipam.audit_kind(tbl text) RETURNS text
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

-- Path (inclusive) of a hierarchy node: from the live tables, or, when the node
-- is already gone (cascading deletes), from its most recent audit event.
CREATE FUNCTION ipam.audit_path(kind text, node uuid,
    OUT org_id uuid, OUT block_id uuid, OUT stage_id uuid, OUT subnetwork_id uuid)
LANGUAGE plpgsql STABLE AS $$
BEGIN
    IF node IS NULL THEN
        RETURN;
    END IF;
    SELECT np.org_id, np.block_id, np.stage_id, np.subnetwork_id
      INTO org_id, block_id, stage_id, subnetwork_id
      FROM ipam.node_paths np WHERE np.kind = audit_path.kind AND np.node_id = node;
    IF FOUND THEN
        RETURN;
    END IF;
    SELECT a.org_id, a.block_id, a.stage_id, a.subnetwork_id
      INTO org_id, block_id, stage_id, subnetwork_id
      FROM ipam.audit_log a
     WHERE a.resource_kind = audit_path.kind AND a.row_key = node::text AND a.org_id IS NOT NULL
     ORDER BY a.id DESC LIMIT 1;
END
$$;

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

-- Backfill existing events.
UPDATE ipam.audit_log
SET resource_kind = ipam.audit_kind(table_name),
    resource_name = coalesce(coalesce(new_row, old_row) ->> 'name', coalesce(new_row, old_row) ->> 'stage_type',
                             coalesce(new_row, old_row) ->> 'email', coalesce(new_row, old_row) ->> 'role',
                             coalesce(new_row, old_row) ->> 'display_name', coalesce(new_row, old_row) ->> 'slug',
                             CASE WHEN table_name = 'settings' THEN 'global settings' END);
UPDATE ipam.audit_log a
SET org_id = np.org_id, block_id = np.block_id, stage_id = np.stage_id, subnetwork_id = np.subnetwork_id
FROM ipam.node_paths np
WHERE a.resource_kind IN ('org', 'block', 'stage', 'subnetwork') AND np.kind = a.resource_kind AND np.node_id::text = a.row_key;
UPDATE ipam.audit_log a
SET org_id = np.org_id, block_id = np.block_id, stage_id = np.stage_id, subnetwork_id = np.subnetwork_id
FROM ipam.node_paths np
WHERE a.resource_kind = 'secondary_range' AND np.kind = 'subnetwork'
  AND np.node_id::text = coalesce(a.new_row, a.old_row) ->> 'subnetwork_id';

-- ─── Retention ──────────────────────────────────────────────────────────────
ALTER TABLE ipam.settings
    ADD COLUMN audit_retention_days integer NOT NULL DEFAULT 400
        CHECK (audit_retention_days BETWEEN 0 AND 3650);

-- Deletes events older than the retention period (0 = keep forever).
CREATE FUNCTION ipam.purge_audit() RETURNS bigint
LANGUAGE plpgsql AS $$
DECLARE
    days integer;
    n    bigint;
BEGIN
    SELECT audit_retention_days INTO days FROM ipam.settings WHERE id;
    IF days IS NULL OR days = 0 THEN
        RETURN 0;
    END IF;
    DELETE FROM ipam.audit_log WHERE occurred_at < now() - make_interval(days => days);
    GET DIAGNOSTICS n = ROW_COUNT;
    RETURN n;
END
$$;

-- ─── Permission to read history ─────────────────────────────────────────────
UPDATE ipam.roles SET permissions = permissions || ARRAY['ipam.audit.list']
WHERE builtin AND NOT ('ipam.audit.list' = ANY (permissions));
