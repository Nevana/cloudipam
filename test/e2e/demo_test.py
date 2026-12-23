"""End-to-end test of demo mode: anyone may sign in without a password and read,
nobody can change anything. scripts/e2e.sh runs it twice on one database:

    python3 test/e2e/demo_test.py http://127.0.0.1:18080 <admin password> bin/ipamctl on    IPAM_DEMO=on
    python3 test/e2e/demo_test.py http://127.0.0.1:18080 <admin password> bin/ipamctl off   after a restart without it
"""
import datetime, http.cookiejar, json, os, re, subprocess, sys, urllib.error, urllib.request

BASE, ADMIN_PW, CLI, PHASE = sys.argv[1:5]
DEMO = "demo@cloudipam.invalid"
TOKEN_FILE = os.environ["DEMO_TOKEN_FILE"]  # carries a visitor's token over the restart
passed = failed = 0


class Client:
    def __init__(self, token=None):
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        self.token = token

    def call(self, method, path, body=None):
        req = urllib.request.Request(BASE + path, data=json.dumps(body).encode() if body is not None else None, method=method)
        req.add_header("Content-Type", "application/json")
        if self.token:
            req.add_header("Authorization", "Bearer " + self.token)
        try:
            r = self.opener.open(req)
            status, raw = r.status, r.read()
        except urllib.error.HTTPError as e:
            status, raw = e.code, e.read()
        return status, json.loads(raw) if raw else None


def check(label, cond, extra=""):
    global passed, failed
    print(("PASS " if cond else "FAIL ") + label + ("" if cond else f" {extra}"))
    passed += bool(cond)
    failed += not cond


def expect(c, label, method, path, body=None, status=200, code=None):
    s, b = c.call(method, path, body)
    check(label, s == status and (code is None or (b or {}).get("code") == code), (s, b))
    return b


def finish():
    print(f"\n{passed} passed, {failed} failed")
    sys.exit(1 if failed else 0)


admin = Client()
expect(admin, "admin signs in", "POST", "/v1/auth/login", {"email": "admin@cloudipam.local", "password": ADMIN_PW})
kinds = [p["kind"] for p in expect(Client(), "sign-in options", "GET", "/v1/auth/providers")["items"]]

if PHASE == "off":
    check("no demo is offered", "demo" not in kinds, kinds)
    expect(Client(), "no demo sign-in", "POST", "/v1/auth/demo", status=404, code="NOT_FOUND")
    expect(Client(open(TOKEN_FILE).read()), "a visitor's token from before is dead", "GET", "/v1/orgs", status=401)
    users = expect(admin, "users", "GET", "/v1/iam/users")["items"]
    check("the demo account is disabled", [u["disabled"] for u in users if u["email"] == DEMO] == [True], users)
    finish()

check("the demo is offered", "demo" in kinds, kinds)
org = expect(admin, "admin creates an org", "POST", "/v1/orgs", {"name": "demo.acme", "hyperscaler": "aws"}, 201)

# ── sign-in without a password, which nobody can block
for _ in range(20):
    Client().call("POST", "/v1/auth/login", {"email": DEMO, "password": "wrong-password-1"})
one, two = Client(), Client()
me = expect(one, "a visitor signs in after 20 wrong passwords", "POST", "/v1/auth/demo")
check("  as the demo", me["demo"] is True and me["user"]["email"] == DEMO, me)
expect(two, "a second visitor signs in", "POST", "/v1/auth/demo")
check("  /v1/auth/me says demo", expect(one, "me", "GET", "/v1/auth/me")["demo"] is True)
check("  an admin is not", expect(admin, "me (admin)", "GET", "/v1/auth/me")["demo"] is False)

# ── reads work, admin data stays closed
check("the visitor sees the networks", [o["name"] for o in expect(one, "orgs", "GET", "/v1/orgs")["items"]] == ["demo.acme"])
expect(one, "validate a range", "POST", "/v1/validate/cidr", {"parent": {"kind": "org", "id": org["id"]}, "cidr": "10.0.0.0/16"})
expect(one, "the user list is closed", "GET", "/v1/iam/users", status=403, code="PERMISSION_DENIED")
expect(one, "sign-in providers are closed", "GET", "/v1/iam/identity-providers", status=403, code="PERMISSION_DENIED")

# ── every write of the API is refused, also with more rights than a viewer and with a token
demo_id = me["user"]["id"]
pol = expect(admin, "root policy", "GET", "/v1/iam/policy?resource_kind=root")
expect(admin, "an admin makes the demo account an owner by mistake", "PUT", "/v1/iam/policy", {"resource": {"kind": "root"}, "etag": pol["etag"],
    "bindings": pol["bindings"] + [{"role": "roles/ipam.owner", "members": [{"type": "user", "id": demo_id}]}]})
expect(admin, "  and a super admin", "PATCH", f"/v1/iam/users/{demo_id}", {"is_super_admin": True})
tok = expect(one, "a visitor creates a token for a year", "POST", "/v1/iam/tokens", {"name": "try", "expires_in_days": 365}, 201)
left = datetime.datetime.fromisoformat(tok["expires_at"].replace("Z", "+00:00")) - datetime.datetime.now(datetime.timezone.utc)
check("  it lives a day at most", left <= datetime.timedelta(days=1), left)
via_token = Client(tok["token"])
ALLOWED = {("post", "/v1/auth/demo"), ("post", "/v1/auth/login"), ("post", "/v1/auth/login/mfa"), ("post", "/v1/auth/logout"),
           ("post", "/v1/iam/test-permissions"), ("post", "/v1/validate/cidr"), ("post", "/v1/iam/tokens"), ("delete", "/v1/iam/tokens/{tokenId}")}
s, spec = Client().call("GET", "/openapi.json")
writes = [(m, p) for p, ops in spec["paths"].items() for m in ops if m in ("post", "put", "patch", "delete") and (m, p) not in ALLOWED]
for name, c in (("session", one), ("token", via_token)):
    open_ = [(m, p) for m, p in writes
             if (lambda r: r[0] != 403 or r[1]["code"] != "DEMO_RESTRICTED")(c.call(m.upper(), re.sub(r"\{\w+\}", org["id"], p), {}))]
    check(f"all {len(writes)} other writes are refused ({name})", len(writes) > 30 and not open_, open_)
expect(one, "not even as a super admin", "GET", "/v1/iam/users", status=200)  # the owner binding grants the directory, a read
expect(one, "  settings of the platform stay closed", "GET", "/v1/iam/identity-providers", status=403)
expect(admin, "take super admin back", "PATCH", f"/v1/iam/users/{demo_id}", {"is_super_admin": False})
expect(admin, "other accounts can still write", "PATCH", f"/v1/orgs/{org['id']}", {"description": "changed"})

# ── visitors do not see each other's tokens
check("the visitor lists their token", [t["id"] for t in expect(one, "tokens", "GET", "/v1/iam/tokens")["items"]] == [tok["id"]])
check("  the token lists itself", [t["id"] for t in expect(via_token, "tokens by token", "GET", "/v1/iam/tokens")["items"]] == [tok["id"]])
check("  another visitor sees none", expect(two, "tokens of the other", "GET", "/v1/iam/tokens")["items"] == [])
expect(two, "  and cannot revoke it", "DELETE", f"/v1/iam/tokens/{tok['id']}", status=404, code="NOT_FOUND")
expect(via_token, "a token cannot create tokens", "POST", "/v1/iam/tokens", {"name": "more"}, 403, "PERMISSION_DENIED")

p = subprocess.run([CLI, "list", "org"], capture_output=True, text=True, env={**os.environ, "IPAM_URL": BASE, "IPAM_TOKEN": tok["token"]})
check("ipamctl works with the token", p.returncode == 0 and "demo.acme" in p.stdout, (p.stdout, p.stderr))

events = expect(admin, "sign-in events", "GET", "/v1/audit?action=sign_in&limit=20")["items"]
details = [admin.call("GET", f"/v1/audit/{e['id']}")[1]["after"] for e in events]
check("demo sign-ins are audited without an address", any(d["method"] == "demo" for d in details)
      and all("ip" not in d for d in details if d["method"] == "demo"), details)

own = expect(two, "a visitor creates and revokes their own token", "POST", "/v1/iam/tokens", {"name": "mine"}, 201)
expect(two, "  revoke", "DELETE", f"/v1/iam/tokens/{own['id']}", status=204)
expect(two, "a visitor can switch to a real account", "POST", "/v1/auth/login", {"email": "admin@cloudipam.local", "password": ADMIN_PW})
expect(one, "a visitor signs out", "POST", "/v1/auth/logout", status=204)
expect(via_token, "  the token lives on until it expires", "GET", "/v1/orgs")
open(TOKEN_FILE, "w").write(tok["token"])

# ── the limit counts per address, not per account
codes = [Client().call("POST", "/v1/auth/demo")[0] for _ in range(60)]
check("60 sign-ins in ten minutes per address, then 429", codes[-1] == 429 and codes[0] == 200, codes)
finish()
