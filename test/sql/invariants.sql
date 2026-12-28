-- Schema invariant checks. Run against a freshly migrated, empty database:
--   psql "$DATABASE_URL" -qtA -f test/sql/invariants.sql | grep -E '^(PASS|FAIL)'
\set ON_ERROR_STOP 0
SET search_path = ipam;

CREATE OR REPLACE FUNCTION pg_temp.expect(label text, stmt text, want text) RETURNS text LANGUAGE plpgsql AS $$
DECLARE got text := NULL; msg text := '';
BEGIN
  BEGIN EXECUTE stmt; EXCEPTION WHEN OTHERS THEN got := SQLSTATE; msg := SQLERRM; END;
  RETURN CASE WHEN got IS NOT DISTINCT FROM want THEN 'PASS ' ELSE 'FAIL ' END
      || rpad(label, 48) || coalesce(got, 'ok') || CASE WHEN msg <> '' THEN '  ' || left(msg, 85) ELSE '' END;
END $$;

INSERT INTO orgs (id, name, hyperscaler) VALUES ('00000000-0000-0000-0000-000000000001', 'eu.region.acme', 'gcp');
INSERT INTO orgs (id, name, hyperscaler) VALUES ('00000000-0000-0000-0000-000000000002', 'corp.internal', 'aws');
INSERT INTO ip_blocks (id, org_id, name, cidr) VALUES ('00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-000000000001', 'core', '10.0.0.0/16');
INSERT INTO stages (id, block_id, stage_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000b1', 'prod', '10.0.0.0/18');
INSERT INTO subnetworks (id, stage_id, name, subnet_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000d1', '00000000-0000-0000-0000-0000000000c1', 'gke-a', 'internal', '10.0.0.0/20');
INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d1', 'pods', 'pods', '100.64.0.0/14');

-- Org / block
SELECT pg_temp.expect('org: bad dns name',               $q$INSERT INTO orgs (name, hyperscaler) VALUES ('Bad_Name', 'aws')$q$, '23514');
SELECT pg_temp.expect('org: unknown hyperscaler',        $q$INSERT INTO orgs (name, hyperscaler) VALUES ('x.y', 'nope')$q$, '23503');
SELECT pg_temp.expect('org: non-string label',           $q$INSERT INTO orgs (name, hyperscaler, labels) VALUES ('x.y', 'aws', '{"a":1}')$q$, '23514');
SELECT pg_temp.expect('block: host bits set',            $q$INSERT INTO ip_blocks (org_id, name, cidr) VALUES ('00000000-0000-0000-0000-000000000001', 'b', '10.1.0.1/16')$q$, '22P02');
SELECT pg_temp.expect('block: overlap in same org',      $q$INSERT INTO ip_blocks (org_id, name, cidr) VALUES ('00000000-0000-0000-0000-000000000001', 'b', '10.0.128.0/17')$q$, '23P01');
SELECT pg_temp.expect('block: overlap other org OK',     $q$INSERT INTO ip_blocks (org_id, name, cidr) VALUES ('00000000-0000-0000-0000-000000000002', 'b', '10.0.0.0/8')$q$, NULL);
SELECT pg_temp.expect('block: dup name',                 $q$INSERT INTO ip_blocks (org_id, name, cidr) VALUES ('00000000-0000-0000-0000-000000000001', 'core', '172.16.0.0/12')$q$, '23505');
-- Stage ⊆ block
SELECT pg_temp.expect('stage: outside block',            $q$INSERT INTO stages (block_id, stage_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000b1', 'dev', '10.1.0.0/18')$q$, 'IP001');
SELECT pg_temp.expect('stage: v6 in v4 block',           $q$INSERT INTO stages (block_id, stage_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000b1', 'dev', 'fd00::/64')$q$, 'IP001');
SELECT pg_temp.expect('stage: overlap sibling',          $q$INSERT INTO stages (block_id, stage_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000b1', 'dev', '10.0.32.0/19')$q$, '23P01');
SELECT pg_temp.expect('stage: dup name (defaults to type)', $q$INSERT INTO stages (block_id, stage_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000b1', 'prod', '10.0.64.0/18')$q$, '23505');
SELECT pg_temp.expect('stage: same type, other name',    $q$INSERT INTO stages (block_id, name, stage_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000b1', 'prod-b', 'prod', '10.0.128.0/18')$q$, NULL);
SELECT pg_temp.expect('stage: second of a type overlaps', $q$INSERT INTO stages (block_id, name, stage_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000b1', 'prod-c', 'prod', '10.0.128.0/19')$q$, '23P01');
SELECT pg_temp.expect('stage: insert without name named after type',
  $q$DO $d$ BEGIN IF (SELECT name FROM stages WHERE id = '00000000-0000-0000-0000-0000000000c1') <> 'prod' THEN RAISE EXCEPTION 'name'; END IF; END $d$$q$, NULL);
DELETE FROM stages WHERE name = 'prod-b';
SELECT pg_temp.expect('stage: valid sibling',            $q$INSERT INTO stages (block_id, stage_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000b1', 'dev', '10.0.64.0/18')$q$, NULL);
-- Subnetwork ⊆ stage
SELECT pg_temp.expect('subnet: outside stage',           $q$INSERT INTO subnetworks (stage_id, name, subnet_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000c1', 'x', 'inbound', '10.0.64.0/24')$q$, 'IP001');
SELECT pg_temp.expect('subnet: overlap sibling',         $q$INSERT INTO subnetworks (stage_id, name, subnet_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000c1', 'x', 'inbound', '10.0.15.0/24')$q$, '23P01');
-- Secondary ranges: only sibling non-overlap
SELECT pg_temp.expect('secondary: outside subnet OK',    $q$INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d1', 'svc', 'services', '100.68.0.0/20')$q$, NULL);
SELECT pg_temp.expect('secondary: other family OK',      $q$INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d1', 'pods6', 'pods', 'fd00:64::/56')$q$, NULL);
SELECT pg_temp.expect('secondary: overlap sibling',      $q$INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d1', 'svc2', 'services', '100.66.0.0/20')$q$, '23P01');
SELECT pg_temp.expect('secondary: overlap cross-kind',   $q$INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d1', 'pods2', 'pods', '100.68.0.0/24')$q$, '23P01');
SELECT pg_temp.expect('secondary: dup name',             $q$INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d1', 'pods', 'pods', '192.168.0.0/24')$q$, '23505');
SELECT pg_temp.expect('secondary: move onto sibling',    $q$UPDATE secondary_ranges SET cidr = '100.64.8.0/24' WHERE name = 'svc'$q$, '23P01');
-- Secondary ∩ own primary = ∅  (primary of gke-a is 10.0.0.0/20 here)
SELECT pg_temp.expect('secondary: inside own primary',   $q$INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d1', 'p1', 'pods', '10.0.4.0/24')$q$, 'IP003');
SELECT pg_temp.expect('secondary: covers own primary',   $q$INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d1', 'p1', 'pods', '10.0.0.0/16')$q$, 'IP003');
SELECT pg_temp.expect('secondary: equals own primary',   $q$INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d1', 'p1', 'pods', '10.0.0.0/20')$q$, 'IP003');
SELECT pg_temp.expect('secondary: adjacent to primary OK', $q$INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d1', 'adj', 'services', '10.0.16.0/24')$q$, NULL);
SELECT pg_temp.expect('secondary: move onto own primary',$q$UPDATE secondary_ranges SET cidr = '10.0.1.0/24' WHERE name = 'adj'$q$, 'IP003');
SELECT pg_temp.expect('subnet: grow over own secondary', $q$UPDATE subnetworks SET cidr = '10.0.0.0/19' WHERE id = '00000000-0000-0000-0000-0000000000d1'$q$, 'IP003');
INSERT INTO subnetworks (id, stage_id, name, subnet_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000d2', '00000000-0000-0000-0000-0000000000c1', 'other', 'inbound', '10.0.32.0/24');
SELECT pg_temp.expect('secondary: other subnet primary OK', $q$INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d1', 'p2', 'pods', '10.0.32.0/25')$q$, NULL);
SELECT pg_temp.expect('secondary: reparent onto primary', $q$UPDATE secondary_ranges SET subnetwork_id = '00000000-0000-0000-0000-0000000000d2' WHERE name = 'p2'$q$, 'IP003');
DELETE FROM secondary_ranges WHERE name IN ('adj', 'p2');
-- 0035: with 'reject', secondary ranges against the other networks of the block, in both orders
INSERT INTO stages (id, block_id, stage_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000c9', '00000000-0000-0000-0000-0000000000b1', 'int', '10.0.192.0/20');
INSERT INTO subnetworks (id, stage_id, name, subnet_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000d9', '00000000-0000-0000-0000-0000000000c9', 'far', 'inbound', '10.0.192.0/24');
SELECT pg_temp.expect('warn: secondary over a secondary OK', $q$INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d9', 'old', 'pods', '100.64.0.0/24')$q$, NULL);
UPDATE settings SET secondary_range_overlap = 'reject';
SELECT pg_temp.expect('reject: an old overlap can be edited', $q$UPDATE secondary_ranges SET name = 'older' WHERE name = 'old'$q$, NULL);
SELECT pg_temp.expect('reject: secondary over a primary', $q$INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d9', 'p3', 'pods', '10.0.32.0/25')$q$, 'IP003');
SELECT pg_temp.expect('reject: secondary over a secondary', $q$INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d9', 'p3', 'pods', '100.65.0.0/24')$q$, 'IP003');
SELECT pg_temp.expect('reject: moved onto a primary', $q$UPDATE secondary_ranges SET cidr = '10.0.32.0/25' WHERE name = 'older'$q$, 'IP003');
SELECT pg_temp.expect('reject: a free secondary OK', $q$INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d9', 'p3', 'pods', '10.0.40.0/24')$q$, NULL);
SELECT pg_temp.expect('reject: subnetwork over a secondary', $q$INSERT INTO subnetworks (stage_id, name, subnet_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000c1', 'late', 'inbound', '10.0.40.0/28')$q$, 'IP003');
SELECT pg_temp.expect('reject: subnetwork grows over a secondary', $q$UPDATE subnetworks SET cidr = '10.0.32.0/20' WHERE id = '00000000-0000-0000-0000-0000000000d2'$q$, 'IP003');
SELECT pg_temp.expect('reject: other block OK', $q$WITH s AS (INSERT INTO stages (block_id, stage_type, cidr) SELECT id, 'dev', '10.0.0.0/16' FROM ip_blocks WHERE org_id = '00000000-0000-0000-0000-000000000002' RETURNING id) INSERT INTO subnetworks (stage_id, name, subnet_type, cidr) SELECT id, 'n', 'inbound', '10.0.40.0/24' FROM s$q$, NULL);
SELECT pg_temp.expect('settings: secondary_range_overlap value', $q$UPDATE settings SET secondary_range_overlap = 'x'$q$, '23514');
UPDATE settings SET secondary_range_overlap = 'warn';
DELETE FROM stages WHERE id = '00000000-0000-0000-0000-0000000000c9' OR block_id IN (SELECT id FROM ip_blocks WHERE org_id = '00000000-0000-0000-0000-000000000002');
DELETE FROM subnetworks WHERE id = '00000000-0000-0000-0000-0000000000d2';
-- Orphan protection
SELECT pg_temp.expect('block shrink orphans stage',      $q$UPDATE ip_blocks SET cidr = '10.0.0.0/18' WHERE id = '00000000-0000-0000-0000-0000000000b1'$q$, 'IP002');
SELECT pg_temp.expect('stage shrink orphans subnet',     $q$UPDATE stages SET cidr = '10.0.32.0/19' WHERE id = '00000000-0000-0000-0000-0000000000c1'$q$, 'IP002');
SELECT pg_temp.expect('subnet shrink w/ outside sec OK', $q$UPDATE subnetworks SET cidr = '10.0.0.0/21' WHERE id = '00000000-0000-0000-0000-0000000000d1'$q$, NULL);
SELECT pg_temp.expect('block grow OK',                   $q$UPDATE ip_blocks SET cidr = '10.0.0.0/15' WHERE id = '00000000-0000-0000-0000-0000000000b1'$q$, NULL);
-- Catalogs / settings
SELECT pg_temp.expect('delete hyperscaler in use',       $q$DELETE FROM hyperscalers WHERE slug = 'gcp'$q$, '23503');
SELECT pg_temp.expect('rename stage type cascades',      $q$UPDATE stage_types SET slug = 'production' WHERE slug = 'prod'$q$, NULL);
SELECT pg_temp.expect('settings: warn >= crit',          $q$UPDATE settings SET utilization_warning_threshold = 0.99$q$, '23514');
SELECT pg_temp.expect('settings: dashboard default not a list', $q$UPDATE settings SET dashboard_default_layout = '{}'$q$, '23514');
SELECT pg_temp.expect('settings: dashboard default empty', $q$UPDATE settings SET dashboard_default_layout = '[]'$q$, '23514');
SELECT pg_temp.expect('settings: dashboard default OK',  $q$UPDATE settings SET dashboard_default_layout = '[{"panel": "Alerts", "x": 0, "y": 0, "w": 12, "h": 4}]'$q$, NULL);
UPDATE settings SET dashboard_default_layout = NULL;

-- Deferred restructure: move the stage first, then its subnetwork, in one tx.
BEGIN;
SET CONSTRAINTS ALL DEFERRED;
UPDATE stages SET cidr = '10.0.128.0/18' WHERE id = '00000000-0000-0000-0000-0000000000c1';
UPDATE subnetworks SET cidr = '10.0.128.0/21' WHERE id = '00000000-0000-0000-0000-0000000000d1';
COMMIT;
SELECT CASE WHEN cidr = '10.0.128.0/21' THEN 'PASS ' ELSE 'FAIL ' END || 'deferred restructure committed: ' || cidr
FROM subnetworks WHERE id = '00000000-0000-0000-0000-0000000000d1';
-- And without deferral the same first step must fail.
SELECT pg_temp.expect('immediate restructure rejected',  $q$UPDATE stages SET cidr = '10.0.192.0/18' WHERE id = '00000000-0000-0000-0000-0000000000c1'$q$, 'IP002');

\echo '--- subnetwork_capacity (total|usable|secondary count)'
SELECT total, usable, child_count FROM subnetwork_capacity;
\echo '--- block_capacity (total|allocated|stages)'
SELECT total, allocated, child_count FROM block_capacity WHERE block_id = '00000000-0000-0000-0000-0000000000b1';
\echo '--- cross_org_overlaps'
SELECT cidr_a, cidr_b FROM cross_org_overlaps;

-- Org capacity per address family: an IPv6 block next to the IPv4 one gives
-- two rows, never one mixed total. fd00::/48 holds 2^80 addresses.
INSERT INTO ip_blocks (org_id, name, cidr) VALUES ('00000000-0000-0000-0000-000000000001', 'core6', 'fd00::/48');
SELECT CASE WHEN count(*) = 2
         AND bool_and(v.family <> 6 OR (v.total = 1208925819614629174706176 AND v.allocated = 0 AND v.child_count = 1))
         AND bool_and(v.family <> 4 OR (v.total, v.allocated, v.child_count) =
               (SELECT total, allocated, 1::bigint FROM block_capacity WHERE block_id = '00000000-0000-0000-0000-0000000000b1'))
       THEN 'PASS ' ELSE 'FAIL ' END || rpad('org_capacity_by_family splits families', 48) || count(*) || ' rows'
FROM org_capacity_by_family v WHERE v.org_id = '00000000-0000-0000-0000-000000000001';

-- 0012: one stored evaluation, always a JSON object.
SELECT pg_temp.expect('evaluation: object',                $q$INSERT INTO evaluation (result, evaluated_at) VALUES ('{}', now())$q$, NULL);
SELECT pg_temp.expect('evaluation: single row',            $q$INSERT INTO evaluation (id, result, evaluated_at) VALUES (false, '{}', now())$q$, '23514');
SELECT pg_temp.expect('evaluation: second row',            $q$INSERT INTO evaluation (result, evaluated_at) VALUES ('{}', now())$q$, '23505');
SELECT pg_temp.expect('evaluation: not an object',         $q$UPDATE evaluation SET result = '[]'$q$, '23514');

-- 0015: deletion protection blocks direct and cascading deletes (IP005).
INSERT INTO orgs (id, name, hyperscaler) VALUES ('00000000-0000-0000-0000-000000000003', 'protected.test', 'gcp');
INSERT INTO ip_blocks (id, org_id, name, cidr) VALUES ('00000000-0000-0000-0000-0000000000b3', '00000000-0000-0000-0000-000000000003', 'prot', '192.168.0.0/16');
INSERT INTO stages (id, block_id, stage_type, cidr, deletion_protection) VALUES ('00000000-0000-0000-0000-0000000000c3', '00000000-0000-0000-0000-0000000000b3', 'dev', '192.168.0.0/24', true);
SELECT pg_temp.expect('protected stage: direct delete',   $q$DELETE FROM stages WHERE id = '00000000-0000-0000-0000-0000000000c3'$q$, 'IP005');
SELECT pg_temp.expect('protected stage: block cascade',   $q$DELETE FROM ip_blocks WHERE id = '00000000-0000-0000-0000-0000000000b3'$q$, 'IP005');
SELECT pg_temp.expect('protected stage: org cascade',     $q$DELETE FROM orgs WHERE id = '00000000-0000-0000-0000-000000000003'$q$, 'IP005');
UPDATE stages SET deletion_protection = false WHERE id = '00000000-0000-0000-0000-0000000000c3';
UPDATE ip_blocks SET deletion_protection = true WHERE id = '00000000-0000-0000-0000-0000000000b3';
SELECT pg_temp.expect('protected block: org cascade',     $q$DELETE FROM orgs WHERE id = '00000000-0000-0000-0000-000000000003'$q$, 'IP005');
UPDATE ip_blocks SET deletion_protection = false WHERE id = '00000000-0000-0000-0000-0000000000b3';
UPDATE orgs SET deletion_protection = true WHERE id = '00000000-0000-0000-0000-000000000003';
SELECT pg_temp.expect('protected org: direct delete',     $q$DELETE FROM orgs WHERE id = '00000000-0000-0000-0000-000000000003'$q$, 'IP005');
UPDATE orgs SET deletion_protection = false WHERE id = '00000000-0000-0000-0000-000000000003';
SELECT pg_temp.expect('unprotected org: cascade delete',  $q$DELETE FROM orgs WHERE id = '00000000-0000-0000-0000-000000000003'$q$, NULL);

-- 0020: a trashed subtree comes back whole, and a restore obeys the overlap rule.
INSERT INTO orgs (id, name, hyperscaler) VALUES ('00000000-0000-0000-0000-000000000004', 'trash.test', 'aws');
INSERT INTO ip_blocks (id, org_id, name, cidr) VALUES ('00000000-0000-0000-0000-0000000000b4', '00000000-0000-0000-0000-000000000004', 'tb', '10.60.0.0/16');
INSERT INTO stages (id, block_id, stage_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000c4', '00000000-0000-0000-0000-0000000000b4', 'shared', '10.60.0.0/18');
INSERT INTO subnetworks (id, stage_id, name, subnet_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000d4', '00000000-0000-0000-0000-0000000000c4', 'web', 'internal', '10.60.0.0/24');
SELECT ipam.trash_subtree('block', '00000000-0000-0000-0000-0000000000b4') AS tid \gset
DELETE FROM ip_blocks WHERE id = '00000000-0000-0000-0000-0000000000b4';
SELECT CASE WHEN (SELECT count(*) FROM subnetworks WHERE id = '00000000-0000-0000-0000-0000000000d4') = 0
              AND (SELECT count(*) FROM trash WHERE id = :'tid') = 1 THEN 'PASS trash: delete keeps a snapshot' ELSE 'FAIL trash: delete keeps a snapshot' END;
SELECT pg_temp.expect('trash: restore', format('SELECT ipam.restore_trash(%L)', :'tid'), NULL);
SELECT CASE WHEN (SELECT count(*) FROM subnetworks WHERE id = '00000000-0000-0000-0000-0000000000d4' AND cidr = '10.60.0.0/24') = 1
              AND (SELECT count(*) FROM trash WHERE id = :'tid') = 0 THEN 'PASS trash: restore brings the subtree back' ELSE 'FAIL trash: restore brings the subtree back' END;
SELECT ipam.trash_subtree('block', '00000000-0000-0000-0000-0000000000b4') AS tid \gset
DELETE FROM ip_blocks WHERE id = '00000000-0000-0000-0000-0000000000b4';
INSERT INTO ip_blocks (org_id, name, cidr) VALUES ('00000000-0000-0000-0000-000000000004', 'tb2', '10.60.0.0/16');
SELECT pg_temp.expect('trash: restore over a taken range', format('SELECT ipam.restore_trash(%L)', :'tid'), '23P01');
SELECT CASE WHEN (SELECT count(*) FROM trash WHERE id = :'tid') = 1 THEN 'PASS trash: a failed restore keeps the entry' ELSE 'FAIL trash: a failed restore keeps the entry' END;

-- 0036: subnetworks in the trash, and the ranges they leave
INSERT INTO orgs (id, name, hyperscaler) VALUES ('00000000-0000-0000-0000-000000000006', 'released.test', 'aws');
INSERT INTO ip_blocks (id, org_id, name, cidr) VALUES ('00000000-0000-0000-0000-0000000000b6', '00000000-0000-0000-0000-000000000006', 'rb', '10.61.0.0/16');
INSERT INTO stages (id, block_id, stage_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000c6', '00000000-0000-0000-0000-0000000000b6', 'shared', '10.61.0.0/18');
INSERT INTO subnetworks (id, stage_id, name, subnet_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000d6', '00000000-0000-0000-0000-0000000000c6', 'web', 'internal', '10.61.0.0/24');
INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d6', 'pods', 'pods', '100.96.0.0/16');
SELECT ipam.trash_subtree('subnetwork', '00000000-0000-0000-0000-0000000000d6') AS tid \gset
DELETE FROM subnetworks WHERE id = '00000000-0000-0000-0000-0000000000d6';
SELECT CASE WHEN (SELECT cidr FROM released_ranges WHERE subnetwork_id = '00000000-0000-0000-0000-0000000000d6') = '10.61.0.0/24' THEN 'PASS ' ELSE 'FAIL ' END || 'released: a delete records the range';
SELECT pg_temp.expect('released: the range can be used at once', $q$INSERT INTO subnetworks (id, stage_id, name, subnet_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000d7', '00000000-0000-0000-0000-0000000000c6', 'new', 'internal', '10.61.0.0/25')$q$, NULL);
SELECT pg_temp.expect('trash: subnetwork over a taken range', format('SELECT ipam.restore_trash(%L)', :'tid'), '23P01');
DELETE FROM subnetworks WHERE id = '00000000-0000-0000-0000-0000000000d7';
SELECT pg_temp.expect('trash: restore a subnetwork', format('SELECT ipam.restore_trash(%L)', :'tid'), NULL);
SELECT CASE WHEN (SELECT count(*) FROM secondary_ranges WHERE subnetwork_id = '00000000-0000-0000-0000-0000000000d6') = 1
              AND (SELECT array_agg(cidr::text) FROM released_ranges WHERE stage_id = '00000000-0000-0000-0000-0000000000c6') = '{10.61.0.0/25}' THEN 'PASS ' ELSE 'FAIL ' END || 'trash: with its ranges, and it no longer waits';
SELECT pg_temp.expect('released: a stage delete records nothing', $q$DELETE FROM stages WHERE id = '00000000-0000-0000-0000-0000000000c6'$q$, NULL);
SELECT CASE WHEN count(*) = 0 THEN 'PASS ' ELSE 'FAIL ' END || 'released: its rows go with the stage' FROM released_ranges WHERE stage_id = '00000000-0000-0000-0000-0000000000c6';
SELECT pg_temp.expect('settings: reuse_delay_days range', $q$UPDATE settings SET reuse_delay_days = 366$q$, '23514');
