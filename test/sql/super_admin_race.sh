#!/usr/bin/env bash
# Two transactions each demote a different super admin at the same time.
# Exactly one must succeed; the other must fail with IP004.
#   PSQL="psql postgres://..." ./test/sql/super_admin_race.sh
set -u
PSQL=${PSQL:?set PSQL to a psql command line}

$PSQL -qc "INSERT INTO ipam.users (provider, email, password_hash, is_super_admin) VALUES
  ('local', 'race-a@local', 'x', true), ('local', 'race-b@local', 'x', true)
  ON CONFLICT DO NOTHING; UPDATE ipam.users SET is_super_admin = false WHERE email NOT LIKE 'race-%';" >/dev/null

demote() {
  $PSQL -qtA -c "BEGIN; UPDATE ipam.users SET is_super_admin = false WHERE email = '$1'; SELECT pg_sleep(1); COMMIT;" 2>&1
}
demote race-a@local >/tmp/race-a.out &
demote race-b@local >/tmp/race-b.out &
wait

admins=$($PSQL -qtA -c "SELECT count(*) FROM ipam.users WHERE is_super_admin AND NOT disabled")
failed=$(grep -l "at least one active super admin" /tmp/race-a.out /tmp/race-b.out | wc -l | tr -d ' ')
if [ "$admins" = "1" ] && [ "$failed" = "1" ]; then
  echo "PASS concurrent demotion: one succeeded, one rejected, 1 admin left"
else
  echo "FAIL concurrent demotion: admins=$admins rejected=$failed"; cat /tmp/race-a.out /tmp/race-b.out; exit 1
fi
