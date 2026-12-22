-- Audit history checks. Run against a freshly migrated, empty database:
--   psql "$DATABASE_URL" -qtA -f test/sql/audit_invariants.sql | grep -E '^(PASS|FAIL)'
SET search_path = ipam;

CREATE OR REPLACE FUNCTION pg_temp.ok(label text, cond boolean) RETURNS text LANGUAGE sql AS
$$ SELECT CASE WHEN cond THEN 'PASS ' ELSE 'FAIL ' END || label $$;

INSERT INTO orgs (id, name, hyperscaler) VALUES ('00000000-0000-0000-0000-000000000001', 'eu.acme', 'gcp');
INSERT INTO ip_blocks (id, org_id, name, cidr) VALUES ('00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-000000000001', 'core', '10.0.0.0/16');
INSERT INTO stages (id, block_id, stage_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000b1', 'prod', '10.0.0.0/18');
INSERT INTO subnetworks (id, stage_id, name, subnet_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000d1', '00000000-0000-0000-0000-0000000000c1', 'web', 'inbound', '10.0.0.0/24');
INSERT INTO secondary_ranges (id, subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000e1', '00000000-0000-0000-0000-0000000000d1', 'pods', 'pods', '100.64.0.0/14');
INSERT INTO users (id, provider, email, password_hash, is_super_admin) VALUES ('00000000-0000-0000-0000-0000000000a1', 'local', 'root@local', 'x', true);
INSERT INTO iam_bindings (stage_id, role, user_id) VALUES ('00000000-0000-0000-0000-0000000000c1', 'roles/ipam.viewer', '00000000-0000-0000-0000-0000000000a1');
UPDATE subnetworks SET description = 'public web' WHERE id = '00000000-0000-0000-0000-0000000000d1';

SELECT pg_temp.ok('every hierarchy event carries its org',
  NOT EXISTS (SELECT 1 FROM audit_log WHERE resource_kind IN ('org', 'block', 'stage', 'subnetwork', 'secondary_range', 'iam_binding')
              AND org_id IS DISTINCT FROM '00000000-0000-0000-0000-000000000001'));
SELECT pg_temp.ok('secondary range event points at its subnetwork',
  (SELECT subnetwork_id FROM audit_log WHERE resource_kind = 'secondary_range' AND op = 'INSERT') = '00000000-0000-0000-0000-0000000000d1');
SELECT pg_temp.ok('binding event is anchored at the stage',
  (SELECT stage_id FROM audit_log WHERE resource_kind = 'iam_binding') = '00000000-0000-0000-0000-0000000000c1'
  AND (SELECT block_id FROM audit_log WHERE resource_kind = 'iam_binding') = '00000000-0000-0000-0000-0000000000b1');
SELECT pg_temp.ok('resource names recorded',
  (SELECT string_agg(resource_name, ',' ORDER BY id) FROM audit_log WHERE op = 'INSERT' AND resource_kind <> 'user')
  = 'eu.acme,core,prod,web,pods,roles/ipam.viewer');

-- Cascading delete of the whole org: children are gone before their audit
-- rows are written, so ancestry must come from earlier events.
DELETE FROM orgs WHERE id = '00000000-0000-0000-0000-000000000001';
SELECT pg_temp.ok('cascade deletes are all audited (org, block, stage, subnet, range, binding)',
  (SELECT count(DISTINCT resource_kind) FROM audit_log WHERE op = 'DELETE') = 6);
SELECT pg_temp.ok('cascaded deletes keep the full ancestry',
  NOT EXISTS (SELECT 1 FROM audit_log WHERE op = 'DELETE' AND org_id IS DISTINCT FROM '00000000-0000-0000-0000-000000000001')
  AND (SELECT stage_id FROM audit_log WHERE op = 'DELETE' AND resource_kind = 'secondary_range') = '00000000-0000-0000-0000-0000000000c1');

-- Sign-in noise is not audited, real changes are.
UPDATE users SET last_login_at = now() WHERE id = '00000000-0000-0000-0000-0000000000a1';
SELECT pg_temp.ok('last_login_at-only update is not audited',
  (SELECT count(*) FROM audit_log WHERE resource_kind = 'user' AND op = 'UPDATE') = 0);
UPDATE users SET display_name = 'Root' WHERE id = '00000000-0000-0000-0000-0000000000a1';
SELECT pg_temp.ok('display name change is audited',
  (SELECT count(*) FROM audit_log WHERE resource_kind = 'user' AND op = 'UPDATE') = 1);
SELECT pg_temp.ok('user events have no hierarchy anchor (admin only)',
  NOT EXISTS (SELECT 1 FROM audit_log WHERE resource_kind = 'user' AND org_id IS NOT NULL));

-- Group memberships are named after the group and the user, also when a
-- cascade has already removed the group.
INSERT INTO groups (id, name) VALUES ('00000000-0000-0000-0000-0000000000f1', 'netops');
INSERT INTO group_members (group_id, user_id) VALUES ('00000000-0000-0000-0000-0000000000f1', '00000000-0000-0000-0000-0000000000a1');
SELECT pg_temp.ok('membership event is named group / email',
  (SELECT resource_name FROM audit_log WHERE resource_kind = 'group_member' AND op = 'INSERT') = 'netops / root@local');
DELETE FROM groups WHERE id = '00000000-0000-0000-0000-0000000000f1';
SELECT pg_temp.ok('cascaded membership delete keeps the names',
  (SELECT resource_name FROM audit_log WHERE resource_kind = 'group_member' AND op = 'DELETE') = 'netops / root@local');

-- Retention.
INSERT INTO audit_log (occurred_at, actor, table_name, op, row_key, resource_kind)
VALUES (now() - interval '3 days', 'old', 'orgs', 'INSERT', 'x', 'org');
UPDATE settings SET audit_retention_days = 0;
SELECT pg_temp.ok('retention 0 keeps everything', purge_audit() = 0);
UPDATE settings SET audit_retention_days = 2;
SELECT pg_temp.ok('retention purges exactly the older event', purge_audit() = 1);
SELECT pg_temp.ok('the old event is gone', NOT EXISTS (SELECT 1 FROM audit_log WHERE actor = 'old'));
SELECT pg_temp.ok('all built-in roles may read history',
  (SELECT bool_and('ipam.audit.list' = ANY (permissions)) FROM roles WHERE builtin));

-- Retention waits for enabled log export sinks.
INSERT INTO audit_log (occurred_at, actor, table_name, op, row_key, resource_kind)
VALUES (now() - interval '3 days', 'unexported', 'orgs', 'INSERT', 'y', 'org');
SELECT pg_temp.ok('every event records its transaction',
  NOT EXISTS (SELECT 1 FROM audit_log WHERE txid IS NULL));
SELECT pg_temp.ok('a cursor row exists for each sink',
  (SELECT string_agg(sink, ',' ORDER BY sink) FROM log_export_cursors) = 'elastic,splunk');
UPDATE settings SET elastic_url = 'http://es:9200';
SELECT pg_temp.ok('retention keeps events an enabled sink has not exported', purge_audit() = 0);
UPDATE log_export_cursors SET (last_txid, last_id) =
  (SELECT txid, id FROM audit_log WHERE actor = 'unexported') WHERE sink = 'elastic';
SELECT pg_temp.ok('retention purges once the sink has exported it', purge_audit() = 1);
INSERT INTO audit_log (occurred_at, actor, table_name, op, row_key, resource_kind)
VALUES (now() - interval '3 days', 'splunk-off', 'orgs', 'INSERT', 'z', 'org');
UPDATE settings SET elastic_url = NULL;
SELECT pg_temp.ok('a disabled sink holds nothing back', purge_audit() = 1);
SELECT pg_temp.ok('the Splunk HEC URL needs a token env',
  (SELECT count(*) FROM pg_constraint WHERE conname = 'settings_splunk_token') = 1);

-- Monthly partitions.
SELECT pg_temp.ok('the current and the next two months have a partition',
  (SELECT count(*) FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
    WHERE i.inhparent = 'ipam.audit_log'::regclass AND c.relname IN (
      'audit_log_p' || to_char(now() AT TIME ZONE 'UTC', 'YYYYMM'),
      'audit_log_p' || to_char((now() AT TIME ZONE 'UTC') + interval '1 month', 'YYYYMM'),
      'audit_log_p' || to_char((now() AT TIME ZONE 'UTC') + interval '2 months', 'YYYYMM'))) = 3);
SELECT pg_temp.ok('no row without a partition', NOT EXISTS (SELECT 1 FROM ONLY audit_log_default));
-- A row far in the past lands in the default partition until its month exists.
INSERT INTO audit_log (occurred_at, actor, table_name, op, row_key, resource_kind)
VALUES (now() - interval '3 years', 'ancient', 'orgs', 'INSERT', 'z', 'org');
SELECT pg_temp.ok('an event outside every partition is still stored', EXISTS (SELECT 1 FROM ONLY audit_log_default));
SELECT audit_ensure_partitions();
SELECT pg_temp.ok('maintenance moves it into its own month',
  NOT EXISTS (SELECT 1 FROM ONLY audit_log_default) AND EXISTS (SELECT 1 FROM audit_log WHERE actor = 'ancient'));
SELECT pg_temp.ok('ids stay unique across partitions', (SELECT count(*) = count(DISTINCT id) FROM audit_log));
UPDATE settings SET elastic_url = NULL, audit_retention_days = 30;
SELECT pg_temp.ok('an expired month is dropped as a whole', purge_audit() = 1);
SELECT pg_temp.ok('its partition is gone',
  NOT EXISTS (SELECT 1 FROM audit_log WHERE actor = 'ancient')
  AND to_regclass('audit_log_p' || to_char((now() AT TIME ZONE 'UTC') - interval '3 years', 'YYYYMM')) IS NULL);
-- A separate application role without DDL rights (migrate.databaseSecret) can
-- still run retention, which creates and drops partitions as their owner.
DROP ROLE IF EXISTS ipam_app_inv;
CREATE ROLE ipam_app_inv NOLOGIN;
GRANT USAGE ON SCHEMA ipam TO ipam_app_inv;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA ipam TO ipam_app_inv;
GRANT EXECUTE ON FUNCTION purge_audit() TO ipam_app_inv;
INSERT INTO audit_log (occurred_at, actor, table_name, op, row_key, resource_kind)
VALUES (now() - interval '4 years', 'ancient2', 'orgs', 'INSERT', 'z', 'org');
SET ROLE ipam_app_inv;
SELECT pg_temp.ok('the application role cannot create tables', NOT has_schema_privilege('ipam', 'CREATE'));
SELECT pg_temp.ok('the application role runs retention as the owner', purge_audit() = 1);
RESET ROLE;
SELECT pg_temp.ok('PUBLIC cannot run retention', NOT has_function_privilege('public', 'purge_audit()', 'EXECUTE'));
DROP OWNED BY ipam_app_inv;
DROP ROLE ipam_app_inv;
