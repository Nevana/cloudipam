-- Back to one ordinary table.
CREATE TABLE ipam.audit_log_plain (
    id            bigint      GENERATED ALWAYS AS IDENTITY,
    occurred_at   timestamptz NOT NULL DEFAULT now(),
    actor         text        NOT NULL,
    request_id    text,
    table_name    text        NOT NULL,
    op            text        NOT NULL,
    row_key       text        NOT NULL,
    old_row       jsonb,
    new_row       jsonb,
    resource_kind text,
    resource_name text,
    org_id        uuid,
    block_id      uuid,
    stage_id      uuid,
    subnetwork_id uuid,
    txid          xid8        NOT NULL DEFAULT pg_current_xact_id()
);
INSERT INTO ipam.audit_log_plain OVERRIDING SYSTEM VALUE
SELECT id, occurred_at, actor, request_id, table_name, op, row_key, old_row, new_row,
       resource_kind, resource_name, org_id, block_id, stage_id, subnetwork_id, txid
FROM ipam.audit_log;
DO $$
BEGIN
    EXECUTE format('ALTER TABLE ipam.audit_log_plain ALTER COLUMN id RESTART WITH %s',
                   coalesce((SELECT max(id) FROM ipam.audit_log_plain), 0) + 1);
END
$$;

DROP FUNCTION ipam.audit_member_name(jsonb);
DROP TABLE ipam.audit_log;
ALTER TABLE ipam.audit_log_plain RENAME TO audit_log;
ALTER SEQUENCE ipam.audit_log_plain_id_seq RENAME TO audit_log_id_seq;
ALTER TABLE ipam.audit_log ADD CONSTRAINT audit_log_pkey PRIMARY KEY (id);
ALTER TABLE ipam.audit_log ADD CONSTRAINT audit_log_op_check CHECK (op IN (
    'INSERT', 'UPDATE', 'DELETE',
    'SIGN_IN', 'SIGN_IN_FAILED', 'SIGN_OUT', 'TOKEN_CREATED', 'TOKEN_REVOKED', 'MFA_ENABLED', 'MFA_RESET'));

CREATE INDEX audit_log_row_idx      ON ipam.audit_log (table_name, row_key, occurred_at DESC);
CREATE INDEX audit_log_occurred_idx ON ipam.audit_log USING brin (occurred_at);
CREATE INDEX audit_log_id_desc_idx  ON ipam.audit_log (id DESC);
CREATE INDEX audit_log_org_idx      ON ipam.audit_log (org_id, id DESC)        WHERE org_id IS NOT NULL;
CREATE INDEX audit_log_block_idx    ON ipam.audit_log (block_id, id DESC)      WHERE block_id IS NOT NULL;
CREATE INDEX audit_log_stage_idx    ON ipam.audit_log (stage_id, id DESC)      WHERE stage_id IS NOT NULL;
CREATE INDEX audit_log_subnet_idx   ON ipam.audit_log (subnetwork_id, id DESC) WHERE subnetwork_id IS NOT NULL;
CREATE INDEX audit_log_actor_idx    ON ipam.audit_log (actor, id DESC);
CREATE INDEX audit_log_kind_idx     ON ipam.audit_log (resource_kind, id DESC);
CREATE INDEX audit_log_request_idx  ON ipam.audit_log (request_id) WHERE request_id IS NOT NULL;
CREATE INDEX audit_log_txid_idx     ON ipam.audit_log (txid, id);

CREATE FUNCTION ipam.audit_member_name(j jsonb) RETURNS text
LANGUAGE sql STABLE
RETURN concat_ws(' / ',
    coalesce((SELECT g.name FROM ipam.groups g WHERE g.id = (j ->> 'group_id')::uuid),
             (SELECT a.resource_name FROM ipam.audit_log a
               WHERE a.resource_kind = 'group' AND a.row_key = j ->> 'group_id' AND a.resource_name IS NOT NULL
               ORDER BY a.id DESC LIMIT 1),
             j ->> 'group_id'),
    coalesce((SELECT u.email FROM ipam.users u WHERE u.id = (j ->> 'user_id')::uuid),
             (SELECT a.resource_name FROM ipam.audit_log a
               WHERE a.resource_kind = 'user' AND a.row_key = j ->> 'user_id' AND a.resource_name IS NOT NULL
               ORDER BY a.id DESC LIMIT 1),
             j ->> 'user_id'));

DROP FUNCTION ipam.audit_ensure_partitions();
DROP FUNCTION ipam.audit_create_partition(date);

-- The 0008 version.
CREATE OR REPLACE FUNCTION ipam.purge_audit() RETURNS bigint
LANGUAGE plpgsql AS $$
DECLARE
    days integer;
    n    bigint;
BEGIN
    SELECT audit_retention_days INTO days FROM ipam.settings WHERE id;
    IF days IS NULL OR days = 0 THEN
        RETURN 0;
    END IF;
    DELETE FROM ipam.audit_log a
     WHERE a.occurred_at < now() - make_interval(days => days)
       AND NOT EXISTS (
           SELECT 1
             FROM ipam.settings s
             JOIN ipam.log_export_cursors c
               ON (c.sink = 'elastic' AND s.elastic_url IS NOT NULL)
               OR (c.sink = 'splunk' AND s.splunk_hec_url IS NOT NULL)
            WHERE s.id AND (a.txid, a.id) > (c.last_txid, c.last_id));
    GET DIAGNOSTICS n = ROW_COUNT;
    RETURN n;
END
$$;
