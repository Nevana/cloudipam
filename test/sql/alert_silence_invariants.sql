-- Alert silence rules. Run against a freshly migrated, empty database:
--   psql "$DATABASE_URL" -qtA -f test/sql/alert_silence_invariants.sql | grep -E '^(PASS|FAIL)'
\set ON_ERROR_STOP 0
SET search_path = ipam;

CREATE OR REPLACE FUNCTION pg_temp.expect(label text, stmt text, want text) RETURNS text LANGUAGE plpgsql AS $$
DECLARE got text := NULL; msg text := '';
BEGIN
  BEGIN EXECUTE stmt; EXCEPTION WHEN OTHERS THEN got := SQLSTATE; msg := SQLERRM; END;
  RETURN CASE WHEN got IS NOT DISTINCT FROM want THEN 'PASS ' ELSE 'FAIL ' END
      || rpad(label, 52) || coalesce(got, 'ok') || CASE WHEN msg <> '' THEN '  ' || left(msg, 80) ELSE '' END;
END $$;
CREATE OR REPLACE FUNCTION pg_temp.ok(label text, cond boolean) RETURNS text LANGUAGE sql AS
$$ SELECT CASE WHEN cond THEN 'PASS ' ELSE 'FAIL ' END || label $$;

INSERT INTO orgs (id, name, hyperscaler) VALUES
  ('00000000-0000-0000-0000-000000000001', 'a.acme', 'aws'),
  ('00000000-0000-0000-0000-000000000002', 'b.acme', 'gcp');
INSERT INTO ip_blocks (id, org_id, name, cidr) VALUES
  ('00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-000000000001', 'core', '10.0.0.0/16'),
  ('00000000-0000-0000-0000-0000000000b2', '00000000-0000-0000-0000-000000000002', 'other', '10.0.0.0/20');
INSERT INTO stages (id, block_id, stage_type, cidr) VALUES
  ('00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000b1', 'prod', '10.0.0.0/18');

SELECT pg_temp.expect('silence a stage',
  $q$INSERT INTO alert_silences (alertname, stage_id, reason) VALUES ('IpamCapacityWarning', '00000000-0000-0000-0000-0000000000c1', 'planned')$q$, NULL);
SELECT pg_temp.expect('a second silence for the same alert',
  $q$INSERT INTO alert_silences (alertname, stage_id, reason) VALUES ('IpamCapacityWarning', '00000000-0000-0000-0000-0000000000c1', 'again')$q$, '23505');
SELECT pg_temp.expect('another alertname on the same stage',
  $q$INSERT INTO alert_silences (alertname, stage_id, reason) VALUES ('IpamCapacityCritical', '00000000-0000-0000-0000-0000000000c1', 'planned')$q$, NULL);
SELECT pg_temp.expect('unknown alertname',
  $q$INSERT INTO alert_silences (alertname, block_id, reason) VALUES ('Nope', '00000000-0000-0000-0000-0000000000b1', 'x')$q$, '23514');
SELECT pg_temp.expect('empty reason',
  $q$INSERT INTO alert_silences (alertname, block_id, reason) VALUES ('IpamCapacityWarning', '00000000-0000-0000-0000-0000000000b1', '  ')$q$, '23514');
SELECT pg_temp.expect('reason over 500 characters',
  $q$INSERT INTO alert_silences (alertname, block_id, reason) VALUES ('IpamCapacityWarning', '00000000-0000-0000-0000-0000000000b1', repeat('x', 501))$q$, '23514');
SELECT pg_temp.expect('block and stage at once',
  $q$INSERT INTO alert_silences (alertname, block_id, stage_id, reason) VALUES ('IpamCapacityWarning', '00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-0000000000c1', 'x')$q$, '23514');
SELECT pg_temp.expect('no node',
  $q$INSERT INTO alert_silences (alertname, reason) VALUES ('IpamCapacityWarning', 'x')$q$, '23514');
SELECT pg_temp.expect('end date before the start',
  $q$INSERT INTO alert_silences (alertname, block_id, reason, expires_at) VALUES ('IpamCapacityWarning', '00000000-0000-0000-0000-0000000000b1', 'x', now() - interval '1 day')$q$, '23514');
SELECT pg_temp.expect('a capacity silence names no other block',
  $q$INSERT INTO alert_silences (alertname, block_id, other_block_id, reason) VALUES ('IpamCapacityWarning', '00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-0000000000b2', 'x')$q$, '23514');
SELECT pg_temp.expect('an overlap silence is on a block, not a stage',
  $q$INSERT INTO alert_silences (alertname, stage_id, reason) VALUES ('IpamCrossOrgOverlap', '00000000-0000-0000-0000-0000000000c1', 'x')$q$, '23514');
SELECT pg_temp.expect('an overlap with itself',
  $q$INSERT INTO alert_silences (alertname, block_id, other_block_id, reason) VALUES ('IpamCrossOrgOverlap', '00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-0000000000b1', 'x')$q$, '23514');
SELECT pg_temp.expect('silence an overlap',
  $q$INSERT INTO alert_silences (alertname, block_id, other_block_id, reason) VALUES ('IpamCrossOrgOverlap', '00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-0000000000b2', 'accepted')$q$, NULL);
SELECT pg_temp.expect('the same overlap from the other side',
  $q$INSERT INTO alert_silences (alertname, block_id, other_block_id, reason) VALUES ('IpamCrossOrgOverlap', '00000000-0000-0000-0000-0000000000b2', '00000000-0000-0000-0000-0000000000b1', 'mine')$q$, '23505');
SELECT pg_temp.expect('every overlap of the other block',
  $q$INSERT INTO alert_silences (alertname, block_id, reason) VALUES ('IpamCrossOrgOverlap', '00000000-0000-0000-0000-0000000000b2', 'all of them')$q$, NULL);
SELECT pg_temp.expect('an overlap in a block needs its range',
  $q$INSERT INTO alert_silences (alertname, block_id, reason) VALUES ('IpamSecondaryRangeOverlap', '00000000-0000-0000-0000-0000000000b2', 'x')$q$, '23514');
SELECT pg_temp.expect('no other alert has a range',
  $q$INSERT INTO alert_silences (alertname, block_id, cidr, reason) VALUES ('IpamCapacityWarning', '00000000-0000-0000-0000-0000000000b2', '100.64.0.0/16', 'x')$q$, '23514');
SELECT pg_temp.expect('silence two ranges of a block',
  $q$INSERT INTO alert_silences (alertname, block_id, cidr, reason) VALUES ('IpamSecondaryRangeOverlap', '00000000-0000-0000-0000-0000000000b2', '100.64.0.0/16', 'x'), ('IpamSecondaryRangeOverlap', '00000000-0000-0000-0000-0000000000b2', '100.65.0.0/16', 'x')$q$, NULL);
SELECT pg_temp.expect('the same range twice',
  $q$INSERT INTO alert_silences (alertname, block_id, cidr, reason) VALUES ('IpamSecondaryRangeOverlap', '00000000-0000-0000-0000-0000000000b2', '100.64.0.0/16', 'y')$q$, '23505');

UPDATE alert_silences SET enabled = false WHERE alertname = 'IpamCapacityWarning';
SELECT pg_temp.ok('an edit bumps the revision',
  (SELECT revision FROM alert_silences WHERE alertname = 'IpamCapacityWarning') = 2);
SELECT pg_temp.ok('every change is in the audit log',
  (SELECT count(*) FROM audit_log WHERE resource_kind = 'alert_silence') = 7);

DELETE FROM stages WHERE id = '00000000-0000-0000-0000-0000000000c1';
SELECT pg_temp.ok('a stage takes its silences with it',
  NOT EXISTS (SELECT 1 FROM alert_silences WHERE stage_id IS NOT NULL));
DELETE FROM ip_blocks WHERE id = '00000000-0000-0000-0000-0000000000b2';
SELECT pg_temp.ok('either block of an overlap takes the silence with it',
  NOT EXISTS (SELECT 1 FROM alert_silences));

SELECT pg_temp.ok('editor and owner may silence, viewer and allocator may not',
  (SELECT array_agg(id ORDER BY id) FROM roles WHERE 'ipam.alerts.silence' = ANY (permissions))
  = ARRAY['roles/ipam.editor', 'roles/ipam.owner']);
