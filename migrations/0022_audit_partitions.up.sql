-- 0022_audit_partitions: partition the audit log by month.
--
-- Old months are dropped as whole tables instead of row by row, so retention
-- causes no bloat and a very large log does not slow backups or the export.
-- Columns, indexes and the (txid, id) export order are unchanged; the primary
-- key becomes (id, occurred_at) because a partitioned key must include the
-- partition column. Ids still come from one sequence, and the id index on every
-- partition keeps GET /v1/audit/{id} fast.

-- An SQL function is bound to the table it reads; it is created again below.
DROP FUNCTION ipam.audit_member_name(jsonb);

ALTER TABLE ipam.audit_log RENAME TO audit_log_old;
ALTER TABLE ipam.audit_log_old DROP CONSTRAINT audit_log_pkey;
DROP INDEX ipam.audit_log_row_idx, ipam.audit_log_occurred_idx, ipam.audit_log_id_desc_idx,
           ipam.audit_log_org_idx, ipam.audit_log_block_idx, ipam.audit_log_stage_idx,
           ipam.audit_log_subnet_idx, ipam.audit_log_actor_idx, ipam.audit_log_kind_idx,
           ipam.audit_log_request_idx, ipam.audit_log_txid_idx;

CREATE TABLE ipam.audit_log (
    id            bigint      NOT NULL,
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
    txid          xid8        NOT NULL DEFAULT pg_current_xact_id(),
    PRIMARY KEY (id, occurred_at),
    CONSTRAINT audit_log_op_check CHECK (op IN (
        'INSERT', 'UPDATE', 'DELETE',
        'SIGN_IN', 'SIGN_IN_FAILED', 'SIGN_OUT', 'TOKEN_CREATED', 'TOKEN_REVOKED', 'MFA_ENABLED', 'MFA_RESET'))
) PARTITION BY RANGE (occurred_at);

-- Safety net: a row outside every partition lands here instead of failing the
-- write. The maintenance below keeps it empty (test/sql/audit_invariants.sql).
CREATE TABLE ipam.audit_log_default PARTITION OF ipam.audit_log DEFAULT;

-- Indexes on the parent exist on every partition.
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

-- Creates the partition of one month (UTC) if missing. Rows of that month that
-- already sit in the default partition move into it.
CREATE FUNCTION ipam.audit_create_partition(month date) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
    lo   timestamptz := date_trunc('month', month)::timestamp AT TIME ZONE 'UTC';
    hi   timestamptz := (date_trunc('month', month) + interval '1 month')::timestamp AT TIME ZONE 'UTC';
    name text        := 'audit_log_p' || to_char(month, 'YYYYMM');
BEGIN
    IF to_regclass('ipam.' || name) IS NOT NULL THEN
        RETURN;
    END IF;
    EXECUTE format('CREATE TABLE ipam.%I (LIKE ipam.audit_log INCLUDING DEFAULTS INCLUDING CONSTRAINTS)', name);
    EXECUTE format('WITH m AS (DELETE FROM ipam.audit_log_default WHERE occurred_at >= %L AND occurred_at < %L RETURNING *)
                    INSERT INTO ipam.%I SELECT * FROM m', lo, hi, name);
    EXECUTE format('ALTER TABLE ipam.audit_log ATTACH PARTITION ipam.%I FOR VALUES FROM (%L) TO (%L)', name, lo, hi);
END
$$;

-- Makes sure every month from the oldest row in the default partition (or the
-- current month) to two months ahead has a partition.
CREATE FUNCTION ipam.audit_ensure_partitions() RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
    m    date := date_trunc('month', now() AT TIME ZONE 'UTC')::date;
    last date := (date_trunc('month', now() AT TIME ZONE 'UTC') + interval '2 months')::date;
BEGIN
    SELECT least(m, date_trunc('month', min(occurred_at AT TIME ZONE 'UTC'))::date) INTO m
      FROM ipam.audit_log_default;
    WHILE m <= last LOOP
        PERFORM ipam.audit_create_partition(m);
        m := (m + interval '1 month')::date;
    END LOOP;
END
$$;

-- Move the existing events: partitions first, then one copy.
DO $$
DECLARE
    m    date := date_trunc('month', coalesce((SELECT min(occurred_at) FROM ipam.audit_log_old), now()) AT TIME ZONE 'UTC')::date;
    last date := (date_trunc('month', now() AT TIME ZONE 'UTC') + interval '2 months')::date;
BEGIN
    WHILE m <= last LOOP
        PERFORM ipam.audit_create_partition(m);
        m := (m + interval '1 month')::date;
    END LOOP;
END
$$;

INSERT INTO ipam.audit_log (id, occurred_at, actor, request_id, table_name, op, row_key, old_row, new_row,
                            resource_kind, resource_name, org_id, block_id, stage_id, subnetwork_id, txid)
SELECT id, occurred_at, actor, request_id, table_name, op, row_key, old_row, new_row,
       resource_kind, resource_name, org_id, block_id, stage_id, subnetwork_id, txid
FROM ipam.audit_log_old;

DROP TABLE ipam.audit_log_old;
DO $$
BEGIN
    EXECUTE format('CREATE SEQUENCE ipam.audit_log_id_seq AS bigint START %s OWNED BY ipam.audit_log.id',
                   coalesce((SELECT max(id) FROM ipam.audit_log), 0) + 1);
END
$$;
ALTER TABLE ipam.audit_log ALTER COLUMN id SET DEFAULT nextval('ipam.audit_log_id_seq');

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

-- Retention: drop whole months that are past the retention period and fully
-- exported to every enabled sink, then delete what is left of expired events
-- (the month the cut falls in, or months a broken sink still holds back).
CREATE OR REPLACE FUNCTION ipam.purge_audit() RETURNS bigint
LANGUAGE plpgsql AS $$
DECLARE
    days    integer;
    cutoff  timestamptz;
    n       bigint := 0;
    c       bigint;
    p       text;
    pending boolean;
BEGIN
    PERFORM ipam.audit_ensure_partitions();
    SELECT audit_retention_days INTO days FROM ipam.settings WHERE id;
    IF days IS NULL OR days = 0 THEN
        RETURN 0;
    END IF;
    cutoff := now() - make_interval(days => days);

    FOR p IN
        SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
         WHERE i.inhparent = 'ipam.audit_log'::regclass AND c.relname ~ '^audit_log_p[0-9]{6}$'
         ORDER BY c.relname
    LOOP
        CONTINUE WHEN (to_date(substr(p, 12), 'YYYYMM') + interval '1 month')::timestamp AT TIME ZONE 'UTC' > cutoff;
        EXECUTE format($q$SELECT EXISTS (SELECT 1 FROM ipam.%I a
            JOIN ipam.settings s ON s.id
            JOIN ipam.log_export_cursors c ON (c.sink = 'elastic' AND s.elastic_url IS NOT NULL)
                                           OR (c.sink = 'splunk' AND s.splunk_hec_url IS NOT NULL)
            WHERE (a.txid, a.id) > (c.last_txid, c.last_id))$q$, p) INTO pending;
        CONTINUE WHEN pending;
        EXECUTE format('SELECT count(*) FROM ipam.%I', p) INTO c;
        EXECUTE format('DROP TABLE ipam.%I', p);
        n := n + c;
    END LOOP;

    DELETE FROM ipam.audit_log a
     WHERE a.occurred_at < cutoff
       AND NOT EXISTS (
           SELECT 1
             FROM ipam.settings s
             JOIN ipam.log_export_cursors c
               ON (c.sink = 'elastic' AND s.elastic_url IS NOT NULL)
               OR (c.sink = 'splunk' AND s.splunk_hec_url IS NOT NULL)
            WHERE s.id AND (a.txid, a.id) > (c.last_txid, c.last_id));
    GET DIAGNOSTICS c = ROW_COUNT;
    RETURN n + c;
END
$$;
