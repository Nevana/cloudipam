"""End-to-end test of what the deployment manages: IPAM_MANAGED_SETTINGS and
IPAM_MANAGED_IAM are applied at startup, read-only through the API, and the
same after a restart. scripts/e2e.sh runs it twice, restarting ipamd between:

    python3 test/e2e/managed_test.py http://127.0.0.1:18080 <admin password> first|restarted

ipamd must run with the values of MANAGED_SETTINGS and MANAGED_IAM in
scripts/e2e.sh and IPAM_E2E_SA_TOKEN set to TOKEN below.
"""
import json, sys, urllib.error, urllib.request

BASE, ADMIN_PW, PHASE = sys.argv[1], sys.argv[2], sys.argv[3]
TOKEN = "ipam_t_e2e-managed-service-account-token-0123456789"
passed = failed = 0


def call(method, path, body=None, token=None, cookie=None):
    req = urllib.request.Request(BASE + path, data=json.dumps(body).encode() if body is not None else None, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", "Bearer " + token)
    if cookie:
        req.add_header("Cookie", cookie)
    try:
        r = urllib.request.urlopen(req)
        status, raw, hdrs = r.status, r.read(), r.headers
    except urllib.error.HTTPError as e:
        status, raw, hdrs = e.code, e.read(), e.headers
    try:
        data = json.loads(raw) if raw else None
    except ValueError:
        data = raw.decode()  # the export is YAML
    return status, data, hdrs


def check(label, cond, extra=""):
    global passed, failed
    if cond:
        passed += 1
        print(f"PASS {label}")
    else:
        failed += 1
        print(f"FAIL {label} {extra}")


def expect(label, method, path, body=None, status=200, code=None, token=None):
    s, b, _ = call(method, path, body, token, cookie)
    ok = s == status and (code is None or (isinstance(b, dict) and b.get("code") == code))
    check(f"[{PHASE}] {label:56s} {status}{' ' + code if code else ''}", ok, f"got {s} {json.dumps(b)[:300]}")
    return b


s, b, h = call("POST", "/v1/auth/login", {"email": "admin@cloudipam.local", "password": ADMIN_PW})
cookie = h.get("Set-Cookie", "").split(";")[0]
check(f"[{PHASE}] admin signs in", s == 200 and cookie, b)

st = expect("settings", "GET", "/v1/settings")
check(f"[{PHASE}] managed settings applied", st["audit_retention_days"] == 400 and st["dashboard_default_layout"][0]["panel"] == "Alerts"
      and [w["name"] for w in st["webhooks"]] == ["ops"], st)
check(f"[{PHASE}] managed fields listed", {"audit_retention_days", "webhooks", "dashboard_default_layout"} <= set(st["managed_fields"]), st["managed_fields"])
check(f"[{PHASE}] invitations from the deployment", st["invite_valid_hours"] == 48 and "invite_valid_hours" in st["managed_fields"], st)
expect("change a managed setting", "PATCH", "/v1/settings", {"audit_retention_days": 10}, 422, "VALIDATION_FAILED")
expect("replace managed webhooks", "PATCH", "/v1/settings", {"webhooks": []}, 422, "VALIDATION_FAILED")
expect("an unmanaged setting stays editable", "PATCH", "/v1/settings", {"trash_retention_days": 7})

ps = expect("identity providers", "GET", "/v1/iam/identity-providers")["items"]
corp = next((p for p in ps if p["id"] == "corp"), {})
check(f"[{PHASE}] managed provider applied", corp.get("managed") and corp.get("kind") == "keycloak", ps)
expect("edit the managed provider", "PATCH", "/v1/iam/identity-providers/corp", {"display_name": "x"}, 403, "PERMISSION_DENIED")
expect("delete the managed provider", "DELETE", "/v1/iam/identity-providers/corp", None, 403, "PERMISSION_DENIED")

gs = expect("groups", "GET", "/v1/iam/groups")["items"]
net = next((g for g in gs if g["name"] == "netops"), {})
check(f"[{PHASE}] managed group with its mapping", net.get("managed") and net.get("mappings") == [{"provider": "corp", "external_group": "netops"}], gs)
expect("edit the managed group", "PATCH", f"/v1/iam/groups/{net.get('id')}", {"description": "x"}, 403, "PERMISSION_DENIED")
expect("delete the managed group", "DELETE", f"/v1/iam/groups/{net.get('id')}", None, 403, "PERMISSION_DENIED")

pol = expect("root policy", "GET", "/v1/iam/policy?resource_kind=root")
roles = {b["role"]: [m["id"] for m in b["members"]] for b in pol["bindings"]}
check(f"[{PHASE}] the group's root role is bound", net.get("id") in roles.get("roles/ipam.editor", []), pol)
expect("drop the managed root bindings", "PUT", "/v1/iam/policy", {"resource": {"kind": "root"}, "bindings": [], "etag": pol["etag"]}, 403, "PERMISSION_DENIED")

sas = expect("service accounts", "GET", "/v1/iam/service-accounts")["items"]
sa = next((a for a in sas if a["name"] == "sa-backup"), {})
check(f"[{PHASE}] managed service account", sa.get("managed"), sas)
expect("disable the managed service account", "PATCH", f"/v1/iam/service-accounts/{sa.get('id')}", {"disabled": True}, 403, "PERMISSION_DENIED")
me = expect("the token from the environment works", "GET", "/v1/auth/me", token=TOKEN)
check(f"[{PHASE}] it acts as the service account", me and me["user"]["id"] == sa.get("id"), me)
expect("its viewer role reads the export", "GET", "/v1/export?include_iam=true", token=TOKEN)
expect("but cannot write", "POST", "/v1/orgs", {"name": "x.y", "hyperscaler": "aws"}, 403, "PERMISSION_DENIED", token=TOKEN)

print(f"\n{passed} passed, {failed} failed")
sys.exit(1 if failed else 0)
