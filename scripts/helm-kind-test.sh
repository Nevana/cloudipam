#!/usr/bin/env bash
# Installs the Helm chart into a throwaway kind cluster and proves it works:
# Secrets from External Secrets Operator, migrate hook, api and worker ready,
# helm test, the HTTPRoute, managed settings, one leading worker and failover,
# a backup to an S3 server in the cluster, a restore-check of that backup and
# the backup hook of helm upgrade.
# Used by `make test-helm` and CI. Needs kind, kubectl, helm and a container engine.
# Env: KIND_CLUSTER (cloud-ipam-helm), CONTAINER (docker or nerdctl), KEEP_CLUSTER=1 to keep it.
set -euo pipefail
cd "$(dirname "$0")/.."

if [ -z "${CONTAINER:-}" ]; then command -v nerdctl >/dev/null 2>&1 && CONTAINER=nerdctl || CONTAINER=docker; fi
[ "$CONTAINER" = nerdctl ] && export KIND_EXPERIMENTAL_PROVIDER=nerdctl
CLUSTER=${KIND_CLUSTER:-cloud-ipam-helm}
NS=ipam
IMAGE=cloud-ipam:kind-test
CHART=deploy/helm/cloud-ipam
GATEWAY_API=https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.3.0/standard-install.yaml
k() { kubectl --context "kind-$CLUSTER" -n $NS "$@"; }
psql_db() { k exec deploy/postgres -- psql -U postgres -d "$1" -v ON_ERROR_STOP=1 -Atq -c "$2"; }

# shellcheck disable=SC2329 # run by the EXIT trap below
cleanup() {
  status=$?
  if [ "$status" -ne 0 ]; then
    k get pods,jobs 2>/dev/null || true
    for p in $(k get pods -o name 2>/dev/null); do echo "== $p"; k logs "$p" --all-containers --tail 30 2>/dev/null || true; done
  fi
  [ "${KEEP_CLUSTER:-}" = 1 ] || kind delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
  exit "$status"
}
trap cleanup EXIT

echo "== cluster and image"
grep -qx "$CLUSTER" <<<"$(kind get clusters 2>/dev/null)" || kind create cluster --name "$CLUSTER" --wait 120s
$CONTAINER build -q -t $IMAGE . >/dev/null
if [ "$CONTAINER" = nerdctl ]; then
  # kind load does not work with nerdctl; import into the node's containerd directly.
  $CONTAINER save $IMAGE | $CONTAINER exec -i "$CLUSTER-control-plane" ctr -n k8s.io images import --all-platforms - >/dev/null
else
  kind load docker-image $IMAGE --name "$CLUSTER"
fi
kubectl --context "kind-$CLUSTER" create namespace $NS --dry-run=client -o yaml | kubectl --context "kind-$CLUSTER" apply -f - >/dev/null
kubectl --context "kind-$CLUSTER" label namespace $NS pod-security.kubernetes.io/enforce=restricted --overwrite >/dev/null

echo "== PostgreSQL and S3"
k apply -f test/helm/deps.yaml >/dev/null
k rollout status deploy/postgres deploy/s3 --timeout 180s >/dev/null
for _ in $(seq 30); do psql_db ipam 'SELECT 1' >/dev/null 2>&1 && break; sleep 2; done # init script done

echo "== External Secrets Operator (fake provider) and Gateway API CRDs"
kubectl --context "kind-$CLUSTER" apply -f $GATEWAY_API >/dev/null
helm --kube-context "kind-$CLUSTER" upgrade --install external-secrets external-secrets \
  --repo https://charts.external-secrets.io -n external-secrets --create-namespace --wait --timeout 5m >/dev/null
kubectl --context "kind-$CLUSTER" apply -f - >/dev/null <<'YAML'
apiVersion: external-secrets.io/v1
kind: ClusterSecretStore
metadata: {name: fake}
spec:
  provider:
    fake:
      data:
        - {key: app-url, value: "postgres://ipam:ipam@postgres:5432/ipam?sslmode=disable"}
        - {key: restore-url, value: "postgres://restore_check:restore@postgres:5432/ipam_restore_check?sslmode=disable"}
        - {key: admin-password, value: kind-admin-password-1}
        - {key: backup-token, value: ipam_t_kind-backup-token-from-the-secret-0123456789}
        - {key: oidc-corp, value: kind-oidc-client-secret}
        - {key: webhook-slack, value: "https://hooks.slack.invalid/services/T0/B0/x"}
        - {key: s3-key, value: s3-test}
        - {key: s3-secret, value: s3-test-secret}
YAML

echo "== helm install (migrate hook, api, worker)"
helm --kube-context "kind-$CLUSTER" upgrade --install ipam $CHART -n $NS -f $CHART/ci/kind-values.yaml --wait --timeout 5m
helm --kube-context "kind-$CLUSTER" test ipam -n $NS --timeout 2m >/dev/null && echo "PASS helm test"

fail=0
check() { if eval "$2"; then echo "PASS $1"; else echo "FAIL $1"; fail=1; fi; }
check "two api pods ready" '[ "$(k get deploy ipam-api -o jsonpath={.status.readyReplicas})" = 2 ]'
check "two workers ready" '[ "$(k get deploy ipam-worker -o jsonpath={.status.readyReplicas})" = 2 ]'
check "secrets from ExternalSecrets" '[ "$(k get secret ipam-db -o jsonpath={.data.DATABASE_URL} | base64 -d)" = "postgres://ipam:ipam@postgres:5432/ipam?sslmode=disable" ]'
check "HTTPRoute created" '[ "$(k get httproute ipam -o jsonpath={.spec.hostnames[0]})" = ipam.test ]'
check "managed settings applied" '[ "$(psql_db ipam "SELECT alertmanager_url || '\''|'\'' || alert_eval_interval_seconds || '\''|'\'' || audit_retention_days FROM ipam.settings")" = "http://alertmanager.invalid:9093|30|400" ]'
check "managed dashboard default applied" '[ "$(psql_db ipam "SELECT dashboard_default_layout->0->>'\''panel'\'' FROM ipam.settings")" = Alerts ]'
check "managed identity provider applied" '[ "$(psql_db ipam "SELECT kind FROM ipam.identity_providers WHERE id = '\''corp'\''")" = keycloak ]'
check "managed group mapped and bound at the root" '[ "$(psql_db ipam "SELECT m.external_group || '\''|'\'' || b.role FROM ipam.groups g JOIN ipam.group_mappings m ON m.group_id = g.id JOIN ipam.iam_bindings b ON b.group_id = g.id WHERE g.name = '\''netops'\''")" = "netops|roles/ipam.editor" ]'
check "managed service account has its token" '[ "$(psql_db ipam "SELECT count(*) FROM ipam.sessions s JOIN ipam.users u ON u.id = s.user_id WHERE u.display_name = '\''sa-backup'\'' AND s.revoked_at IS NULL")" = 1 ]'
check "managed webhook applied" '[ "$(psql_db ipam "SELECT name || '\''|'\'' || url_env FROM ipam.webhook_targets")" = "ops-slack|IPAM_WEBHOOK_SLACK_URL" ]'
leaders() { for p in $(k get pods -l app.kubernetes.io/component=worker -o name); do grep -q "leading the background workers" <<<"$(k logs "$p" 2>/dev/null)" && echo "$p"; done; true; }
for _ in $(seq 15); do [ -n "$(leaders)" ] && break; sleep 2; done
first=$(leaders)
check "exactly one worker leads" '[ "$(echo "$first" | grep -c .)" = 1 ]'
k delete "$first" --wait=false >/dev/null
for _ in $(seq 30); do now=$(leaders | grep -vx "$first" || true); [ -n "$now" ] && break; sleep 2; done
check "a standby takes over" '[ -n "$now" ]'
for _ in $(seq 30); do [ "$(psql_db ipam 'SELECT count(*) FROM ipam.evaluation')" = 1 ] && break; sleep 2; done
check "worker stored an evaluation" '[ "$(psql_db ipam "SELECT count(*) FROM ipam.evaluation")" = 1 ]'
# shellcheck disable=SC2034 # used by the check() strings below
proxy=/api/v1/namespaces/$NS/services/ipam-worker:http/proxy
check "worker serves probes, no API" 'k get --raw "$proxy/readyz" >/dev/null && ! k get --raw "$proxy/v1/status" >/dev/null 2>&1'

echo "== backup, then restore-check"
k create job backup-now --from=cronjob/ipam-backup >/dev/null
k wait --for=condition=complete job/backup-now --timeout 180s >/dev/null
check "dump in the bucket" 'k exec deploy/s3 -- ls /data/ipam-backups/ipam/db | grep -Eq "^ipam-.*-m[0-9]+\.dump$"'
k create job restore-now --from=cronjob/ipam-restore-check >/dev/null
k wait --for=condition=complete job/restore-now --timeout 300s >/dev/null
check "restore-check passed" 'k logs job/restore-now -c verify | grep -qx PASS'
check "scratch database wiped" '[ "$(psql_db ipam_restore_check "SELECT count(*) FROM pg_tables WHERE schemaname = '\''ipam'\''")" = 0 ]'

echo "== export with the managed service account's token"
k create job export-now --from=cronjob/ipam-backup-export >/dev/null
k wait --for=condition=complete job/export-now --timeout 180s >/dev/null
check "export in the bucket" 'k exec deploy/s3 -- ls /data/ipam-backups/ipam/exports | grep -Eq "^export-.*\.yaml$"'

echo "== helm upgrade dumps first"
dumps() { k exec deploy/s3 -- ls /data/ipam-backups/ipam/db | grep -c '\.dump$'; }
# shellcheck disable=SC2034 # used by the check() strings below
before=$(dumps)
sleep 1 # dump names have second resolution
helm --kube-context "kind-$CLUSTER" upgrade ipam $CHART -n $NS -f $CHART/ci/kind-values.yaml --set logLevel=debug --wait --timeout 5m >/dev/null
check "pre-upgrade backup in the bucket" '[ "$(dumps)" -gt "$before" ]'
exit $fail
