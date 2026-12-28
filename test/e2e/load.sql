-- A large estate for load_test.py: 20 orgs with 50 blocks each, 10 stages per
-- block, 5 subnetworks per stage, and a pod range on every tenth subnetwork.
-- All orgs use the same 50 ranges, and stages 0 and 1 of a block share a pod
-- range, so both kinds of overlap alerts have something to group.
SET search_path = ipam;
SET synchronous_commit = off;
INSERT INTO orgs (name, hyperscaler) SELECT 'o' || g || '.load.test', 'aws' FROM generate_series(1, 20) g;
INSERT INTO ip_blocks (org_id, name, cidr)
SELECT o.id, 'b' || b, ('10.' || b || '.0.0/16')::cidr FROM orgs o, generate_series(0, 49) b;
INSERT INTO stages (block_id, name, stage_type, cidr)
SELECT b.id, 's' || s, CASE s % 2 WHEN 0 THEN 'prod' ELSE 'dev' END, set_masklen(host(b.cidr)::inet + s * 4096, 20)::cidr
FROM ip_blocks b, generate_series(0, 9) s;
INSERT INTO subnetworks (stage_id, name, subnet_type, cidr, region, labels)
SELECT s.id, 'n' || n, 'internal', set_masklen(host(s.cidr)::inet + n * 256, 24)::cidr, 'eu-central-1', '{"team": "load"}'
FROM stages s, generate_series(0, 4) n;
INSERT INTO secondary_ranges (subnetwork_id, name, kind, cidr)
SELECT n.id, 'pods', 'pods', ('100.' || 64 + right(s.name::text, 1)::int / 2 || '.0.0/16')::cidr
FROM subnetworks n JOIN stages s ON s.id = n.stage_id WHERE n.name = 'n0' AND s.name IN ('s0', 's1', 's2', 's4', 's6');
ANALYZE;
