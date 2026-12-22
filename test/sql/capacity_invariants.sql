-- Capacity history and forecast checks. Run against a freshly migrated, empty database:
--   psql "$DATABASE_URL" -qtA -f test/sql/capacity_invariants.sql | grep -E '^(PASS|FAIL)'
SET search_path = ipam;

CREATE OR REPLACE FUNCTION pg_temp.ok(label text, cond boolean) RETURNS text LANGUAGE sql AS
$$ SELECT CASE WHEN cond THEN 'PASS ' ELSE 'FAIL ' END || label $$;

INSERT INTO orgs (id, name, hyperscaler) VALUES ('00000000-0000-0000-0000-000000000001', 'eu.acme', 'gcp');
INSERT INTO ip_blocks (id, org_id, name, cidr) VALUES ('00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-000000000001', 'core', '10.0.0.0/16');
INSERT INTO stages (id, block_id, stage_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000b1', 'prod', '10.0.0.0/18');
INSERT INTO subnetworks (stage_id, name, subnet_type, cidr) VALUES
  ('00000000-0000-0000-0000-0000000000c1', 'a', 'inbound', '10.0.0.0/24'),
  ('00000000-0000-0000-0000-0000000000c1', 'b', 'inbound', '10.0.1.0/24'),
  ('00000000-0000-0000-0000-0000000000c1', 'c', 'inbound', '10.0.2.0/24');

-- Move the whole story into the past: the stage 20 days ago, subnets a, b, c
-- 10, 5 and 2 days ago.
UPDATE audit_log SET occurred_at = now() - interval '20 days' WHERE table_name IN ('orgs', 'ip_blocks', 'stages');
UPDATE audit_log SET occurred_at = now() - interval '10 days' WHERE table_name = 'subnetworks' AND new_row ->> 'name' = 'a';
UPDATE audit_log SET occurred_at = now() - interval '5 days'  WHERE table_name = 'subnetworks' AND new_row ->> 'name' = 'b';
UPDATE audit_log SET occurred_at = now() - interval '2 days'  WHERE table_name = 'subnetworks' AND new_row ->> 'name' = 'c';
UPDATE stages SET created_at = now() - interval '20 days';
DELETE FROM capacity_history;

SELECT backfill_capacity_history();
SELECT record_capacity_history();
SELECT pg_temp.ok('backfill rebuilds the stage from its audit events',
  (SELECT string_agg(allocated::text, ',' ORDER BY day) FROM capacity_history
    WHERE node_id = '00000000-0000-0000-0000-0000000000c1' AND day BETWEEN current_date - 11 AND current_date)
  = '0,256,256,256,256,256,512,512,512,768,768,768');
SELECT pg_temp.ok('one row per node and day, both levels',
  (SELECT count(*) FROM capacity_history WHERE day = (now() AT TIME ZONE 'UTC')::date) = 2);
SELECT record_capacity_history();
SELECT pg_temp.ok('writing twice on a day keeps one row',
  (SELECT count(*) FROM capacity_history WHERE node_id = '00000000-0000-0000-0000-0000000000c1' AND day = (now() AT TIME ZONE 'UTC')::date) = 1);
SELECT pg_temp.ok('families stay separate',
  (SELECT bool_and(family = 'ipv4') FROM capacity_history));

-- Forecast on synthetic series: 20 points rising 100 a day toward a total of 2000
-- (reaches it in 10 days), a flat one, a falling one and one with too few points.
INSERT INTO capacity_history (node_kind, node_id, family, day, allocated, total)
SELECT 'stage', '00000000-0000-0000-0000-0000000000f1', 'ipv4', current_date - i, 1000 - 100 * i, 2000 FROM generate_series(0, 19) i;
INSERT INTO capacity_history (node_kind, node_id, family, day, allocated, total)
SELECT 'stage', '00000000-0000-0000-0000-0000000000f2', 'ipv4', current_date - i, 500, 2000 FROM generate_series(0, 19) i;
INSERT INTO capacity_history (node_kind, node_id, family, day, allocated, total)
SELECT 'stage', '00000000-0000-0000-0000-0000000000f3', 'ipv4', current_date - i, 500 + 10 * i, 2000 FROM generate_series(0, 19) i;
INSERT INTO capacity_history (node_kind, node_id, family, day, allocated, total)
SELECT 'stage', '00000000-0000-0000-0000-0000000000f4', 'ipv4', current_date - i, 1000 - 100 * i, 2000 FROM generate_series(0, 12) i;
SELECT pg_temp.ok('a rising series exhausts on the day the line reaches the total',
  (SELECT exhausts_at FROM capacity_forecast WHERE node_id = '00000000-0000-0000-0000-0000000000f1') = (now() AT TIME ZONE 'UTC')::date + 10
  AND (SELECT based_on_days FROM capacity_forecast WHERE node_id = '00000000-0000-0000-0000-0000000000f1') = 20
  AND (SELECT round(per_day::numeric) FROM capacity_forecast WHERE node_id = '00000000-0000-0000-0000-0000000000f1') = 100);
SELECT pg_temp.ok('a flat series has no exhaustion date',
  (SELECT count(*) FROM capacity_forecast WHERE node_id = '00000000-0000-0000-0000-0000000000f2' AND exhausts_at IS NULL) = 1);
SELECT pg_temp.ok('a falling series has no exhaustion date',
  (SELECT count(*) FROM capacity_forecast WHERE node_id = '00000000-0000-0000-0000-0000000000f3' AND exhausts_at IS NULL) = 1);
SELECT pg_temp.ok('fewer than 14 points give no forecast',
  NOT EXISTS (SELECT 1 FROM capacity_forecast WHERE node_id = '00000000-0000-0000-0000-0000000000f4'));

-- Retention follows audit_retention_days; unknown nodes go once the trash window has passed.
UPDATE settings SET audit_retention_days = 15;
SELECT record_capacity_history();
SELECT pg_temp.ok('rows past the retention are removed',
  NOT EXISTS (SELECT 1 FROM capacity_history WHERE day < current_date - 15));
SELECT pg_temp.ok('the setting for exhaustion alerts defaults to 30 days',
  (SELECT capacity_exhaustion_alert_days FROM settings) = 30);
