-- Gives the freshly seeded sample networks a past of three months: creation
-- dates, the activity log and the daily capacity history. Only for the
-- throwaway database of `make demo`.
SET session_replication_role = replica;
SET TIME ZONE 'UTC';
SELECT setseed(0.42);

CREATE TEMP TABLE born (id text PRIMARY KEY, at timestamptz);
INSERT INTO born SELECT id::text, now() - interval '92 days' + random() * interval '4 hours' FROM ipam.orgs;
INSERT INTO born SELECT id::text, now() - interval '91 days' + random() * interval '20 hours' FROM ipam.ip_blocks;
INSERT INTO born SELECT id::text, now() - interval '89 days' + random() * interval '9 days' FROM ipam.stages;
-- Subnetworks appear one after another; the newest is a few hours old.
INSERT INTO born SELECT id::text, now() - interval '3 hours'
  - interval '78 days' * power((row_number() OVER (ORDER BY random()) - 1) / 45.0, 1.15) FROM ipam.subnetworks;
INSERT INTO born SELECT r.id::text, b.at + interval '6 minutes'
  FROM ipam.secondary_ranges r JOIN born b ON b.id = r.subnetwork_id::text;
UPDATE born SET at = date_trunc('second', at);

UPDATE ipam.orgs x SET created_at = at, updated_at = at FROM born b WHERE b.id = x.id::text;
UPDATE ipam.ip_blocks x SET created_at = at, updated_at = at FROM born b WHERE b.id = x.id::text;
UPDATE ipam.stages x SET created_at = at, updated_at = at FROM born b WHERE b.id = x.id::text;
UPDATE ipam.subnetworks x SET created_at = at, updated_at = at FROM born b WHERE b.id = x.id::text;
UPDATE ipam.secondary_ranges x SET created_at = at, updated_at = at FROM born b WHERE b.id = x.id::text;
UPDATE ipam.users SET created_at = now() - interval '95 days';

-- The activity log follows, with ids in the order of time.
DELETE FROM ipam.audit_log WHERE op LIKE 'SIGN%' OR op LIKE 'ALERT%';
UPDATE ipam.audit_log SET occurred_at = now() - interval '95 days' WHERE row_key NOT IN (SELECT id FROM born);
UPDATE ipam.audit_log a SET occurred_at = at, new_row = new_row || jsonb_build_object('created_at', at, 'updated_at', at)
  FROM born b WHERE b.id = a.row_key;
UPDATE ipam.audit_log SET id = id + 1000000;
UPDATE ipam.audit_log a SET id = n
  FROM (SELECT id, occurred_at, row_number() OVER (ORDER BY occurred_at, id) AS n FROM ipam.audit_log) o
  WHERE o.id = a.id AND o.occurred_at = a.occurred_at;

DELETE FROM ipam.capacity_history;
INSERT INTO ipam.capacity_history (node_kind, node_id, family, day, allocated, total)
SELECT 'stage', s.id, 'ipv4', d::date,
       coalesce((SELECT sum(2 ^ (32 - masklen(n.cidr))) FROM ipam.subnetworks n
                  WHERE n.stage_id = s.id AND n.created_at < d + interval '1 day'), 0),
       2 ^ (32 - masklen(s.cidr))
  FROM ipam.stages s, generate_series(current_date - 80, current_date, interval '1 day') d
 WHERE s.created_at < d + interval '1 day'
UNION ALL
SELECT 'block', b.id, 'ipv4', d::date,
       coalesce((SELECT sum(2 ^ (32 - masklen(n.cidr))) FROM ipam.stages n
                  WHERE n.block_id = b.id AND n.created_at < d + interval '1 day'), 0),
       2 ^ (32 - masklen(b.cidr))
  FROM ipam.ip_blocks b, generate_series(current_date - 90, current_date, interval '1 day') d
 WHERE family(b.cidr) = 4;
