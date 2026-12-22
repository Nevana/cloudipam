#!/usr/bin/env bash
# Deploys the Helm chart to Rancher Desktop's K3s and serves it through the
# bundled Traefik as Gateway API implementation, then smoke-tests it through
# the Gateway. The demo estate is loaded into an empty database. The release stays
# up for the browser; `down` removes it.
# Used by `make k3s-up` and `make k3s-down`.
#   scripts/helm-k3s.sh [up|down]
# Env: K3S_CONTEXT (rancher-desktop), K3S_NAMESPACE (cloud-ipam), K3S_HOST (ipam.k3s.test),
#      K3S_ADMIN_PASSWORD (k3s-admin-password-1), CONTAINER (nerdctl or docker),
#      K3S_GATEWAY (shared: attach to kube-system/traefik-gateway; own: the chart's own
#      Gateway, gateway.create, on Traefik's web entrypoint).
set -euo pipefail
cd "$(dirname "$0")/.."

CTX=${K3S_CONTEXT:-rancher-desktop}
NS=${K3S_NAMESPACE:-cloud-ipam}
HOST=${K3S_HOST:-ipam.k3s.test}
GATEWAY=${K3S_GATEWAY:-shared}
case $GATEWAY in shared | own) ;; *) echo "K3S_GATEWAY must be shared or own" >&2; exit 1 ;; esac
ADMIN_PW=${K3S_ADMIN_PASSWORD:-k3s-admin-password-1}
if [ -z "${CONTAINER:-}" ]; then command -v nerdctl >/dev/null 2>&1 && CONTAINER=nerdctl || CONTAINER=docker; fi
CHART=deploy/helm/cloud-ipam
RELEASE=ipam
IMAGE=cloud-ipam:k3s

# Rancher Desktop forwards the API server to 127.0.0.1:6443. When that
# forwarding is broken, talk to the VM directly with a copy of the kubeconfig;
# the user's own kubeconfig is never changed.
if ! kubectl --context "$CTX" get --raw /livez >/dev/null 2>&1; then
  command -v rdctl >/dev/null || { echo "cluster $CTX not reachable; is Kubernetes on in Rancher Desktop?" >&2; exit 1; }
  for ip in $(rdctl shell ip -4 -o addr show 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | grep -vE '^(127|10)\.'); do
    if curl -sk -m 2 -o /dev/null "https://$ip:6443/livez"; then vm=$ip; break; fi
  done
  [ -n "${vm:-}" ] || { echo "cluster $CTX not reachable, also not through the Rancher Desktop VM" >&2; exit 1; }
  tmp=$(mktemp)
  trap 'rm -f "$tmp"' EXIT
  kubectl config view --raw --context "$CTX" --minify >"$tmp"
  export KUBECONFIG=$tmp
  kubectl config set-cluster "$(kubectl config view -o jsonpath='{.clusters[0].name}')" \
    --server "https://$vm:6443" --tls-server-name localhost >/dev/null
  echo "note: 127.0.0.1:6443 is not forwarded; using the VM at $vm (restart Rancher Desktop to fix the forwarding)"
fi
k() { kubectl --context "$CTX" -n "$NS" "$@"; }
kk() { kubectl --context "$CTX" "$@"; }

if [ "${1:-up}" = down ]; then
  helm --kube-context "$CTX" uninstall $RELEASE -n "$NS" --ignore-not-found
  kk delete namespace "$NS" --ignore-not-found
  echo "removed. Traefik keeps its Gateway provider; undo with: kubectl -n kube-system delete helmchartconfig traefik"
  exit 0
fi

echo "== Gateway: Traefik's Gateway API provider"
if kk -n kube-system get helmchartconfig traefik >/dev/null 2>&1 &&
   [ -z "$(kk -n kube-system get helmchartconfig traefik -o jsonpath='{.metadata.annotations.cloud-ipam/managed-by}')" ]; then
  # Never overwrite someone's own Traefik configuration.
  if ! grep -q kubernetesGateway <<<"$(kk -n kube-system get helmchartconfig traefik -o jsonpath='{.spec.valuesContent}')"; then
    echo "kube-system/helmchartconfig traefik exists and does not enable kubernetesGateway;" >&2
    echo "merge test/helm/traefik-gateway.yaml into it, then run this again" >&2
    exit 1
  fi
else
  kk apply -f test/helm/traefik-gateway.yaml >/dev/null
fi
for _ in $(seq 90); do
  [ "$(kk -n kube-system get gateway traefik-gateway -o jsonpath='{.status.conditions[?(@.type=="Programmed")].status}' 2>/dev/null)" = True ] && break
  sleep 2
done
[ "$(kk -n kube-system get gateway traefik-gateway -o jsonpath='{.status.conditions[?(@.type=="Programmed")].status}')" = True ] ||
  { echo "Gateway kube-system/traefik-gateway is not programmed" >&2; exit 1; }
LB=$(kk -n kube-system get svc traefik -o jsonpath='{.status.loadBalancer.ingress[0].ip}')

echo "== image $IMAGE (into the cluster's image store)"
if [ "$CONTAINER" = nerdctl ]; then
  nerdctl --namespace k8s.io build -q -t $IMAGE . >/dev/null
else
  docker build -q -t $IMAGE . >/dev/null # Rancher Desktop with dockerd shares images with K3s
fi

echo "== namespace $NS: PostgreSQL, S3, secrets"
kk create namespace "$NS" --dry-run=client -o yaml | kk apply -f - >/dev/null
kk label namespace "$NS" pod-security.kubernetes.io/enforce=restricted --overwrite >/dev/null
k apply -f test/helm/deps.yaml >/dev/null
k rollout status deploy/postgres deploy/s3 --timeout 180s >/dev/null
for _ in $(seq 30); do k exec deploy/postgres -- psql -U postgres -d ipam -Atqc 'SELECT 1' >/dev/null 2>&1 && break; sleep 2; done
secret() { k create secret generic "$1" "${@:2}" --dry-run=client -o yaml | k apply -f - >/dev/null; }
secret ipam-db --from-literal=DATABASE_URL='postgres://ipam:ipam@postgres:5432/ipam?sslmode=disable'
secret ipam-backup-db --from-literal=DATABASE_URL='postgres://ipam:ipam@postgres:5432/ipam?sslmode=disable'
secret ipam-restore-check-db --from-literal=DATABASE_URL='postgres://restore_check:restore@postgres:5432/ipam_restore_check?sslmode=disable'
secret ipam-bootstrap --from-literal=IPAM_BOOTSTRAP_ADMIN_PASSWORD="$ADMIN_PW"
secret s3-credentials --from-literal=AWS_ACCESS_KEY_ID=s3-test --from-literal=AWS_SECRET_ACCESS_KEY=s3-test-secret

echo "== helm upgrade --install $RELEASE"
build=$(date +%s) # the tag never changes, so roll the pods on every run
own=() # Traefik maps a listener to the entrypoint with its port: web is 8000.
[ "$GATEWAY" = own ] && own=(--set gateway.create.enabled=true --set gateway.create.className=traefik --set gateway.create.protocol=HTTP --set gateway.create.port=8000)
helm --kube-context "$CTX" upgrade --install $RELEASE $CHART -n "$NS" -f $CHART/ci/k3s-values.yaml \
  --set publicURL="http://$HOST" --set-string "scheduling.podAnnotations.cloud-ipam/build=$build" "${own[@]}" \
  --wait --timeout 5m >/dev/null
helm --kube-context "$CTX" test $RELEASE -n "$NS" --timeout 2m >/dev/null && echo "PASS helm test"

fail=0
check() { if eval "$2"; then echo "PASS $1"; else echo "FAIL $1"; fail=1; fi; }
route_ok() { [ "$(k get httproute $RELEASE -o jsonpath='{.status.parents[0].conditions[?(@.type=="Accepted")].status}')" = True ]; }
for _ in $(seq 30); do route_ok && break; sleep 2; done
gwname="kube-system/traefik-gateway"; [ "$GATEWAY" = own ] && gwname="$NS/$RELEASE (the chart's own)"
check "HTTPRoute accepted by $gwname" route_ok
# Through Traefik, with the hostname but without DNS.
gw() { curl -s --resolve "$HOST:80:$LB" -m 10 "$@"; }
for _ in $(seq 30); do [ "$(gw -o /dev/null -w '%{http_code}' "http://$HOST/readyz")" = 200 ] && break; sleep 2; done
check "/readyz through the Gateway" '[ "$(gw -o /dev/null -w "%{http_code}" "http://$HOST/readyz")" = 200 ]'
check "UI through the Gateway" 'gw "http://$HOST/" | grep -qi "<html"'
jar=$(mktemp)
check "sign in through the Gateway" 'gw -c "$jar" -o /dev/null -w "%{http_code}" -X POST "http://$HOST/v1/auth/login" -H "Content-Type: application/json" -H "Origin: http://$HOST" \
  -d "{\"email\":\"admin@cloud-ipam.local\",\"password\":\"$ADMIN_PW\"}" | grep -qx 200 && gw -b "$jar" "http://$HOST/v1/auth/me" | grep -q admin@cloud-ipam.local'
rm -f "$jar"
leads() { grep -q "leading the background workers" <<<"$(k logs -l app.kubernetes.io/component=worker --tail=-1)"; }
for _ in $(seq 30); do leads && break; sleep 2; done # election takes a few seconds after start
check "a worker leads" leads

# The demo estate is loaded once, into an empty database (seed-demo.sh refuses to re-run).
if [ "$(k exec deploy/postgres -- psql -U ipam -d ipam -Atqc 'SELECT count(*) FROM ipam.orgs')" = 0 ]; then
  echo "== demo data: scripts/seed-demo.sh through the Gateway"
  seed=$(mktemp -d)
  printf 'resolve = "%s:80:%s"\n' "$HOST" "$LB" >"$seed/.curlrc" # curl reads CURL_HOME/.curlrc: no DNS needed
  if CURL_HOME=$seed IPAM_URL="http://$HOST" IPAM_ADMIN_PASSWORD="$ADMIN_PW" ./scripts/seed-demo.sh >/dev/null; then
    echo "PASS demo data loaded"
  else
    echo "FAIL demo data (needs curl and jq; a partial load stays: make k3s-down, then make k3s-up)"; fail=1
  fi
  rm -rf "$seed"
fi

# *.localhost reaches Traefik only while Rancher Desktop forwards port 80 to localhost.
hosts="needs: $LB $HOST in /etc/hosts (once: echo '$LB $HOST' | sudo tee -a /etc/hosts)"
[ "$HOST" != "${HOST%.localhost}" ] && hosts="needs Rancher Desktop to forward port 80 to localhost"
cat <<EOF

cloud-ipam on K3s: http://$HOST  (Gateway $gwname at $LB)
  $hosts
  sign in: admin@cloud-ipam.local / $ADMIN_PW
  remove:  make k3s-down
EOF
exit $fail
