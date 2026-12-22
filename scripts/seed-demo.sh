#!/usr/bin/env bash
# Seeds a running cloud-ipam with a small multi-cloud demo estate and a few
# demo users with role bindings.
#   IPAM_ADMIN_PASSWORD=… ./scripts/seed-demo.sh        # signs in as the bootstrap admin
#   IPAM_TOKEN=ipam_t_… ./scripts/seed-demo.sh          # or uses an API token
#   IPAM_URL=http://host:8080 …                         # default http://localhost:8080
# Requires curl and jq. Run once on an empty database.
set -euo pipefail

URL="${IPAM_URL:-http://localhost:8080}"
AUTH=()
if [ -n "${IPAM_TOKEN:-}" ]; then
  AUTH=(-H "Authorization: Bearer $IPAM_TOKEN")
else
  : "${IPAM_ADMIN_PASSWORD:?set IPAM_ADMIN_PASSWORD (bootstrap admin) or IPAM_TOKEN}"
  JAR=$(mktemp)
  trap 'rm -f "$JAR"' EXIT
  jq -n --arg e "${IPAM_ADMIN_EMAIL:-admin@cloud-ipam.local}" --arg p "$IPAM_ADMIN_PASSWORD" '{email: $e, password: $p}' |
    curl -sS -c "$JAR" -X POST "$URL/v1/auth/login" -H 'Content-Type: application/json' -d @- | jq -e .user >/dev/null ||
    { echo "admin sign-in failed" >&2; exit 1; }
  AUTH=(-b "$JAR")
fi

post() { # post <path> <json> → prints the created resource id
  local out
  # The server's rate limit answers 429 with Retry-After; curl waits and repeats.
  # A repeat prints a second body, so read the last one.
  out=$(curl -sS --retry 5 "${AUTH[@]}" -X POST "$URL$1" -H 'Content-Type: application/json' -d "$2")
  if ! id=$(jq -ers 'last.id' <<<"$out" 2>/dev/null); then
    echo "POST $1 failed: $out" >&2
    exit 1
  fi
  echo "$id"
}

echo "seeding $URL"

# ── eu.region.acme on STACKIT ────────────────────────────────────────────────
acme=$(post /v1/orgs '{"name":"eu.region.acme","display_name":"ACME Europe","hyperscaler":"stackit","labels":{"cost-center":"4711","owner":"platform"}}')
core=$(post "/v1/orgs/$acme/blocks" '{"name":"core-eu-1","cidr":"10.0.0.0/16","description":"Primary EU address space"}')
prod=$(post "/v1/blocks/$core/stages" '{"stage_type":"prod","cidr":"10.0.0.0/18"}')
int=$(post "/v1/blocks/$core/stages" '{"stage_type":"int","prefix_length":19}')
dev=$(post "/v1/blocks/$core/stages" '{"stage_type":"dev","prefix_length":19}')
shared=$(post "/v1/blocks/$core/stages" '{"stage_type":"shared","prefix_length":20}')

nodes=$(post "/v1/stages/$prod/subnetworks" '{"name":"k8s-nodes-a","subnet_type":"internal","cidr":"10.0.0.0/20","region":"eu01"}')
post "/v1/subnetworks/$nodes/secondary-ranges" '{"name":"pods","kind":"pods","cidr":"100.64.0.0/14"}' >/dev/null
post "/v1/subnetworks/$nodes/secondary-ranges" '{"name":"services","kind":"services","cidr":"100.68.0.0/20"}' >/dev/null
post "/v1/stages/$prod/subnetworks" '{"name":"ingress","subnet_type":"inbound","prefix_length":24,"region":"eu01"}' >/dev/null
post "/v1/stages/$prod/subnetworks" '{"name":"egress-nat","subnet_type":"outbound","prefix_length":24,"region":"eu01"}' >/dev/null
post "/v1/stages/$prod/subnetworks" '{"name":"data","subnet_type":"internal","prefix_length":21,"region":"eu01"}' >/dev/null
for i in 1 2 3 4 5 6; do
  post "/v1/stages/$int/subnetworks" "{\"name\":\"int-svc-$i\",\"subnet_type\":\"internal\",\"prefix_length\":22}" >/dev/null
done
post "/v1/stages/$dev/subnetworks" '{"name":"sandbox","subnet_type":"internal","prefix_length":22}' >/dev/null
post "/v1/stages/$shared/subnetworks" '{"name":"dns-resolvers","subnet_type":"internal","prefix_length":26}' >/dev/null
post "/v1/stages/$shared/subnetworks" '{"name":"bastion","subnet_type":"inbound","prefix_length":27}' >/dev/null

# ── corp.internal on AWS ─────────────────────────────────────────────────────
corp=$(post /v1/orgs '{"name":"corp.internal","display_name":"Corporate IT","hyperscaler":"aws"}')
vpc=$(post "/v1/orgs/$corp/blocks" '{"name":"vpc-main","cidr":"172.16.0.0/16"}')
cprod=$(post "/v1/blocks/$vpc/stages" '{"stage_type":"prod","prefix_length":17}')
ctest=$(post "/v1/blocks/$vpc/stages" '{"stage_type":"test","prefix_length":18}')
for az in a b c; do
  post "/v1/stages/$cprod/subnetworks" "{\"name\":\"public-$az\",\"subnet_type\":\"inbound\",\"prefix_length\":22,\"region\":\"eu-central-1$az\"}" >/dev/null
  post "/v1/stages/$cprod/subnetworks" "{\"name\":\"private-$az\",\"subnet_type\":\"internal\",\"prefix_length\":20,\"region\":\"eu-central-1$az\"}" >/dev/null
done
post "/v1/stages/$ctest/subnetworks" '{"name":"test-all","subnet_type":"internal","prefix_length":19}' >/dev/null
post "/v1/orgs/$corp/blocks" '{"name":"vpc-v6","cidr":"fd00:10::/48"}' >/dev/null

# ── labs.acme on Google Cloud: overlaps eu.region.acme on purpose ────────────
labs=$(post /v1/orgs '{"name":"labs.acme","display_name":"ACME Labs","hyperscaler":"gcp"}')
lab=$(post "/v1/orgs/$labs/blocks" '{"name":"lab","cidr":"10.0.0.0/20","description":"Overlaps core-eu-1; isolated lab network"}')
post "/v1/blocks/$lab/stages" '{"stage_type":"dev","cidr":"10.0.0.0/20"}' >/dev/null

# ── Demo users and access (password for both: demo-password-123) ───────────
alice=$(post /v1/iam/users '{"email":"alice@acme.test","display_name":"Alice (viewer on eu.region.acme)","password":"demo-password-123"}')
bob=$(post /v1/iam/users '{"email":"bob@acme.test","display_name":"Bob (netops)","password":"demo-password-123"}')
netops=$(post /v1/iam/groups "{\"name\":\"netops\",\"display_name\":\"Network operations\",\"members\":[\"$bob\"]}")
grant() { # grant <kind> <id> <role> <type> <member id>
  curl -sS --retry 5 "${AUTH[@]}" -X PUT "$URL/v1/iam/policy" -H 'Content-Type: application/json' \
    -d "{\"resource\":{\"kind\":\"$1\",\"id\":\"$2\"},\"bindings\":[{\"role\":\"$3\",\"members\":[{\"type\":\"$4\",\"id\":\"$5\"}]}]}" |
    jq -es 'last.etag' >/dev/null || { echo "grant on $1 $2 failed" >&2; exit 1; }
}
grant org "$acme" roles/ipam.viewer user "$alice"
grant stage "$prod" roles/ipam.allocator group "$netops"

echo "done: open $URL (demo users alice@acme.test / bob@acme.test, password demo-password-123)"
