#!/usr/bin/env bash
# Builds the browser demo into demo/dist: starts a throwaway cloudipam, fills it
# with sample networks, records its answers and checks that demo/demo.js gives
# the same ones. Used by `make demo`, which starts PostgreSQL and builds ipamd.
# `demo.sh video` (`make demo-video`) records the README's tour of the web UI instead.
# Env: COMPOSE (default "docker compose"), IPAM_DB_PASSWORD, IPAM_DB_PORT, DEMO_PORT (18081),
#      PSQL (a psql command for the server, default: psql in the compose `db` service).
set -euo pipefail
cd "$(dirname "$0")/.."

read -ra psql <<<"${PSQL:-${COMPOSE:-docker compose} exec -T db psql -U ipam}"
PORT=${DEMO_PORT:-18081}
BASE="http://127.0.0.1:$PORT"
ADMIN_PW=demo-admin-password-1
DB=ipam_demo
TMP=$(mktemp -d)
pid=

sql() { "${psql[@]}" -v ON_ERROR_STOP=1 -q "$@" >/dev/null; }
stop() {
  [ -z "$pid" ] || { kill "$pid" && wait "$pid"; } 2>/dev/null || true
  pid=
}
start() {
  IPAM_DATABASE_URL="postgres://ipam:${IPAM_DB_PASSWORD:-ipam}@127.0.0.1:${IPAM_DB_PORT:-5432}/$DB?sslmode=disable" \
  IPAM_LISTEN_ADDR="127.0.0.1:$PORT" IPAM_PUBLIC_URL="$BASE" IPAM_RATE_LIMIT=off \
  IPAM_BOOTSTRAP_ADMIN_EMAIL=admin@cloudipam.local IPAM_BOOTSTRAP_ADMIN_PASSWORD="$ADMIN_PW" \
    bin/ipamd >>"$TMP/ipamd.log" 2>&1 &
  pid=$!
  for _ in $(seq 60); do
    curl -fsS "$BASE/readyz" >/dev/null 2>&1 && return 0
    sleep 0.5
  done
  echo "ipamd did not become ready; log:" >&2
  cat "$TMP/ipamd.log" >&2
  return 1
}
evaluated() { # waits until the alerts and forecasts are there
  for _ in $(seq 60); do
    [ "$("${psql[@]}" -d "$DB" -Atc "SELECT count(*) FROM ipam.evaluation")" = 0 ] || break
    sleep 0.5
  done
}
trap 'stop; sql -d postgres -c "DROP DATABASE IF EXISTS ipam_demo WITH (FORCE)" -c "DROP DATABASE IF EXISTS ipam_demo_video WITH (FORCE)" || true; rm -rf "$TMP"' EXIT

sql -d postgres -c "DROP DATABASE IF EXISTS $DB WITH (FORCE)" -c "CREATE DATABASE $DB"
start
python3 demo/seed.py "$BASE" "$ADMIN_PW"
stop
sql -d "$DB" <demo/age.sql

if [ "${1:-}" = video ]; then
  DB=ipam_demo_video
  for device in desktop mobile; do
    for mode in dark light; do # each on a fresh copy, because the tour adds a subnetwork
      sql -d postgres -c "DROP DATABASE IF EXISTS $DB WITH (FORCE)" -c "CREATE DATABASE $DB TEMPLATE ipam_demo"
      start
      evaluated
      node demo/video.js "$BASE" "$device" "$mode" "docs/images/demo-$device-$mode.gif"
      stop
    done
  done
  exit
fi

start # evaluates the alerts and forecasts with the new history
evaluated
python3 demo/record.py "$BASE" "$TMP/data.json"
curl -fsS "$BASE/openapi.json" -o "$TMP/openapi.json"
node demo/check.mjs "$BASE" "$TMP/data.json"
python3 demo/build.py "$TMP/data.json" "$TMP/openapi.json"
echo "built demo/dist"
