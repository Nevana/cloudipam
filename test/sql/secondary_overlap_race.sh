#!/usr/bin/env bash
# With secondary_range_overlap = reject, a subnetwork and a secondary range on
# the same addresses are created at the same time, under two stages of one block.
# Exactly one must succeed; the other must fail with IP003.
#   PSQL="psql postgres://..." ./test/sql/secondary_overlap_race.sh
set -u
PSQL=${PSQL:?set PSQL to a psql command line}

$PSQL -qc "SET search_path = ipam;
  UPDATE settings SET secondary_range_overlap = 'reject';
  INSERT INTO orgs (id, name, hyperscaler) VALUES ('00000000-0000-0000-0000-0000000000a1', 'race.test', 'gcp');
  INSERT INTO ip_blocks (id, org_id, name, cidr) VALUES ('00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-0000000000a1', 'b', '10.0.0.0/16');
  INSERT INTO stages (id, block_id, stage_type, cidr) VALUES
    ('00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000b1', 'prod', '10.0.0.0/18'),
    ('00000000-0000-0000-0000-0000000000c2', '00000000-0000-0000-0000-0000000000b1', 'dev', '10.0.64.0/18');
  INSERT INTO subnetworks (id, stage_id, name, subnet_type, cidr) VALUES
    ('00000000-0000-0000-0000-0000000000d1', '00000000-0000-0000-0000-0000000000c1', 'a', 'internal', '10.0.0.0/24');" >/dev/null

create() {
  $PSQL -qtA -c "BEGIN; INSERT INTO ipam.$1; SELECT pg_sleep(1); COMMIT;" 2>&1
}
create "secondary_ranges (subnetwork_id, name, kind, cidr) VALUES ('00000000-0000-0000-0000-0000000000d1', 'pods', 'pods', '10.0.64.0/20')" >/tmp/race-a.out &
create "subnetworks (stage_id, name, subnet_type, cidr) VALUES ('00000000-0000-0000-0000-0000000000c2', 'late', 'internal', '10.0.65.0/24')" >/tmp/race-b.out &
wait

made=$($PSQL -qtA -c "SELECT (SELECT count(*) FROM ipam.secondary_ranges) + (SELECT count(*) FROM ipam.subnetworks WHERE name = 'late')")
failed=$(grep -l "overlaps another network of the block" /tmp/race-a.out /tmp/race-b.out | wc -l | tr -d ' ')
if [ "$made" = "1" ] && [ "$failed" = "1" ]; then
  echo "PASS concurrent overlap: one created, one rejected"
else
  echo "FAIL concurrent overlap: created=$made rejected=$failed"; cat /tmp/race-a.out /tmp/race-b.out; exit 1
fi
