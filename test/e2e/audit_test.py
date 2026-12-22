"""End-to-end test for the audit history API. Needs an empty database.

    python3 test/e2e/audit_test.py http://127.0.0.1:18080 <admin password>
"""
import http.cookiejar, json, sys, urllib.error, urllib.parse, urllib.request

BASE, ADMIN_PW = sys.argv[1], sys.argv[2]
ADMIN = "admin@cloud-ipam.local"
passed = failed = 0


class Client:
    def __init__(self, token=None):
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        self.token = token

    def call(self, method, path, body=None, raw=False):
        req = urllib.request.Request(BASE + path, data=json.dumps(body).encode() if body is not None else None, method=method)
        req.add_header("Content-Type", "application/json")
        if self.token:
            req.add_header("Authorization", "Bearer " + self.token)
        try:
            r = self.opener.open(req)
            status, data = r.status, r.read()
        except urllib.error.HTTPError as e:
            status, data = e.code, e.read()
        if raw:
            return status, data.decode()
        try:
            return status, json.loads(data) if data else None
        except ValueError:
            return status, data.decode()


def check(label, cond, extra=""):
    global passed, failed
    if cond:
        passed += 1
        print(f"PASS {label}")
    else:
        failed += 1
        print(f"FAIL {label} {extra}")


def expect(c, label, method, path, body=None, status=200, code=None):
    s, b = c.call(method, path, body)
    ok = s == status and (code is None or (isinstance(b, dict) and b.get("code") == code))
    check(f"{label:58s} {status}{' ' + code if code else ''}", ok, f"got {s} {json.dumps(b)[:300]}")
    return b


def login(email, pw):
    c = Client()
    s, b = c.call("POST", "/v1/auth/login", {"email": email, "password": pw})
    check(f"login {email}", s == 200, b)
    return c


def audit(c, **params):
    s, b = c.call("GET", "/v1/audit?" + urllib.parse.urlencode(params, doseq=True))
    if s != 200:
        print("   audit call failed", s, b)
        return []
    return b["items"]


admin = login(ADMIN, ADMIN_PW)
anon = Client()
anon.call("POST", "/v1/auth/login", {"email": ADMIN, "password": "wrong-password!!"})  # a failed sign-in

org = expect(admin, "create org", "POST", "/v1/orgs", {"name": "a.acme", "hyperscaler": "aws"}, 201)
blk = expect(admin, "create block", "POST", f"/v1/orgs/{org['id']}/blocks", {"name": "core", "cidr": "10.0.0.0/16"}, 201)
prod = expect(admin, "create stage prod", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "prod", "cidr": "10.0.0.0/18"}, 201)
dev = expect(admin, "create stage dev", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "dev", "cidr": "10.0.64.0/18"}, 201)
web = expect(admin, "create subnet web", "POST", f"/v1/stages/{prod['id']}/subnetworks", {"name": "web", "subnet_type": "inbound", "cidr": "10.0.0.0/24"}, 201)
expect(admin, "create secondary pods", "POST", f"/v1/subnetworks/{web['id']}/secondary-ranges", {"name": "pods", "kind": "pods", "cidr": "100.64.0.0/14"}, 201)
expect(admin, "update subnet", "PATCH", f"/v1/subnetworks/{web['id']}", {"description": "public web", "labels": {"team": "edge"}})
tmp = expect(admin, "create subnet tmp", "POST", f"/v1/stages/{prod['id']}/subnetworks", {"name": "tmp", "subnet_type": "internal", "cidr": "10.0.9.0/24"}, 201)
expect(admin, "delete subnet tmp", "DELETE", f"/v1/subnetworks/{tmp['id']}", status=204)
devnet = expect(admin, "subnet in dev", "POST", f"/v1/stages/{dev['id']}/subnetworks", {"name": "dev-net", "subnet_type": "internal", "cidr": "10.0.64.0/24"}, 201)
bob = expect(admin, "create user bob", "POST", "/v1/iam/users", {"email": "bob@acme.test", "password": "bob-password-123"}, 201)
pol = expect(admin, "prod policy", "GET", f"/v1/iam/policy?resource_kind=stage&resource_id={prod['id']}")
expect(admin, "grant bob allocator on prod", "PUT", "/v1/iam/policy",
       {"resource": {"kind": "stage", "id": prod["id"]}, "etag": pol["etag"],
        "bindings": [{"role": "roles/ipam.allocator", "members": [{"type": "user", "id": bob["id"]}]}]})
expect(admin, "grant root viewer to bob", "PUT", "/v1/iam/policy",
       {"resource": {"kind": "root"}, "bindings": [{"role": "roles/ipam.viewer", "members": [{"type": "user", "id": bob["id"]}]}]})
expect(admin, "revoke root viewer again", "PUT", "/v1/iam/policy", {"resource": {"kind": "root"}, "bindings": []})
ub = login("bob@acme.test", "bob-password-123")
expect(ub, "bob creates subnet in prod", "POST", f"/v1/stages/{prod['id']}/subnetworks", {"name": "bob-net", "subnet_type": "internal", "prefix_length": 25}, 201)

# ── subtree history
ev = audit(admin, resource_kind="org", resource_id=org["id"])
kinds = {e["resource"]["kind"] for e in ev}
check("org history spans the whole subtree", kinds >= {"org", "block", "stage", "subnetwork", "secondary_range", "iam_binding"}, kinds)
check("newest first", [e["id"] for e in ev] == sorted((e["id"] for e in ev), reverse=True))
upd = next(e for e in ev if e["action"] == "update" and e["resource"]["name"] == "web")
fields = {c["field"]: c for c in upd["changes"]}
check("update lists changed fields only", set(fields) == {"description", "labels"}, upd["changes"])
check("  with old and new values", fields["description"]["old"] == "" and fields["description"]["new"] == "public web")
check("list omits snapshots", "before" not in upd and "after" not in upd)
detail = expect(admin, "event detail", "GET", f"/v1/audit/{upd['id']}")
check("  detail has before/after", detail["before"]["description"] == "" and detail["after"]["description"] == "public web")
check("  actor is the admin's email", detail["actor"] == ADMIN, detail["actor"])
check("  path recorded", detail["path"]["stage_id"] == prod["id"] and detail["path"]["org_id"] == org["id"])

stage_only = audit(admin, resource_kind="stage", resource_id=prod["id"], descendants="false")
check("descendants=false keeps only the node itself", stage_only and {e["resource"]["kind"] for e in stage_only} == {"stage"}, [e["resource"] for e in stage_only])
gone = audit(admin, resource_kind="stage", resource_id=prod["id"], action="delete")
check("deleted subnet stays in its stage's history", any(e["resource"]["name"] == "tmp" for e in gone), gone)
check("kind filter", all(e["resource"]["kind"] == "subnetwork" for e in audit(admin, kind="subnetwork")))
mine = audit(admin, actor="bob@acme.test", kind="subnetwork")
check("actor filter finds bob's change", len(mine) == 1 and mine[0]["resource"]["name"] == "bob-net", mine)

# ── one request, many events
expect(admin, "delete dev recursively", "DELETE", f"/v1/stages/{dev['id']}?recursive=true", status=204)
dels = audit(admin, resource_kind="block", resource_id=blk["id"], action="delete")
rid = next(e["request_id"] for e in dels if e["resource"]["name"] == "dev")
same = audit(admin, request_id=rid)
check("request_id groups the cascade (stage + subnet)", {e["resource"]["name"] for e in same} >= {"dev", "dev-net"}, [e["resource"]["name"] for e in same])

# ── visibility for bob (allocator on prod includes ipam.audit.list)
bev = audit(ub)
bkinds = {e["resource"]["kind"] for e in bev}
check("bob sees prod's history", any(e["resource"]["name"] == "web" for e in bev) and any(e["resource"]["name"] == "bob-net" for e in bev), [e["resource"]["name"] for e in bev])
check("bob does not see org/block events or other stages", not ({"org", "block"} & bkinds) and not any(e["resource"]["name"] in ("dev", "dev-net") for e in bev), bkinds)
check("bob sees no admin or security events", not any(e["resource"]["kind"] == "user" for e in bev))
check("bob does not see the root grant", not any(e["resource"]["kind"] == "iam_binding" and e["path"]["org_id"] is None for e in bev))
org_create = next(e for e in ev if e["resource"]["kind"] == "org" and e["action"] == "create")
expect(ub, "bob opens an org-level event", "GET", f"/v1/audit/{org_create['id']}", status=403, code="PERMISSION_DENIED")
expect(ub, "missing event looks the same to bob", "GET", "/v1/audit/999999999", status=403, code="PERMISSION_DENIED")
check("bob's kind=user filter is empty", audit(ub, kind="user") == [])

# ── security events and root grants (admin)
sec = audit(admin, kind="user")
acts = [e["action"] for e in sec]
check("sign-ins recorded", "sign_in" in acts and "sign_in_failed" in acts, acts)
failed_ev = next(e for e in sec if e["action"] == "sign_in_failed")
d = expect(admin, "failed sign-in detail", "GET", f"/v1/audit/{failed_ev['id']}")
check("  reason recorded, no password", d["after"]["reason"] == "bad_password" and "wrong-password" not in json.dumps(d["after"]), d["after"])
user_ev = next(e for e in sec if e["action"] == "create" and e["resource"]["name"] == "bob@acme.test")
d = expect(admin, "user create detail", "GET", f"/v1/audit/{user_ev['id']}")
check("  password hash never stored", "password_hash" not in d["after"])
rootev = audit(admin, resource_kind="root")
check("root history shows grant and revoke", {e["action"] for e in rootev} == {"create", "delete"}, rootev)
expect(admin, "create token", "POST", "/v1/iam/tokens", {"name": "audit-test"}, 201)
check("token creation recorded", any(e["action"] == "token_created" for e in audit(admin, action="token_created")))
expect(ub, "bob signs out", "POST", "/v1/auth/logout", status=204)
check("sign-out recorded", any(e["actor"] == "bob@acme.test" for e in audit(admin, action="sign_out")))

# ── regressions: real actor, binding member, no-op policy saves
uc = next(e for e in audit(admin, kind="user", action="create") if e["resource"]["name"] == "bob@acme.test")
check("user creation is attributed to the admin", uc["actor"] == ADMIN, uc["actor"])
grant = next(e for e in audit(admin, kind="iam_binding", action="create") if e["resource"]["name"] == "roles/ipam.allocator")
check("binding events name the member", grant.get("member") == "bob@acme.test", grant)
before = len(audit(admin, kind="iam_binding", limit=500))
pol = expect(admin, "re-read prod policy", "GET", f"/v1/iam/policy?resource_kind=stage&resource_id={prod['id']}")
expect(admin, "save the same policy again", "PUT", "/v1/iam/policy", {"resource": {"kind": "stage", "id": prod["id"]}, "etag": pol["etag"], "bindings": pol["bindings"]})
check("an unchanged policy writes no events", len(audit(admin, kind="iam_binding", limit=500)) == before)

# ── pagination, export, validation, retention
p1 = expect(admin, "page 1", "GET", "/v1/audit?limit=3")
p2 = expect(admin, "page 2", "GET", f"/v1/audit?limit=3&cursor={p1['next_cursor']}")
check("pages continue without overlap", p1["next_cursor"] and max(e["id"] for e in p2["items"]) < min(e["id"] for e in p1["items"]))
s, text = admin.call("GET", f"/v1/audit/export?resource_kind=org&resource_id={org['id']}", raw=True)
lines = [json.loads(l) for l in text.splitlines() if l]
check("export ends with a complete line", lines[-1:] == [{"export": "complete"}], lines[-1:])
lines = lines[:-1]
check("NDJSON export matches the subtree", s == 200 and len(lines) == len(audit(admin, resource_kind="org", resource_id=org["id"], limit=500)), f"{s} {len(lines)}")
check("  export carries snapshots", any("after" in l for l in lines))
check("since in the future is empty", audit(admin, since="2099-01-01T00:00:00Z") == [])
expect(admin, "unknown kind", "GET", "/v1/audit?kind=bogus", status=422, code="VALIDATION_FAILED")
expect(admin, "bad timestamp", "GET", "/v1/audit?since=yesterday", status=400, code="MALFORMED_REQUEST")
expect(admin, "resource_id must be a uuid", "GET", "/v1/audit?resource_kind=org&resource_id=x", status=422, code="VALIDATION_FAILED")
st = expect(admin, "retention 30 days", "PATCH", "/v1/settings", {"audit_retention_days": 30})
check("  setting stored", st["audit_retention_days"] == 30)
expect(admin, "retention out of range", "PATCH", "/v1/settings", {"audit_retention_days": 5000}, 422, "VALIDATION_FAILED")
check("settings change is itself audited", any(e["resource"]["kind"] == "settings" for e in audit(admin, kind="settings")))

print(f"\n{passed} passed, {failed} failed")
sys.exit(1 if failed else 0)
