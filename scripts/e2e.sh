#!/usr/bin/env bash
# Runs end-to-end suites, each against its own freshly created database and a
# bin/ipamd started for it on 127.0.0.1:18080. Used by `make test-e2e` and
# `make test-ui`; expects the compose `db` service to be running.
#   ./scripts/e2e.sh api audit transfer logexport webhook ratelimit cli iam managed demo ui
# (integrations needs the real services: use `make test-integrations`; load is `make test-load`)
# Env: COMPOSE (default "nerdctl compose" if installed, else "docker compose"), IPAM_DB_PASSWORD, IPAM_DB_PORT,
#      E2E_PORT (18080), E2E_WEBHOOK_PORT (18090), E2E_SMTP_PORT (18025), E2E_IDP_PORT (9999), SHOTS (./shots, UI screenshots), PLAYWRIGHT_MODULE.
set -euo pipefail
cd "$(dirname "$0")/.."

if [ -z "${COMPOSE:-}" ]; then # same detection as the Makefile
  if command -v nerdctl >/dev/null 2>&1; then COMPOSE="nerdctl compose"; else COMPOSE="docker compose"; fi
fi
DB_PASSWORD=${IPAM_DB_PASSWORD:-ipam}
DB_PORT=${IPAM_DB_PORT:-5432}
PORT=${E2E_PORT:-18080}
WH_PORT=${E2E_WEBHOOK_PORT:-18090} # the webhook suite's receiver
SMTP_PORT=${E2E_SMTP_PORT:-18025}   # the mailbox of the webhook, iam and ui suites
IDP_PORT=${E2E_IDP_PORT:-9999}         # the iam suite's fake identity provider
BASE="http://127.0.0.1:$PORT"
ADMIN_PW=e2e-admin-password-1
MFA_KEY=$(head -c 32 /dev/urandom | base64) # random per run, so no key sits in the repository; stable across server restarts within a run
DB=ipam_e2e
LOGS=$(mktemp -d)
pids=()

stop() {
  for p in "${pids[@]:-}"; do [ -n "$p" ] && { kill "$p"; wait "$p"; } 2>/dev/null || true; done
  pids=()
}
trap 'stop; rm -rf "$LOGS"' EXIT

fresh_db() {
  $COMPOSE exec -T db psql -v ON_ERROR_STOP=1 -U ipam -d postgres -q \
    -c "DROP DATABASE IF EXISTS $DB WITH (FORCE)" -c "CREATE DATABASE $DB"
}

# What the managed suite's deployment declares (IPAM_MANAGED_SETTINGS, IPAM_MANAGED_IAM).
MANAGED_SETTINGS='{"audit_retention_days": 400, "invite_valid_hours": 48, "dashboard_default_layout": [{"panel": "Alerts", "x": 0, "y": 0, "w": 12, "h": 6}],
  "webhooks": [{"name": "ops", "kind": "slack", "url_env": "IPAM_WEBHOOK_E2E_SLACK_URL", "enabled": true}]}'
MANAGED_IAM='{"identity_providers": [{"id": "corp", "kind": "keycloak", "display_name": "Corp SSO",
  "issuer": "https://sso.example.invalid/realms/corp", "client_id": "ipam", "client_secret_env": "FAKE_IDP_SECRET"}],
  "groups": [{"name": "netops", "mappings": [{"provider": "corp", "external_group": "netops"}], "roles": ["roles/ipam.editor"]}],
  "service_accounts": [{"name": "sa-backup", "roles": ["roles/ipam.viewer"], "token_env": "IPAM_E2E_SA_TOKEN"}]}'

start_server() { # start_server <suite>; suites run with roomy limits, ratelimit with tight ones
  local RL_PRINCIPAL RL_IP MS="" MI="" DEMO=off SMTP=""
  case "$1" in webhook | iam | ui) SMTP=127.0.0.1 ;; esac # the others run without mail
  case "$1" in demo | ui) DEMO=on ;; esac
  [ "$1" = ratelimit ] && { RL_PRINCIPAL=1/s,5; RL_IP=1000/s,10000; }
  [ "$1" = managed ] && { MS=$MANAGED_SETTINGS; MI=$MANAGED_IAM; }
  IPAM_DATABASE_URL="postgres://ipam:$DB_PASSWORD@127.0.0.1:$DB_PORT/$DB?sslmode=disable" \
  IPAM_LISTEN_ADDR="127.0.0.1:$PORT" \
  IPAM_PUBLIC_URL="$BASE" \
  IPAM_BOOTSTRAP_ADMIN_EMAIL=admin@cloudipam.local \
  IPAM_BOOTSTRAP_ADMIN_PASSWORD="$ADMIN_PW" \
  IPAM_RATE_LIMIT_PRINCIPAL="${RL_PRINCIPAL:-1000/s,10000}" \
  IPAM_RATE_LIMIT_IP="${RL_IP:-1000/s,10000}" \
  IPAM_MFA_KEY="$MFA_KEY" \
  IPAM_DEMO="$DEMO" \
  IPAM_SMTP_HOST="$SMTP" IPAM_SMTP_PORT="$SMTP_PORT" IPAM_SMTP_TLS=none IPAM_SMTP_FROM=ipam@acme.test \
  FAKE_IDP_SECRET=s3cret \
  IPAM_LOG_EXPORT_E2E_SPLUNK_TOKEN=e2e-hec-token \
  IPAM_LOG_EXPORT_E2E_REAL_SPLUNK_TOKEN=11111111-1111-1111-1111-111111111111 \
  IPAM_LOG_EXPORT_E2E_BAD_SPLUNK_TOKEN=22222222-2222-2222-2222-222222222222 \
  IPAM_WEBHOOK_E2E_SLACK_URL="http://127.0.0.1:$WH_PORT/slack" \
  IPAM_WEBHOOK_E2E_TEAMS_URL="http://127.0.0.1:$WH_PORT/teams" \
  IPAM_WEBHOOK_E2E_JSON_URL="http://127.0.0.1:$WH_PORT/json" \
  IPAM_WEBHOOK_E2E_BAD_URL="http://127.0.0.1:$WH_PORT/fail" \
  IPAM_WEBHOOK_E2E_SECRET=whsec-e2e \
  IPAM_MANAGED_SETTINGS="$MS" IPAM_MANAGED_IAM="$MI" \
  IPAM_E2E_SA_TOKEN=ipam_t_e2e-managed-service-account-token-0123456789 \
    bin/ipamd >"$LOGS/ipamd-$1.log" 2>&1 &
  pids+=($!)
  for _ in $(seq 60); do
    curl -fsS "$BASE/readyz" >/dev/null 2>&1 && return 0
    sleep 0.5
  done
  echo "ipamd did not become ready; log:" >&2
  cat "$LOGS/ipamd-$1.log" >&2
  return 1
}

fail=0
for suite in "$@"; do
  echo "=== e2e: $suite"
  fresh_db
  start_server "$suite"
  case "$suite" in
    api)   python3 test/e2e/api_test.py "$BASE" "$ADMIN_PW" || fail=1 ;;
    audit) python3 test/e2e/audit_test.py "$BASE" "$ADMIN_PW" || fail=1 ;;
    transfer) python3 test/e2e/transfer_test.py "$BASE" "$ADMIN_PW" || fail=1 ;;
    cli) python3 test/e2e/cli_test.py "$BASE" "$ADMIN_PW" bin/ipamctl || fail=1 ;;
    load)
      $COMPOSE exec -T db psql -v ON_ERROR_STOP=1 -U ipam -d "$DB" -q <test/e2e/load.sql
      python3 test/e2e/load_test.py "$BASE" "$ADMIN_PW" || fail=1
      ;;
    ratelimit) python3 test/e2e/ratelimit_test.py "$BASE" "$ADMIN_PW" || fail=1 ;;
    logexport) python3 test/e2e/logexport_test.py "$BASE" "$ADMIN_PW" || fail=1 ;;
    webhook) python3 test/e2e/webhook_test.py "$BASE" "$ADMIN_PW" "$WH_PORT" "$SMTP_PORT" || fail=1 ;;
    integrations) # needs the services of docker-compose.integrations.yml; see `make test-integrations`
      E2E_ELASTIC_URL="http://127.0.0.1:${IPAM_IT_ELASTIC_PORT:-19200}" \
      E2E_SPLUNK_HEC_URL="http://127.0.0.1:${IPAM_IT_SPLUNK_HEC_PORT:-18088}" \
      E2E_SPLUNK_MGMT_URL="https://127.0.0.1:${IPAM_IT_SPLUNK_MGMT_PORT:-18089}" \
      E2E_SPLUNK_PASSWORD="${IPAM_IT_SPLUNK_PASSWORD:-it-splunk-password-1}" \
      E2E_ALERTMANAGER_URL="http://127.0.0.1:${IPAM_IT_ALERTMANAGER_PORT:-19093}" \
        python3 test/e2e/integrations_test.py "$BASE" "$ADMIN_PW" || fail=1 ;;
    managed) # the same checks before and after a restart
      python3 test/e2e/managed_test.py "$BASE" "$ADMIN_PW" first || fail=1
      stop
      start_server managed
      python3 test/e2e/managed_test.py "$BASE" "$ADMIN_PW" restarted || fail=1
      ;;
    iam)
      bin/fakeidp -addr "127.0.0.1:$IDP_PORT" >"$LOGS/fakeidp.log" 2>&1 &
      pids+=($!)
      sleep 0.5
      python3 test/e2e/iam_test.py "$BASE" "$ADMIN_PW" "http://127.0.0.1:$IDP_PORT" "$SMTP_PORT" || fail=1
      ;;
    demo) # with demo mode, then after a restart without it
      export DEMO_TOKEN_FILE="$LOGS/demo-token"
      python3 test/e2e/demo_test.py "$BASE" "$ADMIN_PW" bin/ipamctl on || fail=1
      stop
      start_server demo-off
      python3 test/e2e/demo_test.py "$BASE" "$ADMIN_PW" bin/ipamctl off || fail=1
      ;;
    ui)
      IPAM_URL="$BASE" IPAM_ADMIN_PASSWORD="$ADMIN_PW" ./scripts/seed-demo.sh >/dev/null
      # A month of history, so the trend charts have a line and a forecast to draw.
      $COMPOSE exec -T db psql -v ON_ERROR_STOP=1 -U ipam -d "$DB" -q <<'SQL'
INSERT INTO ipam.capacity_history (node_kind, node_id, family, day, allocated, total)
SELECT h.node_kind, h.node_id, h.family, h.day - i, h.allocated * (30 - i) / 30, h.total
FROM (SELECT 'block' AS node_kind, b.id AS node_id, CASE family(b.cidr) WHEN 4 THEN 'ipv4' ELSE 'ipv6' END AS family,
             (now() AT TIME ZONE 'UTC')::date AS day, c.allocated, c.total
        FROM ipam.block_capacity c JOIN ipam.ip_blocks b ON b.id = c.block_id
      UNION ALL
      SELECT 'stage', s.id, CASE family(s.cidr) WHEN 4 THEN 'ipv4' ELSE 'ipv6' END, (now() AT TIME ZONE 'UTC')::date, c.allocated, c.total
        FROM ipam.stage_capacity c JOIN ipam.stages s ON s.id = c.stage_id) h
CROSS JOIN generate_series(1, 29) i
ON CONFLICT DO NOTHING;
SQL
      mkdir -p "${SHOTS:-shots}"
      E2E_SMTP_PORT="$SMTP_PORT" ADMIN_PASSWORD="$ADMIN_PW" node test/e2e/ui_test.js "$BASE" "${SHOTS:-shots}" || fail=1
      ;;
    *) echo "unknown suite: $suite (api, audit, transfer, logexport, webhook, ratelimit, cli, integrations, iam, managed, demo, ui)" >&2; fail=1 ;;
  esac
  [ "$fail" = 0 ] || { echo "--- ipamd log ($suite):"; tail -n 40 "$LOGS/ipamd-$suite.log"; }
  stop
done

$COMPOSE exec -T db psql -U ipam -d postgres -qc "DROP DATABASE IF EXISTS $DB WITH (FORCE)" || true
exit $fail
