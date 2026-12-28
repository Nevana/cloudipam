"""End-to-end IAM test: local and OIDC sign-in, inherited bindings, admin invariants.

Needs an empty database, ipamd started with
    IPAM_BOOTSTRAP_ADMIN_EMAIL=admin@cloudipam.local IPAM_BOOTSTRAP_ADMIN_PASSWORD=<pw>
    IPAM_PUBLIC_URL=<base url>  FAKE_IDP_SECRET=s3cret
and the fake IdP running (go run ./test/fakeidp -addr 127.0.0.1:9999).

    python3 test/e2e/iam_test.py http://127.0.0.1:18080 <admin password> http://127.0.0.1:9999 <smtp port>

and IPAM_SMTP_HOST=127.0.0.1 IPAM_SMTP_PORT=<smtp port> IPAM_SMTP_TLS=none IPAM_SMTP_FROM=ipam@acme.test;
the test runs the mailbox itself.
"""
import base64, hashlib, hmac, http.cookiejar, json, re, struct, sys, time, urllib.error, urllib.parse, urllib.request

from smtp_stub import Mailbox

BASE, ADMIN_PW, IDP, SMTP_PORT = sys.argv[1], sys.argv[2], sys.argv[3], int(sys.argv[4])
ADMIN = "admin@cloudipam.local"
passed = failed = 0


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


class Client:
    """One browser-like user: its own cookie jar, optional bearer token."""

    def __init__(self, token=None):
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar), NoRedirect)
        self.token = token

    def call(self, method, path, body=None, headers=None):
        url = path if path.startswith("http") else BASE + path
        req = urllib.request.Request(url, data=json.dumps(body).encode() if body is not None else None, method=method)
        req.add_header("Content-Type", "application/json")
        if self.token:
            req.add_header("Authorization", "Bearer " + self.token)
        for k, v in (headers or {}).items():
            req.add_header(k, v)
        try:
            r = self.opener.open(req)
            status, raw, hdrs = r.status, r.read(), {k.lower(): v for k, v in r.headers.items()}
        except urllib.error.HTTPError as e:
            status, raw, hdrs = e.code, e.read(), {k.lower(): v for k, v in e.headers.items()}
        try:
            data = json.loads(raw) if raw else None
        except ValueError:
            data = raw.decode()
        return status, data, hdrs


def check(label, cond, extra=""):
    global passed, failed
    if cond:
        passed += 1
        print(f"PASS {label}")
    else:
        failed += 1
        print(f"FAIL {label} {extra}")


def expect(c, label, method, path, body=None, status=200, code=None, headers=None):
    s, b, h = c.call(method, path, body, headers)
    ok = s == status and (code is None or (isinstance(b, dict) and b.get("code") == code))
    check(f"{label:58s} {status}{' ' + code if code else ''}", ok, f"got {s} {json.dumps(b)[:300]}")
    return b, h


def login(email, password):
    c = Client()
    s, b, _ = c.call("POST", "/v1/auth/login", {"email": email, "password": password})
    check(f"login {email}", s == 200, b)
    return c


anon = Client()
# ── unauthenticated
expect(anon, "list orgs without credentials", "GET", "/v1/orgs", status=401, code="UNAUTHENTICATED")
expect(anon, "healthz stays public", "GET", "/healthz")
expect(anon, "session check without credentials", "GET", "/v1/auth/session", status=204)
expect(anon, "session check with a garbage token", "GET", "/v1/auth/session", headers={"Authorization": "Bearer nope"}, status=401, code="UNAUTHENTICATED")
b, _ = expect(anon, "login providers are public", "GET", "/v1/auth/providers")
check("  only local is offered initially", [p["id"] for p in b["items"]] == ["local"], b)
expect(anon, "garbage bearer token", "GET", "/v1/orgs", headers={"Authorization": "Bearer nope"}, status=401, code="UNAUTHENTICATED")
expect(anon, "wrong admin password", "POST", "/v1/auth/login", {"email": ADMIN, "password": "wrong-password!"}, 401, "UNAUTHENTICATED")
for _ in range(10):
    st, _, _ = anon.call("POST", "/v1/auth/login", {"email": "victim@x.test", "password": "guess-guess-guess"})
    check("  failed login before the limit is 401", st == 401, st)
b, _ = expect(anon, "11th failed login is throttled", "POST", "/v1/auth/login", {"email": "victim@x.test", "password": "guess"}, 429, "TOO_MANY_REQUESTS")
check("  the wait is shown", "try again in" in json.dumps(b), b)
for _ in range(8):
    anon.call("POST", "/v1/auth/login", {"email": ADMIN, "password": "wrong-password!"})
login(ADMIN, ADMIN_PW)  # a correct password clears the count ...
for _ in range(8):  # ... so 8 more wrong ones still leave room for it
    anon.call("POST", "/v1/auth/login", {"email": ADMIN, "password": "wrong-password!"})

# parallel guesses cannot pass the limit
from concurrent.futures import ThreadPoolExecutor
with ThreadPoolExecutor(30) as ex:
    codes = list(ex.map(lambda _: Client().call("POST", "/v1/auth/login", {"email": "racer@x.test", "password": "guess-guess-guess"})[0], range(30)))
check("  30 parallel guesses: exactly 10 get through to the password check", codes.count(401) == 10 and codes.count(429) == 20, codes)

# ── admin session + token
admin = login(ADMIN, ADMIN_PW)
b, _ = expect(admin, "me as admin", "GET", "/v1/auth/me")
check("  is super admin via session", b["user"]["is_super_admin"] and b["auth_method"] == "session", b)
b, _ = expect(admin, "session check as admin", "GET", "/v1/auth/session")
check("  same user as /v1/auth/me", b["user"]["email"] == ADMIN, b)
b, _ = expect(admin, "dashboard layout starts as the default", "GET", "/v1/auth/dashboard")
check("  layout is null", b["layout"] is None, b)
lay = [{"panel": "Alerts", "x": 8, "y": 0, "w": 4, "h": 8}, {"panel": "Recent changes", "x": 0, "y": 8, "w": 12, "h": 6}]
expect(admin, "save a dashboard layout", "PUT", "/v1/auth/dashboard", {"layout": lay}, 204)
b, _ = expect(login(ADMIN, ADMIN_PW), "layout follows the user to another session", "GET", "/v1/auth/dashboard")
check("  same layout", b["layout"] == lay, b)
expect(admin, "a panel past the right edge is rejected", "PUT", "/v1/auth/dashboard", {"layout": [{"panel": "Alerts", "x": 8, "y": 0, "w": 5, "h": 4}]}, 422, "VALIDATION_FAILED")
expect(admin, "a height of 0 is rejected", "PUT", "/v1/auth/dashboard", {"layout": [{"panel": "Alerts", "x": 0, "y": 0, "w": 4, "h": 0}]}, 422, "VALIDATION_FAILED")
expect(admin, "duplicate panel is rejected", "PUT", "/v1/auth/dashboard", {"layout": [{"panel": "A", "x": 0, "y": 0, "w": 1, "h": 1}, {"panel": "A", "x": 1, "y": 0, "w": 1, "h": 1}]}, 422, "VALIDATION_FAILED")
expect(anon, "dashboard needs sign-in", "GET", "/v1/auth/dashboard", None, 401, "UNAUTHENTICATED")
expect(admin, "empty layout restores the default", "PUT", "/v1/auth/dashboard", {"layout": []}, 204)
b, _ = expect(admin, "  and reads back as null", "GET", "/v1/auth/dashboard")
check("  layout is null again", b["layout"] is None, b)
tok, _ = expect(admin, "create API token", "POST", "/v1/iam/tokens", {"name": "ci", "expires_in_days": 7}, 201)
check("  token shown once with prefix", tok.get("token", "").startswith("ipam_t_"), tok)
api = Client(tok["token"])
b, _ = expect(api, "bearer token works", "GET", "/v1/auth/me")
check("  auth method api_token", b["auth_method"] == "api_token", b)
b, _ = expect(api, "token list hides secret", "GET", "/v1/iam/tokens")
check("  no token value in list", all("token" not in t for t in b["items"]), b)

# ── estate
orgA, _ = expect(api, "create org A", "POST", "/v1/orgs", {"name": "a.acme", "hyperscaler": "aws"}, 201)
orgB, _ = expect(api, "create org B", "POST", "/v1/orgs", {"name": "b.acme", "hyperscaler": "gcp"}, 201)
blk, _ = expect(api, "block in A", "POST", f"/v1/orgs/{orgA['id']}/blocks", {"name": "core", "cidr": "10.0.0.0/16"}, 201)
prod, _ = expect(api, "stage prod", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "prod", "cidr": "10.0.0.0/18"}, 201)
dev, _ = expect(api, "stage dev", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "dev", "cidr": "10.0.64.0/18"}, 201)
net, _ = expect(api, "subnet in prod", "POST", f"/v1/stages/{prod['id']}/subnetworks", {"name": "web", "subnet_type": "inbound", "cidr": "10.0.0.0/24"}, 201)
blkB, _ = expect(api, "block in B", "POST", f"/v1/orgs/{orgB['id']}/blocks", {"name": "b-core", "cidr": "10.9.0.0/16"}, 201)

# ── users and groups
alice, _ = expect(api, "create local user alice", "POST", "/v1/iam/users", {"email": "alice@acme.test", "display_name": "Alice", "password": "alice-password-1"}, 201)
bob, _ = expect(api, "create local user bob", "POST", "/v1/iam/users", {"email": "bob@acme.test", "password": "bob-password-123"}, 201)
expect(api, "short password rejected", "POST", "/v1/iam/users", {"email": "x@acme.test", "password": "short"}, 422, "VALIDATION_FAILED")
expect(api, "duplicate email", "POST", "/v1/iam/users", {"email": "ALICE@acme.test", "password": "alice-password-1"}, 409, "DUPLICATE")
netops, _ = expect(api, "group netops with bob", "POST", "/v1/iam/groups", {"name": "netops", "members": [bob["id"]]}, 201)
b, _ = expect(api, "roles listed", "GET", "/v1/iam/roles")
check("  4 built-in roles", {r["id"] for r in b["items"]} >= {"roles/ipam.viewer", "roles/ipam.allocator", "roles/ipam.editor", "roles/ipam.owner"}, b)

# ── alice: viewer on org A (inherited downward)
pol, _ = expect(api, "get org A policy", "GET", f"/v1/iam/policy?resource_kind=org&resource_id={orgA['id']}")
expect(api, "grant alice viewer on org A", "PUT", "/v1/iam/policy",
       {"resource": {"kind": "org", "id": orgA["id"]}, "etag": pol["etag"],
        "bindings": [{"role": "roles/ipam.viewer", "members": [{"type": "user", "id": alice["id"]}]}]})
expect(api, "stale etag rejected", "PUT", "/v1/iam/policy",
       {"resource": {"kind": "org", "id": orgA["id"]}, "etag": pol["etag"], "bindings": []}, 412, "REVISION_MISMATCH")
ua = login("alice@acme.test", "alice-password-1")
b, _ = expect(ua, "alice lists orgs", "GET", "/v1/orgs")
check("  sees only org A", [o["name"] for o in b["items"]] == ["a.acme"], b)
expect(ua, "alice cannot load children of org B", "GET", f"/v1/tree?parent=org:{orgB['id']}", status=403, code="PERMISSION_DENIED")
b, _ = expect(ua, "alice loads children of org A", "GET", f"/v1/tree?parent=org:{orgA['id']}")
check("  only her org's blocks", [n["id"] for n in b["nodes"]] == [blk["id"]], b)
expect(ua, "alice reads org B", "GET", f"/v1/orgs/{orgB['id']}", status=403, code="PERMISSION_DENIED")
expect(ua, "missing org looks the same", "GET", "/v1/orgs/00000000-0000-0000-0000-000000000000", status=403, code="PERMISSION_DENIED")
expect(ua, "alice reads subnet (inherited)", "GET", f"/v1/subnetworks/{net['id']}")
expect(ua, "alice cannot create block", "POST", f"/v1/orgs/{orgA['id']}/blocks", {"name": "x", "cidr": "10.1.0.0/16"}, 403, "PERMISSION_DENIED")
expect(ua, "alice cannot create org", "POST", "/v1/orgs", {"name": "c.acme", "hyperscaler": "aws"}, 403, "PERMISSION_DENIED")
# A plain reader (no setPolicy anywhere) must not enumerate the account directory.
expect(ua, "viewer cannot list the user directory", "GET", "/v1/iam/users", status=403, code="PERMISSION_DENIED")
expect(ua, "viewer cannot list groups", "GET", "/v1/iam/groups", status=403, code="PERMISSION_DENIED")
b, _ = expect(ua, "alice tree", "GET", "/v1/tree")
check("  tree has only org A, not limited", [n["name"] for n in b["nodes"]] == ["a.acme"] and not b["nodes"][0].get("limited"), b)
b, _ = expect(ua, "alice lookup in org B space", "GET", "/v1/lookup?q=10.9.1.1")
check("  no matches leak", b["matches"] == [], b)

b, _ = expect(ua, "alice searches by name", "GET", "/v1/search?q=CORE")
check("  finds only her org's block", [[n["name"] for n in m["path"]] for m in b["matches"]] == [["a.acme", "core"]] and not b["truncated"], b)
b, _ = expect(ua, "alice searches org B by CIDR", "GET", "/v1/search?q=10.9.")
check("  no matches leak, not even as truncated", b["matches"] == [] and b["truncated"] is False, b)
b, _ = expect(ua, "a hidden match does not count as more", "GET", "/v1/search?q=core&limit=1")
check("  one result, nothing truncated", len(b["matches"]) == 1 and b["truncated"] is False, b)
expect(anon, "search needs sign-in", "GET", "/v1/search?q=core", None, 401, "UNAUTHENTICATED")

# ── bob via group netops: allocator on stage prod only
pol, _ = expect(api, "get prod policy", "GET", f"/v1/iam/policy?resource_kind=stage&resource_id={prod['id']}")
check("  prod inherits alice's org binding", any(i["from"]["kind"] == "org" for i in pol["inherited"]), pol)
expect(api, "grant netops allocator on prod", "PUT", "/v1/iam/policy",
       {"resource": {"kind": "stage", "id": prod["id"]}, "etag": pol["etag"],
        "bindings": [{"role": "roles/ipam.allocator", "members": [{"type": "group", "id": netops["id"]}]}]})
ub = login("bob@acme.test", "bob-password-123")
b, _ = expect(ub, "bob searches a sibling stage", "GET", "/v1/search?q=dev")
check("  the stage outside his grant stays hidden", b["matches"] == [], b)
b, _ = expect(ub, "bob searches in his stage", "GET", "/v1/search?q=web")
check("  finds the subnetwork", [m["path"][-1]["id"] for m in b["matches"]] == [net["id"]], b)
b, _ = expect(ub, "bob tree", "GET", "/v1/tree")
orgnode = b["nodes"][0] if b["nodes"] else {}
blocknode = (orgnode.get("children") or [{}])[0]
stages = [s["name"] for s in blocknode.get("children", [])]
check("  org and block are limited ancestors", orgnode.get("limited") and blocknode.get("limited") and "capacity_by_family" not in orgnode, json.dumps(b)[:300])
check("  only prod stage visible", stages == ["prod"], stages)
# ── the deployment's default dashboard: set by a super admin, read by everyone
dash = [{"panel": "Alerts", "x": 0, "y": 0, "w": 12, "h": 6}]
expect(ub, "bob cannot set the default dashboard", "PATCH", "/v1/settings", {"dashboard_default_layout": dash}, 403, "PERMISSION_DENIED")
expect(admin, "unknown panel in the default dashboard", "PATCH", "/v1/settings", {"dashboard_default_layout": [{"panel": "Alertz", "x": 0, "y": 0, "w": 12, "h": 6}]}, 422, "VALIDATION_FAILED")
expect(admin, "admin sets the default dashboard", "PATCH", "/v1/settings", {"dashboard_default_layout": dash})
b, _ = expect(ub, "bob reads the default with his layout", "GET", "/v1/auth/dashboard")
check("  layout null, default the deployment's", b["layout"] is None and b["default"] == dash, b)
expect(admin, "null restores the built-in default", "PATCH", "/v1/settings", {"dashboard_default_layout": None})
b, _ = expect(ub, "  bob's default is null again", "GET", "/v1/auth/dashboard")
check("  default is null", b["default"] is None, b)
expect(ub, "bob creates subnet in prod", "POST", f"/v1/stages/{prod['id']}/subnetworks", {"name": "bob-net", "subnet_type": "internal", "prefix_length": 24}, 201)
expect(ub, "bob cannot create subnet in dev", "POST", f"/v1/stages/{dev['id']}/subnetworks", {"name": "x", "subnet_type": "internal", "prefix_length": 24}, 403, "PERMISSION_DENIED")
expect(ub, "bob cannot create stage", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "test", "prefix_length": 20}, 403, "PERMISSION_DENIED")
expect(ub, "bob cannot delete prod", "DELETE", f"/v1/stages/{prod['id']}", status=403, code="PERMISSION_DENIED")
expect(ub, "bob reads limited block", "GET", f"/v1/blocks/{blk['id']}")
expect(ub, "bob cannot read block policy", "GET", f"/v1/iam/policy?resource_kind=block&resource_id={blk['id']}", status=403, code="PERMISSION_DENIED")
b, _ = expect(ub, "bob test-permissions on prod", "POST", "/v1/iam/test-permissions",
              {"resource": {"kind": "stage", "id": prod["id"]}, "permissions": ["ipam.subnetworks.create", "ipam.stages.delete", "ipam.stages.get"]})
check("  granted subset", sorted(b["permissions"]) == ["ipam.stages.get", "ipam.subnetworks.create"], b)
b, _ = expect(ub, "bob lists stages of block", "GET", f"/v1/blocks/{blk['id']}/stages")
check("  only prod listed", [s["stage_type"] for s in b["items"]] == ["prod"], b)

# ── pages are filtered before the limit: an invisible row sorting first must not empty the page
org0, _ = expect(api, "create org 0 (sorts before A)", "POST", "/v1/orgs", {"name": "0.acme", "hyperscaler": "aws"}, 201)
b, _ = expect(ua, "alice lists orgs with limit=1", "GET", "/v1/orgs?limit=1")
check("  one full page, no next cursor", [o["name"] for o in b["items"]] == ["a.acme"] and not b.get("next_cursor"), b)
b, _ = expect(ub, "bob lists orgs with limit=1", "GET", "/v1/orgs?limit=1")
check("  limited ancestor fills the page", [o["name"] for o in b["items"]] == ["a.acme"] and not b.get("next_cursor"), b)
expect(api, "delete org 0", "DELETE", f"/v1/orgs/{org0['id']}", status=204)

# ── capacity of browse-only ancestors stays hidden
b, _ = expect(ub, "bob reads limited block again", "GET", f"/v1/blocks/{blk['id']}")
check("  block is limited, no capacity", b.get("limited") is True and "capacity" not in b, json.dumps(b)[:300])
b, _ = expect(ub, "bob reads limited org", "GET", f"/v1/orgs/{orgA['id']}")
check("  org is limited, no capacity", b.get("limited") is True and "capacity_by_family" not in b, json.dumps(b)[:300])
b, _ = expect(ub, "bob lists orgs", "GET", "/v1/orgs")
check("  listed org carries no capacity", all("capacity_by_family" not in o for o in b["items"]), json.dumps(b)[:300])
b, _ = expect(ub, "bob reads his stage", "GET", f"/v1/stages/{prod['id']}")
check("  granted stage keeps capacity", "capacity" in b and not b.get("limited"), json.dumps(b)[:300])
b, _ = expect(ua, "alice reads org A", "GET", f"/v1/orgs/{orgA['id']}")
check("  org viewer gets org capacity", "capacity_by_family" in b and not b.get("limited"), json.dumps(b)[:300])

# ── capacity history follows the same rule: a limited ancestor has none
expect(ub, "bob: history of the limited block", "GET", f"/v1/blocks/{blk['id']}/capacity-history", status=403, code="PERMISSION_DENIED")
b, _ = expect(ub, "bob: history of his stage", "GET", f"/v1/stages/{prod['id']}/capacity-history")
check("  one family, a list of points and a forecast key", b["family"] == "ipv4" and isinstance(b["points"], list) and "forecast" in b, json.dumps(b)[:300])
expect(ub, "bob: history of a stage he cannot see", "GET", f"/v1/stages/{dev['id']}/capacity-history", status=403, code="PERMISSION_DENIED")
expect(ua, "alice: history of block", "GET", f"/v1/blocks/{blk['id']}/capacity-history?from=2020-01-01&to=2099-01-01")
expect(ua, "alice: from must be a date", "GET", f"/v1/blocks/{blk['id']}/capacity-history?from=yesterday", status=400)
expect(ua, "history of a missing stage", "GET", "/v1/stages/00000000-0000-0000-0000-000000000000/capacity-history", status=403, code="PERMISSION_DENIED")
expect(anon, "history needs a session", "GET", f"/v1/blocks/{blk['id']}/capacity-history", status=401)

# ── alerts are scoped like capacity: fill dev, overlap core from org B
import time
expect(api, "alert interval 10s", "PATCH", "/v1/settings", {"alert_eval_interval_seconds": 10})
expect(api, "fill dev completely", "POST", f"/v1/stages/{dev['id']}/subnetworks", {"name": "dev-all", "subnet_type": "internal", "cidr": "10.0.64.0/18"}, 201)
expect(api, "org B block overlapping core", "POST", f"/v1/orgs/{orgB['id']}/blocks", {"name": "b-overlap", "cidr": "10.0.200.0/24"}, 201)
def ready(al):
    dev_full = any(a["labels"]["alertname"] == "IpamCapacityCritical" and a["labels"].get("node") == "core/dev" for a in al)
    overlap = any(a["labels"]["alertname"] == "IpamCrossOrgOverlap" and "b-overlap" in [n["name"] for n in a["nodes"]] for a in al)
    return dev_full and overlap
for _ in range(80):  # the new interval applies after the current sleep (up to 60 s)
    _, al, _ = api.call("GET", "/v1/alerts")
    if isinstance(al, list) and ready(al):
        break
    time.sleep(1)
check("admin sees dev and overlap alerts", isinstance(al, list) and ready(al), json.dumps(al)[:400])
b, _ = expect(ub, "bob lists alerts", "GET", "/v1/alerts")
check("  bob sees no sibling-stage alert", not any(a["labels"].get("node") == "core/dev" for a in b), json.dumps(b)[:300])
check("  bob sees no block or overlap alert",
      not any(a["labels"].get("level") == "block" or a["labels"].get("alertname") == "IpamCrossOrgOverlap" for a in b), json.dumps(b)[:300])
b, _ = expect(ua, "alice lists alerts", "GET", "/v1/alerts")
check("  alice sees the dev alert", any(a["labels"].get("node") == "core/dev" for a in b), json.dumps(b)[:300])
ov = [a for a in b if a["labels"].get("alertname") == "IpamCrossOrgOverlap"]
check("  alice sees one redacted overlap", len(ov) == 1 and [n["org"] for n in ov[0]["nodes"]] == ["a.acme"]
      and "another org" in ov[0]["annotations"]["summary"], json.dumps(ov)[:300])
check("  overlap names nothing of org B", not any(v in json.dumps(ov) for v in ("b.acme", "b-overlap", "10.0.200.0/24")), json.dumps(ov)[:300])

# ── /v1/status is scoped the same way, from the same evaluation
def status(c, who):
    s, st, h = c.call("GET", "/v1/status")
    check(f"{who} reads /v1/status", s == 200 and h.get("cache-control") == "private, no-store", f"{s} {h.get('cache-control')}")
    return st or {}


def closest(st):
    cf = st.get("capacity", {}).get("closest_to_full", {})
    return [it["path"][-1]["name"] for it in cf.get("ipv4", []) + cf.get("ipv6", [])]


def admin_keys(st):
    return "links" in st or "replica_name" in st.get("evaluation", {}) or "last_error" in st.get("evaluation", {})


st = status(ub, "bob")
check("  bob: only his stage, no org line", closest(st) == ["prod"] and st["capacity"]["orgs"] == [], json.dumps(st.get("capacity"))[:300])
check("  bob: no super-admin fields", not admin_keys(st), json.dumps(st)[:300])
check("  bob: status alerts equal his /v1/alerts", st["alerts"]["items"] == ub.call("GET", "/v1/alerts")[1])
st = status(ua, "alice")
lines = {o["org"]["name"]: o["capacity_by_family"] for o in st["capacity"]["orgs"]}
check("  alice: her org line, IPv4 only", list(lines) == ["a.acme"] and lines["a.acme"]["ipv4"] and lines["a.acme"]["ipv6"] is None, lines)
check("  alice: dev is closest to full", closest(st)[:1] == ["dev"], closest(st))
check("  alice: status alerts equal her /v1/alerts", st["alerts"]["items"] == ua.call("GET", "/v1/alerts")[1])
check("  alice: one critical (dev) counted", st["alerts"]["counts"]["critical"] >= 1, st["alerts"]["counts"])
rita, _ = expect(api, "create root viewer rita", "POST", "/v1/iam/users", {"email": "rita@acme.test", "password": "rita-password-12"}, 201)
pol, _ = expect(api, "get root policy", "GET", "/v1/iam/policy?resource_kind=root")
expect(api, "grant rita viewer on root", "PUT", "/v1/iam/policy",
       {"resource": {"kind": "root"}, "etag": pol["etag"],
        "bindings": pol["bindings"] + [{"role": "roles/ipam.viewer", "members": [{"type": "user", "id": rita["id"]}]}]})
st = status(login("rita@acme.test", "rita-password-12"), "rita")
check("  rita (root viewer): every org line", sorted(o["org"]["name"] for o in st["capacity"]["orgs"]) == ["a.acme", "b.acme"], st["capacity"]["orgs"])
check("  rita (root viewer): no super-admin fields", not admin_keys(st), json.dumps(st)[:300])
st = status(api, "admin")
check("  admin: super-admin fields present", admin_keys(st) and st["links"]["failed_sign_ins"].startswith("/activity?"), st.get("links"))

# ── alert silences: editors of a node silence its alerts, scoped like the alerts
carl, _ = expect(api, "create user carl (editor on prod)", "POST", "/v1/iam/users", {"email": "carl@acme.test", "password": "carl-password-12"}, 201)
dora, _ = expect(api, "create user dora (editor on block core)", "POST", "/v1/iam/users", {"email": "dora@acme.test", "password": "dora-password-12"}, 201)
pol, _ = expect(api, "get prod policy again", "GET", f"/v1/iam/policy?resource_kind=stage&resource_id={prod['id']}")
expect(api, "grant carl editor on prod", "PUT", "/v1/iam/policy", {"resource": {"kind": "stage", "id": prod["id"]}, "etag": pol["etag"],
       "bindings": pol["bindings"] + [{"role": "roles/ipam.editor", "members": [{"type": "user", "id": carl["id"]}]}]})
pol, _ = expect(api, "get core policy", "GET", f"/v1/iam/policy?resource_kind=block&resource_id={blk['id']}")
expect(api, "grant dora editor on core", "PUT", "/v1/iam/policy", {"resource": {"kind": "block", "id": blk["id"]}, "etag": pol["etag"],
       "bindings": [{"role": "roles/ipam.editor", "members": [{"type": "user", "id": dora["id"]}]}]})
uc, ud = login("carl@acme.test", "carl-password-12"), login("dora@acme.test", "dora-password-12")
check("  me: dora may silence, alice may not", ud.call("GET", "/v1/auth/me")[1].get("can_silence_alerts") is True
      and ua.call("GET", "/v1/auth/me")[1].get("can_silence_alerts") is False)
dev_alert = {"alertname": "IpamCapacityCritical", "node": dev["id"], "reason": "dev is full on purpose"}
expect(ua, "a reader may not silence", "POST", "/v1/alert-silences", dev_alert, 403, "PERMISSION_DENIED")
expect(uc, "an editor of prod may not silence dev", "POST", "/v1/alert-silences", dev_alert, 403, "PERMISSION_DENIED")
expect(uc, "a silence needs a firing alert", "POST", "/v1/alert-silences", {**dev_alert, "node": prod["id"]}, 422, "VALIDATION_FAILED")
expect(ud, "a silence needs a reason", "POST", "/v1/alert-silences", {**dev_alert, "reason": " "}, 422, "VALIDATION_FAILED")
b, _ = expect(ud, "dora lists alerts", "GET", "/v1/alerts")
ov = next((a for a in b if a["labels"]["alertname"] == "IpamCrossOrgOverlap"), {})
check("  her overlap targets her block only", ov.get("target") == {"node": blk["id"]}, ov.get("target"))
s_ov, _ = expect(ud, "dora silences the overlap from her side", "POST", "/v1/alert-silences",
                 {"alertname": "IpamCrossOrgOverlap", **ov.get("target", {}), "reason": "accepted, NAT in place"}, 201)
check("  it covers every overlap of her block and names no other", "other_node" not in s_ov and "other_org" not in s_ov and not any(v in json.dumps(s_ov) for v in ("b.acme", "b-overlap", "10.0.200.0/24")), s_ov)
expect(ud, "a second silence for the same alert", "POST", "/v1/alert-silences", {"alertname": "IpamCrossOrgOverlap", **ov.get("target", {}), "reason": "again"}, 409, "DUPLICATE")
s_dev, h = expect(ud, "dora silences dev for a day", "POST", "/v1/alert-silences",
                  {**dev_alert, "expires_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() + 86400))}, 201)
check("  answers with ETag and Location", h.get("etag") == '"1"' and h.get("location") == f"/v1/alert-silences/{s_dev['id']}", h)
b, _ = expect(ud, "dora lists silences", "GET", "/v1/alert-silences")
check("  both, nothing of org B", {x["id"] for x in b["items"]} == {s_ov["id"], s_dev["id"]}
      and not any(v in json.dumps(b) for v in ("b.acme", "b-overlap")), json.dumps(b)[:300])
b, _ = expect(ub, "bob lists silences", "GET", "/v1/alert-silences")
check("  bob (prod only) sees none", b["items"] == [], b)
b, _ = expect(api, "admin lists active silences", "GET", "/v1/alert-silences?state=active")
check("  admin sees both", len(b["items"]) == 2, b)
expect(api, "unknown state", "GET", "/v1/alert-silences?state=nope", status=400)
expect(ua, "a reader may not turn it off", "PATCH", f"/v1/alert-silences/{s_dev['id']}", {"enabled": False}, 403, "PERMISSION_DENIED")
for _ in range(40):  # takes effect at the next evaluation (10 s)
    _, only, _ = ud.call("GET", "/v1/alerts?silenced=only")
    if any(a["labels"].get("node") == "core/dev" for a in only):
        break
    time.sleep(1)
check("dev alert is silenced at the next evaluation", any(a["labels"].get("node") == "core/dev" and a.get("status", {}).get("silencedBy") == [s_dev["id"]] for a in only), json.dumps(only)[:300])
b, _ = expect(ud, "dora lists alerts (default: unsilenced)", "GET", "/v1/alerts")
check("  dev and the overlap are left out", not any(a["labels"].get("node") == "core/dev" or a["labels"]["alertname"] == "IpamCrossOrgOverlap" for a in b), json.dumps(b)[:300])
st = status(ud, "dora")
check("  status lists them but counts them as silenced", st["alerts"]["counts"]["silenced"] >= 2 and st["alerts"]["counts"]["critical"] == 0, st["alerts"]["counts"])
check("  the silence reports that it hides an alert", ud.call("GET", f"/v1/alert-silences/{s_dev['id']}")[1].get("silencing") is True)
expect(ud, "turn it off with a stale revision", "PATCH", f"/v1/alert-silences/{s_dev['id']}", {"enabled": False}, 412, "REVISION_MISMATCH", {"If-Match": '"9"'})
b, _ = expect(ud, "turn it off", "PATCH", f"/v1/alert-silences/{s_dev['id']}", {"enabled": False}, headers={"If-Match": '"1"'})
check("  state disabled, edited by dora", b.get("state") == "disabled" and b.get("updated_by") == "dora@acme.test", b)
expect(ud, "an end date in the past", "PATCH", f"/v1/alert-silences/{s_dev['id']}", {"expires_at": "2000-01-01T00:00:00Z"}, 422, "VALIDATION_FAILED")
expect(uc, "an editor of prod may not delete it", "DELETE", f"/v1/alert-silences/{s_dev['id']}", status=403, code="PERMISSION_DENIED")
expect(ud, "delete the dev silence", "DELETE", f"/v1/alert-silences/{s_dev['id']}", status=204)
expect(api, "admin deletes the overlap silence", "DELETE", f"/v1/alert-silences/{s_ov['id']}", status=204)
expect(ud, "deleted silence is gone", "GET", f"/v1/alert-silences/{s_dev['id']}", status=404, code="NOT_FOUND")

# ── a secondary range over a network of the block that the caller may not see
dn = api.call("GET", f"/v1/stages/{dev['id']}/subnetworks")[1]["items"][0]
dp, _ = expect(api, "pod range in dev", "POST", f"/v1/subnetworks/{dn['id']}/secondary-ranges", {"name": "dev-pods", "kind": "pods", "cidr": "100.80.0.0/16"}, 201)
pn, _ = expect(uc, "carl creates a subnetwork in prod", "POST", f"/v1/stages/{prod['id']}/subnetworks", {"name": "carl-net", "subnet_type": "internal", "prefix_length": 28}, 201)
hidden = ("dev-pods", "dev-all", "100.80.0.0/16", dn["id"])
own = {"name": "carl-pods", "kind": "pods", "cidr": "100.80.8.0/24"}
dry = {"parent": {"kind": "subnetwork", "id": pn["id"]}, "cidr": own["cidr"]}
b, _ = expect(uc, "carl checks a range over it", "POST", "/v1/validate/cidr", dry)
check("  valid with a warning that names nothing", b["valid"] and len(b["warnings"]) == 1 and b["conflicts"] == [] and not any(v in json.dumps(b) for v in hidden), b)
b, _ = expect(ua, "alice checks the same", "POST", "/v1/validate/cidr", dry)
check("  she sees which one", "core/dev/dev-all/dev-pods" in b["warnings"][0]["message"] and [c["name"] for c in b["conflicts"]] == ["core/dev/dev-all/dev-pods"], b)
expect(api, "secondary_range_overlap reject", "PATCH", "/v1/settings", {"secondary_range_overlap": "reject"})
b, _ = expect(uc, "carl is refused", "POST", f"/v1/subnetworks/{pn['id']}/secondary-ranges", own, 409, "CIDR_OVERLAP")
check("  without a name or range", "may not see" in b["detail"] and not any(v in json.dumps(b) for v in hidden), b)
expect(api, "secondary_range_overlap warn", "PATCH", "/v1/settings", {"secondary_range_overlap": "warn"})
expect(uc, "carl creates it", "POST", f"/v1/subnetworks/{pn['id']}/secondary-ranges", own, 201)
in_block = lambda c, q="": [a for a in c.call("GET", "/v1/alerts" + q)[1] if a["labels"]["alertname"] == "IpamSecondaryRangeOverlap"]
for _ in range(40):
    if in_block(ua):
        break
    time.sleep(1)
al = in_block(ua)
check("alice sees one alert with both ranges", len(al) == 1 and al[0]["labels"].get("cidr") == "100.80.0.0/16" and {n["name"] for n in al[0]["nodes"]} == {"core/dev/dev-all/dev-pods", "core/prod/carl-net/carl-pods"}, al)
al = in_block(uc)
check("carl sees his own range only", len(al) == 1 and [n["name"] for n in al[0]["nodes"]] == ["core/prod/carl-net/carl-pods"] and "may not see" in al[0]["annotations"]["summary"] and not any(v in json.dumps(al) for v in hidden), al)
target = in_block(ud)[0]["target"]
check("  the silence names block and range", target == {"node": blk["id"], "cidr": "100.80.0.0/16"}, target)
quiet = {"alertname": "IpamSecondaryRangeOverlap", **target, "reason": "separate networks"}
expect(uc, "an editor of prod may not silence it", "POST", "/v1/alert-silences", {**quiet, "cidr": own["cidr"]}, 403, "PERMISSION_DENIED")
expect(ud, "the range is required", "POST", "/v1/alert-silences", {k: v for k, v in quiet.items() if k != "cidr"}, 422, "VALIDATION_FAILED")
expect(ud, "no other alert takes a range", "POST", "/v1/alert-silences", {**dev_alert, "cidr": own["cidr"]}, 422, "VALIDATION_FAILED")
sil, _ = expect(ud, "dora silences it", "POST", "/v1/alert-silences", quiet, 201)
check("  it keeps the range", sil.get("cidr") == "100.80.0.0/16", sil)
b, _ = expect(uc, "carl lists silences", "GET", "/v1/alert-silences")
check("  not this one, it names a range he may not see", b["items"] == [], b)
for _ in range(40):
    if not in_block(ua):
        break
    time.sleep(1)
check("  silenced for all", not in_block(ua) and in_block(ua, "?silenced=only") and in_block(uc, "?silenced=only"), in_block(ua))
expect(api, "delete the silence", "DELETE", f"/v1/alert-silences/{sil['id']}", status=204)
expect(uc, "delete carl's subnetwork", "DELETE", f"/v1/subnetworks/{pn['id']}?recursive=true", status=204)
dx, _ = expect(api, "a subnetwork in dev", "POST", f"/v1/subnetworks/{dn['id']}/secondary-ranges", {"name": "dev-more", "kind": "pods", "cidr": "100.81.0.0/16"}, 201)
expect(api, "  deleted with its ranges", "DELETE", f"/v1/subnetworks/{dn['id']}?recursive=true", status=204)
bin_ = {e["node_id"]: e for e in api.call("GET", "/v1/trash")[1]["items"]}
seen = [e["node_id"] for e in uc.call("GET", "/v1/trash")[1]["items"]]
check("  carl sees his deleted subnetwork, not the one in dev", pn["id"] in seen and dn["id"] not in seen, seen)
expect(uc, "  he may not restore the one in dev", "POST", f"/v1/trash/{bin_[dn['id']]['id']}/restore", status=403, code="PERMISSION_DENIED")
expect(ua, "  a reader may not restore either", "POST", f"/v1/trash/{bin_[pn['id']]['id']}/restore", status=403, code="PERMISSION_DENIED")
expect(uc, "  he restores his", "POST", f"/v1/trash/{bin_[pn['id']]['id']}/restore")
expect(uc, "  and deletes it again", "DELETE", f"/v1/subnetworks/{pn['id']}?recursive=true", status=204)
expect(api, "  dev comes back", "POST", f"/v1/trash/{bin_[dn['id']]['id']}/restore")
expect(api, "delete the pod range in dev", "DELETE", f"/v1/secondary-ranges/{dp['id']}", status=204)

# ── delegation: alice owner on block → may grant on dev
pol, _ = expect(api, "get block policy", "GET", f"/v1/iam/policy?resource_kind=block&resource_id={blk['id']}")
expect(api, "grant alice owner on block", "PUT", "/v1/iam/policy",
       {"resource": {"kind": "block", "id": blk["id"]}, "etag": pol["etag"],
        "bindings": [{"role": "roles/ipam.owner", "members": [{"type": "user", "id": alice["id"]}]}]})
pol, _ = expect(ua, "alice reads dev policy", "GET", f"/v1/iam/policy?resource_kind=stage&resource_id={dev['id']}")
expect(ua, "alice grants bob viewer on dev", "PUT", "/v1/iam/policy",
       {"resource": {"kind": "stage", "id": dev["id"]}, "etag": pol["etag"],
        "bindings": [{"role": "roles/ipam.viewer", "members": [{"type": "user", "id": bob["id"]}]}]})
expect(ub, "bob now reads dev", "GET", f"/v1/stages/{dev['id']}")
# As a delegated access admin (owner on the block), alice may now read the
# directory to pick members for the policies she manages.
expect(ua, "access admin lists the user directory", "GET", "/v1/iam/users")
expect(ua, "access admin lists groups", "GET", "/v1/iam/groups")
expect(ua, "alice cannot touch org policy", "PUT", "/v1/iam/policy",
       {"resource": {"kind": "org", "id": orgA["id"]}, "bindings": []}, 403, "PERMISSION_DENIED")
expect(ua, "alice cannot grant at root", "PUT", "/v1/iam/policy", {"resource": {"kind": "root"}, "bindings": []}, 403, "PERMISSION_DENIED")

# ── platform admin areas
expect(ua, "non-admin lists identity providers", "GET", "/v1/iam/identity-providers", status=403, code="PERMISSION_DENIED")
expect(ua, "non-admin creates hyperscaler", "POST", "/v1/hyperscalers", {"slug": "x", "display_name": "X"}, 403, "PERMISSION_DENIED")
expect(ua, "non-admin updates settings", "PATCH", "/v1/settings", {"alert_eval_interval_seconds": 30}, 403, "PERMISSION_DENIED")
b, _ = expect(ua, "non-admin reads reduced settings", "GET", "/v1/settings")
check("  keeps the fields the UI needs for everyone",
      {"utilization_warning_threshold", "utilization_critical_threshold", "protect_new_blocks", "trash_retention_days"} <= b.keys(), list(b.keys()))
check("  hides deployment configuration",
      not ({"alertmanager_url", "audit_retention_days", "webhooks", "elastic_url", "splunk_hec_url", "require_mfa_local_admins"} & b.keys()), list(b.keys()))
b, _ = expect(api, "super admin reads full settings", "GET", "/v1/settings")
check("  super admin sees deployment configuration",
      {"alertmanager_url", "audit_retention_days", "webhooks"} <= b.keys(), list(b.keys()))
expect(ua, "non-admin tests a webhook", "POST", "/v1/settings/integrations/webhook:ops/test", status=403, code="PERMISSION_DENIED")
expect(ua, "non-admin tests google sign-in", "POST", "/v1/settings/integrations/google/test", status=403, code="PERMISSION_DENIED")
expect(ua, "non-admin sets webhooks", "PATCH", "/v1/settings", {"webhooks": []}, 403, "PERMISSION_DENIED")
expect(api, "unknown webhook target", "POST", "/v1/settings/integrations/webhook:nope/test", status=404, code="NOT_FOUND")
expect(ua, "non-admin creates user", "POST", "/v1/iam/users", {"email": "y@acme.test", "password": "yyyyyyyyyyyyyyyy"}, 403, "PERMISSION_DENIED")
expect(ua, "non-admin may read catalogs", "GET", "/v1/hyperscalers")
expect(ua, "cross-origin cookie write", "POST", "/v1/auth/password", {"current_password": "a", "new_password": "b"}, 403, "PERMISSION_DENIED", {"Origin": "http://evil.example"})

# ── at least one super admin
me, _ = expect(api, "admin me", "GET", "/v1/auth/me")
admin_id = me["user"]["id"]
expect(api, "demote the only super admin", "PATCH", f"/v1/iam/users/{admin_id}", {"is_super_admin": False}, 409, "LAST_SUPER_ADMIN")
expect(api, "disable the only super admin", "PATCH", f"/v1/iam/users/{admin_id}", {"disabled": True}, 409, "LAST_SUPER_ADMIN")
expect(api, "delete the only super admin", "DELETE", f"/v1/iam/users/{admin_id}", status=409, code="LAST_SUPER_ADMIN")
expect(api, "promote alice", "PATCH", f"/v1/iam/users/{alice['id']}", {"is_super_admin": True})
expect(api, "now demoting admin works", "PATCH", f"/v1/iam/users/{admin_id}", {"is_super_admin": False})
expect(ua, "alice (new super admin) cannot demote herself", "PATCH", f"/v1/iam/users/{alice['id']}", {"is_super_admin": False}, 409, "LAST_SUPER_ADMIN")
expect(ua, "alice restores admin", "PATCH", f"/v1/iam/users/{admin_id}", {"is_super_admin": True})
expect(api, "alice back to normal", "PATCH", f"/v1/iam/users/{alice['id']}", {"is_super_admin": False})
expect(api, "local provider cannot be disabled", "PATCH", "/v1/iam/identity-providers/local", {"enabled": False}, 422, "VALIDATION_FAILED")
expect(api, "local provider cannot be deleted", "DELETE", "/v1/iam/identity-providers/local", status=409, code="IN_USE")

# ── disable user, revoke token, logout
expect(api, "disable bob", "PATCH", f"/v1/iam/users/{bob['id']}", {"disabled": True})
expect(ub, "bob's session is gone", "GET", "/v1/orgs", status=401, code="UNAUTHENTICATED")
expect(anon, "bob cannot sign in", "POST", "/v1/auth/login", {"email": "bob@acme.test", "password": "bob-password-123"}, 401, "UNAUTHENTICATED")
expect(api, "a token cannot create a token", "POST", "/v1/iam/tokens", {"name": "child"}, 403, "PERMISSION_DENIED")
t2, _ = expect(admin, "second token", "POST", "/v1/iam/tokens", {"name": "tmp"}, 201)
expect(api, "revoke it", "DELETE", f"/v1/iam/tokens/{t2['id']}", status=204)
expect(Client(t2["token"]), "revoked token rejected", "GET", "/v1/orgs", status=401, code="UNAUTHENTICATED")
expect(ua, "alice logs out", "POST", "/v1/auth/logout", status=204)
expect(ua, "alice's session ended", "GET", "/v1/orgs", status=401, code="UNAUTHENTICATED")

# ── OIDC federation (fake IdP standing in for Google / Entra)
fake, _ = expect(api, "register OIDC provider", "POST", "/v1/iam/identity-providers",
                 {"id": "fake", "kind": "oidc", "display_name": "Fake SSO", "issuer": IDP, "client_id": "ipam-test",
                  "client_secret_env": "FAKE_IDP_SECRET", "allowed_domains": ["acme.test"]}, 201)
check("  secret configured + redirect uri", fake["secret_configured"] and fake["redirect_uri"].endswith("/v1/auth/oidc/fake/callback"), fake)
expect(api, "second oidc provider rejected", "POST", "/v1/iam/identity-providers",
       {"id": "fake2", "kind": "oidc", "display_name": "Fake 2", "issuer": IDP, "client_id": "x", "client_secret_env": "FAKE_IDP_SECRET"}, 409, "DUPLICATE")
expect(api, "okta without issuer rejected", "POST", "/v1/iam/identity-providers",
       {"id": "okta", "kind": "okta", "display_name": "Okta", "client_id": "x", "client_secret_env": "OKTA_SECRET"}, 422, "VALIDATION_FAILED")
expect(api, "entra without tenant rejected", "POST", "/v1/iam/identity-providers",
       {"id": "ms", "kind": "entra", "display_name": "MS", "client_id": "x", "client_secret_env": "MS_SECRET"}, 422, "VALIDATION_FAILED")
expect(api, "plain-http issuer rejected", "POST", "/v1/iam/identity-providers",
       {"id": "bad", "kind": "oidc", "display_name": "Bad", "issuer": "http://idp.example.com", "client_id": "x", "client_secret_env": "BAD"}, 422, "VALIDATION_FAILED")
expect(api, "test entra with no provider set up", "POST", "/v1/settings/integrations/entra/test", status=404, code="NOT_FOUND")
expect(api, "google provider for the integration test", "POST", "/v1/iam/identity-providers",
       {"id": "google", "kind": "google", "display_name": "Google", "issuer": IDP, "client_id": "x", "client_secret_env": "FAKE_IDP_SECRET"}, 201)
b, _ = expect(api, "test google fetches the discovery document", "POST", "/v1/settings/integrations/google/test")
check("  discovery reachable", b["ok"], b)
expect(api, "remove the google provider", "DELETE", "/v1/iam/identity-providers/google", status=204)
team, _ = expect(api, "group mapped to IdP group", "POST", "/v1/iam/groups",
                 {"name": "cloud-team", "mappings": [{"provider": "fake", "external_group": "net-admins"}]}, 201)
pol, _ = expect(api, "get org B policy", "GET", f"/v1/iam/policy?resource_kind=org&resource_id={orgB['id']}")
expect(api, "grant cloud-team viewer on org B", "PUT", "/v1/iam/policy",
       {"resource": {"kind": "org", "id": orgB["id"]}, "etag": pol["etag"],
        "bindings": [{"role": "roles/ipam.viewer", "members": [{"type": "group", "id": team["id"]}]}]})
b, _ = expect(anon, "providers now include fake", "GET", "/v1/auth/providers")
check("  login_url advertised", any(p["id"] == "fake" and p["login_url"] == "/v1/auth/oidc/fake/login" for p in b["items"]), b)


def oidc_login(email, extra=None, redirect="/after"):
    c = Client()
    s, _, h = c.call("GET", f"/v1/auth/oidc/fake/login?redirect={urllib.parse.quote(redirect)}")
    if s != 302 or not h.get("location", "").startswith(IDP):
        return c, s, h.get("location", ""), None
    params = {"login_hint": email, **(extra or {})}
    s, _, h = c.call("GET", h["location"] + "&" + urllib.parse.urlencode(params))
    callback = h.get("location", "")
    s, _, h = c.call("GET", callback)
    return c, s, h.get("location", ""), callback


carol, s, loc, cb = oidc_login("carol@acme.test", {"groups": "net-admins,other", "name": "Carol"})
check("callback redirects to the requested page", s == 302 and loc == "/after", f"{s} {loc}")
b, _ = expect(carol, "carol is signed in", "GET", "/v1/auth/me")
check("  JIT-provisioned via fake, group synced", b["user"]["provider"] == "fake" and any(g["name"] == "cloud-team" and g["source"] == "fake" for g in b["user"]["groups"]), b)
b, _ = expect(carol, "carol lists orgs", "GET", "/v1/orgs")
check("  sees org B through IdP group", [o["name"] for o in b["items"]] == ["b.acme"], b)
oidc_login("carol@acme.test", {"groups": ""})
b, _ = expect(api, "carol re-login without the group", "GET", f"/v1/iam/users?q=carol")
check("  IdP membership removed on next sign-in", b["items"] and not any(g["source"] == "fake" for g in b["items"][0]["groups"]), b)
c, s, loc, cb = oidc_login("eve@evil.test")
check("foreign domain refused", s == 302 and "login_error" in loc and "not+allowed" in loc, loc)
c, s, loc, cb = oidc_login("frank@acme.test", {"email_verified": "false"})
check("unverified email refused", "login_error" in loc and "verified" in urllib.parse.unquote_plus(loc), loc)
s, _, h = Client().call("GET", cb)
check("callback replay refused", s == 302 and "login_error" in h.get("location", ""), h.get("location"))
expect(api, "turn off auto-provisioning", "PATCH", "/v1/iam/identity-providers/fake", {"auto_provision": False})
c, s, loc, cb = oidc_login("dave@acme.test")
check("unknown user refused without auto-provisioning", "login_error" in loc and "no+account" in loc, loc)
expect(api, "pre-provision dave", "POST", "/v1/iam/users", {"provider": "fake", "email": "dave@acme.test"}, 201)
dave, s, loc, cb = oidc_login("dave@acme.test", {"sub": "dave-subject-1"})
b, _ = expect(dave, "pre-provisioned dave signs in", "GET", "/v1/auth/me")
check("  subject linked on first sign-in", b["user"]["external_subject"] == "dave-subject-1", b)
expect(api, "local user with external_subject rejected", "POST", "/v1/iam/users", {"email": "x@acme.test", "password": "x-password-1234", "external_subject": "oid-1"}, 422, "VALIDATION_FAILED")
erin, _ = expect(api, "pre-create erin with her subject", "POST", "/v1/iam/users", {"provider": "fake", "email": "erin@acme.test", "external_subject": "erin-oid"}, 201)
check("  subject stored", erin["external_subject"] == "erin-oid", erin)
erin_c, s, loc, cb = oidc_login("erin-other@acme.test", {"sub": "erin-oid"})
b, _ = expect(erin_c, "erin signs in by subject", "GET", "/v1/auth/me")
check("  same account", b["user"]["id"] == erin["id"], b)
expect(api, "provider with users cannot be deleted", "DELETE", "/v1/iam/identity-providers/fake", status=409, code="IN_USE")

# ── Custom roles
ua = login("alice@acme.test", "alice-password-1")
b, _ = expect(ua, "anyone signed in lists permissions", "GET", "/v1/iam/permissions")
check("  every permission has a description", len(b["items"]) >= 20 and all(p["description"] for p in b["items"]), b)
expect(anon, "permissions need sign-in", "GET", "/v1/iam/permissions", status=401, code="UNAUTHENTICATED")
role_body = {"name": "allocate-only", "title": "Allocate only", "permissions": ["ipam.stages.get", "ipam.subnetworks.get", "ipam.subnetworks.create"]}
expect(ua, "non-admin cannot create a role", "POST", "/v1/iam/roles", role_body, 403, "PERMISSION_DENIED")
expect(ua, "non-admin cannot change a role", "PATCH", "/v1/iam/roles/roles%2Fipam.viewer", {"title": "x"}, 403, "PERMISSION_DENIED")
expect(ua, "non-admin cannot delete a role", "DELETE", "/v1/iam/roles/roles%2Fipam.viewer", status=403, code="PERMISSION_DENIED")
expect(api, "unknown permission rejected", "POST", "/v1/iam/roles", {**role_body, "name": "typo", "permissions": ["ipam.subnetworks.gett"]}, 422, "VALIDATION_FAILED")
expect(api, "bad role name rejected", "POST", "/v1/iam/roles", {**role_body, "name": "Bad Name"}, 422, "VALIDATION_FAILED")
role, _ = expect(api, "create roles/custom.allocate-only", "POST", "/v1/iam/roles", role_body, 201)
check("  id and flags", role["id"] == "roles/custom.allocate-only" and role["builtin"] is False, role)
expect(api, "duplicate role name", "POST", "/v1/iam/roles", role_body, 409, "DUPLICATE")
expect(api, "read it back by its short id", "GET", "/v1/iam/roles/custom.allocate-only")
expect(api, "built-in roles cannot be changed", "PATCH", "/v1/iam/roles/roles%2Fipam.viewer", {"title": "x"}, 403, "PERMISSION_DENIED")
expect(api, "built-in roles cannot be deleted", "DELETE", "/v1/iam/roles/roles%2Fipam.owner", status=403, code="PERMISSION_DENIED")
stg_r, _ = expect(api, "stage for the role", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "shared", "prefix_length": 24}, 201)
carla, _ = expect(api, "create user carla", "POST", "/v1/iam/users", {"email": "carla@acme.test", "display_name": "Carla", "password": "carla-password-1"}, 201)
pol, _ = expect(api, "stage policy", "GET", f"/v1/iam/policy?resource_kind=stage&resource_id={stg_r['id']}")
expect(api, "bind carla to the custom role", "PUT", "/v1/iam/policy", {"resource": {"kind": "stage", "id": stg_r["id"]}, "etag": pol["etag"],
       "bindings": [{"role": role["id"], "members": [{"type": "user", "id": carla["id"]}]}]})
ur = login("carla@acme.test", "carla-password-1")
sub, _ = expect(ur, "carla creates a subnetwork", "POST", f"/v1/stages/{stg_r['id']}/subnetworks", {"name": "carla-net", "subnet_type": "internal", "prefix_length": 28}, 201)
expect(ur, "carla cannot delete it", "DELETE", f"/v1/subnetworks/{sub['id']}", status=403, code="PERMISSION_DENIED", headers={"If-Match": f'"{sub["revision"]}"'})
expect(api, "a role in use cannot be deleted", "DELETE", f"/v1/iam/roles/{role['id'].replace('/', '%2F')}", status=409, code="IN_USE")
b, _ = expect(api, "  the problem counts the bindings", "DELETE", "/v1/iam/roles/custom.allocate-only", status=409, code="IN_USE")
check("  names how many", "1 binding" in b["detail"], b)
expect(api, "add delete to the role", "PATCH", "/v1/iam/roles/custom.allocate-only", {"permissions": role_body["permissions"] + ["ipam.subnetworks.delete"]})
expect(ur, "the change applies at once", "DELETE", f"/v1/subnetworks/{sub['id']}", status=204, headers={"If-Match": f'"{sub["revision"]}"'})
expect(api, "empty permission list rejected", "PATCH", "/v1/iam/roles/custom.allocate-only", {"permissions": []}, 422, "VALIDATION_FAILED")
b, _ = expect(api, "role changes are audited", "GET", "/v1/audit?kind=role")
check("  create and update events", len(b["items"]) >= 2, b)
pol, _ = expect(api, "stage policy again", "GET", f"/v1/iam/policy?resource_kind=stage&resource_id={stg_r['id']}")
expect(api, "unbind carla", "PUT", "/v1/iam/policy", {"resource": {"kind": "stage", "id": stg_r["id"]}, "etag": pol["etag"], "bindings": []})
expect(api, "delete the unused role", "DELETE", "/v1/iam/roles/custom.allocate-only", status=204)

# ── Service accounts
ua = login("alice@acme.test", "alice-password-1")
expect(ua, "non-admin cannot list service accounts", "GET", "/v1/iam/service-accounts", status=403, code="PERMISSION_DENIED")
expect(ua, "non-admin cannot create one", "POST", "/v1/iam/service-accounts", {"name": "sa-x"}, 403, "PERMISSION_DENIED")
expect(ua, "non-admin cannot list its tokens", "GET", f"/v1/iam/service-accounts/{alice['id']}/tokens", status=403, code="PERMISSION_DENIED")
expect(api, "bad service account name", "POST", "/v1/iam/service-accounts", {"name": "ci"}, 422, "VALIDATION_FAILED")
sa, _ = expect(api, "create service account", "POST", "/v1/iam/service-accounts", {"name": "sa-ci"}, 201)
expect(api, "duplicate service account", "POST", "/v1/iam/service-accounts", {"name": "sa-ci"}, 409, "DUPLICATE")
expect(api, "a human is not a service account", "GET", f"/v1/iam/service-accounts/{alice['id']}", status=404, code="NOT_FOUND")
b, _ = expect(api, "service accounts stay out of the user list", "GET", "/v1/iam/users")
check("  not listed as a user", all(u["email"] != "sa-ci@service-account.invalid" for u in b["items"]), b)
expect(api, "service account cannot sign in", "POST", "/v1/auth/login", {"email": "sa-ci@service-account.invalid", "password": "anything-at-all-1"}, 401, "UNAUTHENTICATED")
expect(api, "service account cannot be a group member", "POST", "/v1/iam/groups", {"name": "sa-group", "members": [sa["id"]]}, 422, "VALIDATION_FAILED")
pol, _ = expect(api, "org A policy", "GET", f"/v1/iam/policy?resource_kind=org&resource_id={orgA['id']}")
expect(api, "bind sa-ci as editor on org A", "PUT", "/v1/iam/policy", {"resource": {"kind": "org", "id": orgA["id"]}, "etag": pol["etag"],
       "bindings": pol["bindings"] + [{"role": "roles/ipam.editor", "members": [{"type": "serviceAccount", "id": sa["id"]}]}]})
pol, _ = expect(api, "org A policy lists it as a service account", "GET", f"/v1/iam/policy?resource_kind=org&resource_id={orgA['id']}")
check("  member type", any(m["type"] == "serviceAccount" and m["id"] == sa["id"] for x in pol["bindings"] for m in x["members"]), pol)
satok, _ = expect(api, "create token for sa-ci", "POST", f"/v1/iam/service-accounts/{sa['id']}/tokens", {"name": "pipeline"}, 201)
bot = Client(satok["token"])
expect(bot, "token creates a block in org A", "POST", f"/v1/orgs/{orgA['id']}/blocks", {"name": "bot", "cidr": "10.7.0.0/16"}, 201)
expect(bot, "token is refused in org B", "POST", f"/v1/orgs/{orgB['id']}/blocks", {"name": "bot", "cidr": "10.7.0.0/16"}, 403, "PERMISSION_DENIED")
b, _ = expect(api, "audit shows the service account as actor", "GET", "/v1/audit?actor=serviceAccount:sa-ci")
check("  events recorded", len(b["items"]) >= 1, b)
tl, _ = expect(api, "token list hides the secret", "GET", f"/v1/iam/service-accounts/{sa['id']}/tokens")
check("  one token without secret", len(tl["items"]) == 1 and "token" not in tl["items"][0], tl)
expect(api, "disable sa-ci", "PATCH", f"/v1/iam/service-accounts/{sa['id']}", {"disabled": True})
expect(bot, "disabled account is refused", "GET", "/v1/orgs", status=401, code="UNAUTHENTICATED")
expect(api, "no token for a disabled account", "POST", f"/v1/iam/service-accounts/{sa['id']}/tokens", {"name": "x"}, 422, "VALIDATION_FAILED")
expect(api, "enable sa-ci", "PATCH", f"/v1/iam/service-accounts/{sa['id']}", {"disabled": False})
expect(bot, "disabling revoked the token", "GET", "/v1/orgs", status=401, code="UNAUTHENTICATED")
satok, _ = expect(api, "new token", "POST", f"/v1/iam/service-accounts/{sa['id']}/tokens", {"name": "again"}, 201)
bot = Client(satok["token"])
expect(bot, "new token works", "GET", "/v1/orgs")
expect(api, "revoke the token", "DELETE", f"/v1/iam/service-accounts/{sa['id']}/tokens/{satok['id']}", status=204)
expect(bot, "revoked token is refused", "GET", "/v1/orgs", status=401, code="UNAUTHENTICATED")
satok, _ = expect(api, "token before delete", "POST", f"/v1/iam/service-accounts/{sa['id']}/tokens", {"name": "last"}, 201)
expect(api, "delete service account", "DELETE", f"/v1/iam/service-accounts/{sa['id']}", status=204)
expect(Client(satok["token"]), "deleted account's token is refused", "GET", "/v1/orgs", status=401, code="UNAUTHENTICATED")
pol, _ = expect(api, "org A policy after delete", "GET", f"/v1/iam/policy?resource_kind=org&resource_id={orgA['id']}")
check("  binding removed with the account", not any(m["id"] == sa["id"] for x in pol["bindings"] for m in x["members"]), pol)

# ── Trash
orgT, _ = expect(api, "trash: org", "POST", "/v1/orgs", {"name": "t.acme", "hyperscaler": "aws"}, 201)
blkT, _ = expect(api, "trash: block", "POST", f"/v1/orgs/{orgT['id']}/blocks", {"name": "tb", "cidr": "10.77.0.0/16", "deletion_protection": False}, 201)
expect(api, "trash: delete it", "DELETE", f"/v1/blocks/{blkT['id']}", status=204)
_, tr, _ = api.call("GET", "/v1/trash")
tent = next((e for e in tr["items"] if e["node_id"] == blkT["id"]), None)
check("admin sees the trash entry", tent is not None, tr)
_, tr, _ = ua.call("GET", "/v1/trash")
check("alice does not see it", not any(e["node_id"] == blkT["id"] for e in tr["items"]), tr)
expect(ua, "alice cannot restore it", "POST", f"/v1/trash/{tent['id']}/restore", status=403, code="PERMISSION_DENIED")
expect(ua, "alice cannot purge it", "DELETE", f"/v1/trash/{tent['id']}", status=403, code="PERMISSION_DENIED")
expect(Client(), "anonymous cannot list the trash", "GET", "/v1/trash", status=401, code="UNAUTHENTICATED")
pol, _ = expect(api, "t.acme policy", "GET", f"/v1/iam/policy?resource_kind=org&resource_id={orgT['id']}")
expect(api, "grant alice editor on t.acme", "PUT", "/v1/iam/policy",
       {"resource": {"kind": "org", "id": orgT["id"]}, "etag": pol["etag"],
        "bindings": [{"role": "roles/ipam.editor", "members": [{"type": "user", "id": alice["id"]}]}]})
_, tr, _ = ua.call("GET", "/v1/trash")
check("alice sees entries she could create again", any(e["node_id"] == blkT["id"] for e in tr["items"]), tr)
expect(ua, "alice restores it", "POST", f"/v1/trash/{tent['id']}/restore", status=200)

# ── Two-factor sign-in (TOTP)
def totp(secret_b32, offset=0):
    key = base64.b32decode(secret_b32 + "=" * (-len(secret_b32) % 8))
    mac = hmac.new(key, struct.pack(">Q", int(time.time()) // 30 + offset), hashlib.sha1).digest()
    o = mac[-1] & 15
    return "%06d" % ((struct.unpack(">I", mac[o:o + 4])[0] & 0x7FFFFFFF) % 1000000)


mfa_user, _ = expect(api, "create a local user for MFA", "POST", "/v1/iam/users", {"email": "mia@acme.test", "password": "mia-password-123"}, 201)
mc = login("mia@acme.test", "mia-password-123")
b, _ = expect(mc, "mfa status starts off", "GET", "/v1/auth/mfa")
check("  available, not enabled", b["available"] is True and b["enabled"] is False, b)
b, _ = expect(mc, "begin TOTP setup", "POST", "/v1/auth/mfa/totp", None, 200)
check("  secret and otpauth URI", b["uri"].startswith("otpauth://totp/") and b["secret"] in b["uri"], b)
secret = b["secret"]
expect(mc, "a wrong code does not turn it on", "POST", "/v1/auth/mfa/totp/confirm", {"code": "000000"}, 422, "VALIDATION_FAILED")
b, _ = expect(mc, "the right code turns it on", "POST", "/v1/auth/mfa/totp/confirm", {"code": totp(secret)}, 200)
recovery = b["recovery_codes"]
check("  ten recovery codes", len(recovery) == 10, b)
expect(mc, "setup again while on", "POST", "/v1/auth/mfa/totp", None, 409, "DUPLICATE")
b, _ = expect(api, "the user list shows it", "GET", f"/v1/iam/users/{mfa_user['id']}")
check("  mfa_enabled", b["mfa_enabled"] is True, b)

c = Client()
s, b, _ = c.call("POST", "/v1/auth/login", {"email": "mia@acme.test", "password": "mia-password-123"})
check("password alone gives a challenge, no session", s == 200 and b.get("mfa_required") is True and "set-cookie" not in _, (s, b))
chal = b["challenge"]
expect(c, "a wrong code is refused", "POST", "/v1/auth/login/mfa", {"challenge": chal, "code": "111111"}, 401, "UNAUTHENTICATED")
expect(c, "an unknown challenge is refused", "POST", "/v1/auth/login/mfa", {"challenge": "ipam_m_nope", "code": totp(secret, 1)}, 401, "UNAUTHENTICATED")
b, _ = expect(c, "the next step's code signs in", "POST", "/v1/auth/login/mfa", {"challenge": chal, "code": totp(secret, 1)}, 200)
check("  signed in as mia", b["user"]["email"] == "mia@acme.test", b)
expect(c, "  and the session works", "GET", "/v1/auth/me")
s, b, _ = Client().call("POST", "/v1/auth/login", {"email": "mia@acme.test", "password": "mia-password-123"})
expect(Client(), "the same code twice is refused", "POST", "/v1/auth/login/mfa", {"challenge": b["challenge"], "code": totp(secret, 1)}, 401, "UNAUTHENTICATED")
s, b, _ = Client().call("POST", "/v1/auth/login", {"email": "mia@acme.test", "password": "mia-password-123"})
expect(Client(), "a recovery code signs in", "POST", "/v1/auth/login/mfa", {"challenge": b["challenge"], "code": recovery[0]}, 200)
s, b, _ = Client().call("POST", "/v1/auth/login", {"email": "mia@acme.test", "password": "mia-password-123"})
expect(Client(), "a recovery code works once", "POST", "/v1/auth/login/mfa", {"challenge": b["challenge"], "code": recovery[0]}, 401, "UNAUTHENTICATED")
s, ev, _ = api.call("GET", "/v1/audit?action=sign_in_failed&limit=20")
reasons = [api.call("GET", f"/v1/audit/{e['id']}")[1]["after"].get("reason") for e in ev["items"]] if s == 200 else []
check("wrong codes are audited as SIGN_IN_FAILED (bad_mfa)", "bad_mfa" in reasons, reasons)
s, ev, _ = api.call("GET", "/v1/audit?action=mfa_enabled")
check("  and enrolling as mfa_enabled", s == 200 and len(ev["items"]) >= 1, ev)

expect(ua, "a non-admin cannot reset MFA", "DELETE", f"/v1/iam/users/{mfa_user['id']}/mfa", status=403, code="PERMISSION_DENIED")
expect(api, "an admin resets it", "DELETE", f"/v1/iam/users/{mfa_user['id']}/mfa", status=204)
expect(api, "  nothing left to reset", "DELETE", f"/v1/iam/users/{mfa_user['id']}/mfa", status=404, code="NOT_FOUND")
login("mia@acme.test", "mia-password-123")  # the password signs in again

# policy: a local super admin without MFA can only use /v1/auth until they set it up
root2, _ = expect(api, "create a local super admin", "POST", "/v1/iam/users", {"email": "root2@acme.test", "password": "root2-password-12", "is_super_admin": True}, 201)
r2 = login("root2@acme.test", "root2-password-12")
expect(api, "turn the policy on", "PATCH", "/v1/settings", {"require_mfa_local_admins": True}, 200)
expect(r2, "the admin is locked out of the API", "GET", "/v1/orgs", status=403, code="MFA_REQUIRED")
b, _ = expect(r2, "  /v1/auth/me still answers", "GET", "/v1/auth/me")
check("  and says setup is required", b["mfa_setup_required"] is True, b)
b, _ = expect(r2, "  setup works", "POST", "/v1/auth/mfa/totp", None, 200)
expect(r2, "  confirm", "POST", "/v1/auth/mfa/totp/confirm", {"code": totp(b["secret"])}, 200)
expect(r2, "  and the API opens", "GET", "/v1/orgs")
expect(api, "API tokens are unaffected", "GET", "/v1/orgs")
expect(api, "turn the policy off", "PATCH", "/v1/settings", {"require_mfa_local_admins": False}, 200)

# ── password reset by mail: open to everyone, says nothing about accounts
box = Mailbox(SMTP_PORT)


def reset_link(address, n, kind="reset"):
    """The token of the n-th mail to address."""
    deadline = time.time() + 10
    while len(box.to(address)) < n and time.time() < deadline:
        time.sleep(0.1)
    return re.search(re.escape(BASE) + rf"/#{kind}=(\S+)", box.to(address)[n - 1][1])[1]


b, _ = expect(anon, "the sign-in page offers the reset", "GET", "/v1/auth/providers")
check("  on the local entry only", [p["id"] for p in b["items"] if p.get("password_reset")] == ["local"], b)
expect(api, "create a local user", "POST", "/v1/iam/users", {"email": "paula@acme.test", "password": "paula-password-12"}, 201)
paula = login("paula@acme.test", "paula-password-12")
rt, _ = expect(paula, "paula has an API token", "POST", "/v1/iam/tokens", {"name": "ci"}, 201)
for who in ("paula@acme.test", "nobody@acme.test"):
    b, h = expect(Client(), f"ask for {who}", "POST", "/v1/auth/password-reset", {"email": who}, 202, headers={"Host": "evil.test"})
    check("  the same empty answer", b is None, b)
tok = reset_link("paula@acme.test", 1)
expect(Client(), "a short password is refused", "POST", "/v1/auth/password-reset/confirm", {"token": tok, "new_password": "short"}, 422, "VALIDATION_FAILED")
expect(Client(), "a wrong token is refused", "POST", "/v1/auth/password-reset/confirm", {"token": tok[:-1], "new_password": "paula-password-34"}, 401, "UNAUTHENTICATED")
expect(Client(), "the link sets a new password", "POST", "/v1/auth/password-reset/confirm", {"token": tok, "new_password": "paula-password-34"}, 204)
expect(Client(), "  once", "POST", "/v1/auth/password-reset/confirm", {"token": tok, "new_password": "paula-password-56"}, 401, "UNAUTHENTICATED")
expect(paula, "the old session is over", "GET", "/v1/auth/me", status=401)
expect(Client(rt["token"]), "  and the API token", "GET", "/v1/auth/me", status=401)
expect(Client(), "the old password is refused", "POST", "/v1/auth/login", {"email": "paula@acme.test", "password": "paula-password-12"}, 401)
login("paula@acme.test", "paula-password-34")
b, _ = expect(api, "the reset is audited", "GET", "/v1/audit?action=password_reset")
check("  once, without the token", len(b["items"]) == 1 and tok not in json.dumps(b), b)
expect(Client(), "ask for the admin with two-factor", "POST", "/v1/auth/password-reset", {"email": "root2@acme.test"}, 202)
expect(Client(), "  reset it", "POST", "/v1/auth/password-reset/confirm", {"token": reset_link("root2@acme.test", 1), "new_password": "root2-password-34"}, 204)
b, _ = expect(Client(), "  the sign-in still needs a code", "POST", "/v1/auth/login", {"email": "root2@acme.test", "password": "root2-password-34"})
check("    mfa_required", b.get("mfa_required") is True, b)
for _ in range(2):
    Client().call("POST", "/v1/auth/password-reset", {"email": "nobody@acme.test"})
expect(Client(), "the 4th request for one email is throttled", "POST", "/v1/auth/password-reset", {"email": "nobody@acme.test"}, 429, "TOO_MANY_REQUESTS")
check("nobody else got a mail", {a for to, _ in box.mails for a in to} == {"paula@acme.test", "root2@acme.test"}, box.mails)

# ── invitations by mail: the user sets the first password, nobody else knows it
ivy, _ = expect(api, "invite ivy", "POST", "/v1/iam/users", {"email": "ivy@acme.test", "invite": True}, 201, headers={"Host": "evil.test"})
check("  no password yet, and an end date", ivy["has_password"] is False and ivy["invite_expires_at"], ivy)
tok = reset_link("ivy@acme.test", 1, "invite")
check("  the mail names who invites", ADMIN in box.to("ivy@acme.test")[0][1], box.to("ivy@acme.test"))
check("  the answer has no token", tok not in json.dumps(ivy), ivy)
expect(Client(), "  nobody can sign in yet", "POST", "/v1/auth/login", {"email": "ivy@acme.test", "password": ""}, 401)
expect(paula := login("paula@acme.test", "paula-password-34"), "a plain user cannot invite", "POST", "/v1/iam/users", {"email": "z@acme.test", "invite": True}, 403, "PERMISSION_DENIED")
expect(paula, "  nor invite again", "POST", f"/v1/iam/users/{ivy['id']}/invite", status=403, code="PERMISSION_DENIED")
expect(Client(), "  nor can a stranger", "POST", f"/v1/iam/users/{ivy['id']}/invite", status=401)
check("  it says how long the link works", "within 24 hours" in box.to("ivy@acme.test")[0][1], box.to("ivy@acme.test"))
expect(api, "invitations valid for two days", "PATCH", "/v1/settings", {"invite_valid_hours": 48})
expect(api, "invite ivy again", "POST", f"/v1/iam/users/{ivy['id']}/invite")
tok2 = reset_link("ivy@acme.test", 2, "invite")
check("  the mail says two days", "within 2 days" in box.to("ivy@acme.test")[1][1], box.to("ivy@acme.test"))
expect(Client(), "  the first link is dead", "POST", "/v1/auth/password-reset/confirm", {"token": tok, "new_password": "ivy-password-1234"}, 401, "UNAUTHENTICATED")
expect(Client(), "  a password that is too simple", "POST", "/v1/auth/password-reset/confirm", {"token": tok2, "new_password": "ivyivyivyivy"}, 422, "VALIDATION_FAILED")
expect(Client(), "  the second sets the password", "POST", "/v1/auth/password-reset/confirm", {"token": tok2, "new_password": "ivy-password-1234"}, 204)
login("ivy@acme.test", "ivy-password-1234")
b, _ = expect(api, "the invitation is closed", "GET", f"/v1/iam/users/{ivy['id']}")
check("  and she has a password", b["has_password"] and b["invite_expires_at"] is None, b)
expect(api, "  so she cannot be invited again", "POST", f"/v1/iam/users/{ivy['id']}/invite", status=422, code="VALIDATION_FAILED")
expect(api, "an unknown user", "POST", "/v1/iam/users/00000000-0000-0000-0000-00000000dead/invite", status=404, code="NOT_FOUND")
b, _ = expect(api, "the audit log has the invitations", "GET", "/v1/audit?limit=100")
mine = [(e["action"], e["actor"]) for e in b["items"] if e["resource"]["id"] == ivy["id"]]
check("  who invited her, and who again", mine.count(("create", ADMIN)) == 1 and ("update", ADMIN) in mine, mine)
check("  without the tokens", tok not in json.dumps(b) and tok2 not in json.dumps(b), b)
expect(api, "a refused recipient", "POST", "/v1/iam/users", {"email": "refused@acme.test", "invite": True}, 503, "UNAVAILABLE")
b, _ = expect(api, "  leaves no account", "GET", "/v1/iam/users?q=refused")
check("    none", b["items"] == [], b)
expect(api, "a federated user is not invited", "POST", "/v1/iam/users", {"provider": "fake", "email": "f@acme.test", "invite": True}, 422, "VALIDATION_FAILED")

print(f"\n{passed} passed, {failed} failed")
sys.exit(1 if failed else 0)
