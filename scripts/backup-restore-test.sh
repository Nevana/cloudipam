#!/usr/bin/env bash
# Proves a backup restores: seeds a database, pg_dump's it into an S3 bucket (the backup
# destination, in a container), reads it back, restores into an empty database, starts ipamd on
# it and compares the export and the audit event count. Used by `make test-backup`; expects the
# compose `db` service to be running and bin/ipamd to be built.
# Env: COMPOSE, CONTAINER (as in the Makefile), IPAM_DB_PASSWORD, IPAM_DB_PORT, E2E_PORT (18080),
#      E2E_PORT2 (18081, ipamd on the restored database).
set -euo pipefail
cd "$(dirname "$0")/.."

if [ -z "${CONTAINER:-}" ]; then command -v nerdctl >/dev/null 2>&1 && CONTAINER=nerdctl || CONTAINER=docker; fi
COMPOSE=${COMPOSE:-"$CONTAINER compose"}
DB_PASSWORD=${IPAM_DB_PASSWORD:-ipam}
DB_PORT=${IPAM_DB_PORT:-5432}
PORT1=${E2E_PORT:-18080}
PORT2=${E2E_PORT2:-18081}
ADMIN_PW=backup-admin-password-1
SRC=ipam_backup_src
DST=ipam_backup_dst
NAME=ipam-backup-test-$$
S3_USER=s3-test
S3_PASS=s3-test-secret
RCLONE=rclone/rclone # only serves the S3 API (the destination)
BUCKET=ipam-backups
LOGS=$(mktemp -d)
# Our containers join the compose network, where the database answers to `db`.
NET=$($CONTAINER inspect "$($COMPOSE ps -q db | head -n1)" | jq -r '.[0].Config.Labels["com.docker.compose.project"] + "_default"') # nerdctl lists no network names
pids=()

psql_pg() { $COMPOSE exec -T db psql -v ON_ERROR_STOP=1 -U ipam -d postgres -q "$@"; }
# The CronJob's upload container, pointed at the test bucket. Same image and command as the chart
# (deploy/helm/cloud-ipam, backup.target.type=s3); `make test-helm` runs the chart's own.
aws() { $CONTAINER run --rm -i --network "$NET" -v "$NAME-vol:/backup" -e HOME=/tmp -e BUCKET=$BUCKET \
  -e AWS_ENDPOINT_URL="http://$NAME-s3:9000" -e AWS_ACCESS_KEY_ID=$S3_USER -e AWS_SECRET_ACCESS_KEY=$S3_PASS \
  -e AWS_DEFAULT_REGION=us-east-1 --entrypoint "$1" amazon/aws-cli "${@:2}"; }

# shellcheck disable=SC2329 # run by the EXIT trap below
cleanup() {
  for p in "${pids[@]:-}"; do [ -n "$p" ] && { kill "$p"; wait "$p"; } 2>/dev/null || true; done
  $CONTAINER rm -f "$NAME-s3" >/dev/null 2>&1 || true
  $CONTAINER volume rm "$NAME-vol" >/dev/null 2>&1 || true
  psql_pg -c "DROP DATABASE IF EXISTS $SRC WITH (FORCE)" -c "DROP DATABASE IF EXISTS $DST WITH (FORCE)" >/dev/null 2>&1 || true
  rm -rf "$LOGS"
}
trap cleanup EXIT

start_ipamd() { # start_ipamd <db> <port>
  IPAM_DATABASE_URL="postgres://ipam:$DB_PASSWORD@127.0.0.1:$DB_PORT/$1?sslmode=disable" \
  IPAM_LISTEN_ADDR="127.0.0.1:$2" IPAM_PUBLIC_URL="http://127.0.0.1:$2" \
  IPAM_BOOTSTRAP_ADMIN_EMAIL=admin@cloud-ipam.local IPAM_BOOTSTRAP_ADMIN_PASSWORD="$ADMIN_PW" \
    bin/ipamd >"$LOGS/ipamd-$1.log" 2>&1 &
  pids+=($!)
  for _ in $(seq 60); do curl -fsS "http://127.0.0.1:$2/readyz" >/dev/null 2>&1 && return 0; sleep 0.5; done
  echo "ipamd on $1 did not become ready:" >&2; cat "$LOGS/ipamd-$1.log" >&2; return 1
}

snapshot() { # snapshot <port> <name> → $LOGS/<name>.export, $LOGS/<name>.audit (events, without the sign-ins this script makes)
  local jar=$LOGS/$2.jar base=http://127.0.0.1:$1
  jq -n --arg p "$ADMIN_PW" '{email: "admin@cloud-ipam.local", password: $p}' |
    curl -fsS -c "$jar" -X POST "$base/v1/auth/login" -H 'Content-Type: application/json' -d @- >/dev/null
  curl -fsS -b "$jar" "$base/v1/export?include_iam=true" >"$LOGS/$2.export"
  # shortcut: one page of 500; the demo seed makes ~45 events, follow the cursor if that grows.
  curl -fsS -b "$jar" "$base/v1/audit?limit=500" | jq '[.items[] | select(.action != "sign_in")] | length' >"$LOGS/$2.audit"
}

echo "== destination: S3 container"
$CONTAINER volume create "$NAME-vol" >/dev/null
$CONTAINER run -d --name "$NAME-s3" --network "$NET" $RCLONE serve s3 /data --addr :9000 --auth-key "$S3_USER,$S3_PASS" >/dev/null
for _ in $(seq 60); do aws aws s3 ls >/dev/null 2>&1 && break; sleep 1; done
aws aws s3 mb "s3://$BUCKET" >/dev/null

echo "== seed and snapshot the source"
psql_pg -c "DROP DATABASE IF EXISTS $SRC WITH (FORCE)" -c "CREATE DATABASE $SRC" -c "DROP DATABASE IF EXISTS $DST WITH (FORCE)" -c "CREATE DATABASE $DST"
start_ipamd $SRC "$PORT1"
IPAM_URL="http://127.0.0.1:$PORT1" IPAM_ADMIN_PASSWORD="$ADMIN_PW" ./scripts/seed-demo.sh >/dev/null
snapshot "$PORT1" src
[ "$(cat "$LOGS/src.audit")" -gt 0 ] || { echo "FAIL: source has no audit events" >&2; exit 1; }

echo "== CronJob dump and upload -> bucket -> back"
# emptyDir is world-writable; a fresh named volume is root-only, so open it for uid 999.
$CONTAINER run --rm -v "$NAME-vol:/backup" --entrypoint chmod postgres:17 777 /backup
# Same command, user and read-only root as the `dump` initContainer.
$CONTAINER run --rm --network "$NET" --user 999:999 --read-only --cap-drop ALL -v "$NAME-vol:/backup" \
  -e DATABASE_URL="postgres://ipam:$DB_PASSWORD@db:5432/$SRC" postgres:17 sh -c \
  'm=$(psql "$DATABASE_URL" -Atc "SELECT max(version) FROM schema_migrations") && pg_dump -Fc --no-owner -d "$DATABASE_URL" -f "/backup/ipam-$(date -u +%Y%m%dT%H%M%SZ)-m$m.dump"'
# Same command as the `upload` container.
aws sh -c 'aws s3 cp /backup/ "s3://$BUCKET/ipam/db/" --recursive' >/dev/null
KEY=$(aws aws s3 ls "s3://$BUCKET/ipam/db/" | awk '/-m[0-9]+\.dump$/ {print $4}')
[ -n "$KEY" ] || { echo "FAIL: dump not in the bucket" >&2; exit 1; }
aws aws s3 cp "s3://$BUCKET/ipam/db/$KEY" - | $COMPOSE exec -T db pg_restore -U ipam -d $DST --no-owner --exit-on-error

echo "== ipamd on the restored database"
start_ipamd $DST "$PORT2"
snapshot "$PORT2" dst

fail=0
if cmp -s "$LOGS/src.export" "$LOGS/dst.export"; then
  echo "PASS export identical"
else
  echo "FAIL export differs"; diff "$LOGS/src.export" "$LOGS/dst.export" | head -20; fail=1
fi
if [ "$(cat "$LOGS/src.audit")" = "$(cat "$LOGS/dst.audit")" ]; then
  echo "PASS audit count $(cat "$LOGS/dst.audit")"
else
  echo "FAIL audit count $(cat "$LOGS/src.audit") vs $(cat "$LOGS/dst.audit")"; fail=1
fi
exit $fail
