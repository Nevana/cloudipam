"""End-to-end test for webhook notifications. Needs an empty database and an
ipamd started with IPAM_WEBHOOK_E2E_*_URL pointing at a stub on 127.0.0.1:<port>:

    python3 test/e2e/webhook_test.py http://127.0.0.1:18080 <admin password> <stub port> <smtp port>

A stub on that port records every delivery; /fail always answers 500. A mailbox
on the SMTP port takes the mails (IPAM_SMTP_HOST=127.0.0.1, IPAM_SMTP_TLS=none).
"""
import hashlib, hmac, http.cookiejar, http.server, json, sys, threading, time, urllib.error, urllib.request

from smtp_stub import Mailbox

BASE, ADMIN_PW, STUB_PORT, SMTP_PORT = sys.argv[1], sys.argv[2], int(sys.argv[3]), int(sys.argv[4])
ADMIN = "admin@cloudipam.local"
SECRET = "whsec-e2e"  # IPAM_WEBHOOK_E2E_SECRET
passed = failed = 0


class Stub(http.server.BaseHTTPRequestHandler):
    lock = threading.Lock()
    got = []  # (path, headers, raw body)

    def do_POST(self):
        raw = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        with Stub.lock:
            Stub.got.append((self.path, {k.lower(): v for k, v in self.headers.items()}, raw))
        self.send_response(500 if self.path == "/fail" else 200)
        self.send_header("Content-Length", "2")
        self.end_headers()
        self.wfile.write(b"ok")

    def log_message(self, *args):
        pass


def received(path):
    with Stub.lock:
        return [(h, raw) for p, h, raw in Stub.got if p == path]


def events(path):
    return [json.loads(raw) for _, raw in received(path)]


class Client:
    def __init__(self):
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def call(self, method, path, body=None, headers=None):
        req = urllib.request.Request(BASE + path, data=json.dumps(body).encode() if body is not None else None, method=method)
        req.add_header("Content-Type", "application/json")
        for k, v in (headers or {}).items():
            req.add_header(k, v)
        try:
            r = self.opener.open(req)
            status, data = r.status, r.read()
        except urllib.error.HTTPError as e:
            status, data = e.code, e.read()
        return status, json.loads(data) if data else None


def check(label, cond, extra=""):
    global passed, failed
    if cond:
        passed += 1
        print(f"PASS {label}")
    else:
        failed += 1
        print(f"FAIL {label} {extra}")


def expect(c, label, method, path, body=None, status=200, code=None, headers=None):
    s, b = c.call(method, path, body, headers)
    ok = s == status and (code is None or (isinstance(b, dict) and b.get("code") == code))
    check(f"{label:58s} {status}{' ' + code if code else ''}", ok, f"got {s} {json.dumps(b)[:300]}")
    return b


def wait(cond, seconds=40):
    deadline = time.time() + seconds
    while time.time() < deadline:
        if cond():
            return True
        time.sleep(0.2)
    return False


def patch_settings(c, label, body, status=200, code=None):
    cur = c.call("GET", "/v1/settings")[1]
    return expect(c, label, "PATCH", "/v1/settings", body, status, code, {"If-Match": f'"{cur["revision"]}"'})


def plain(ts):
    """Targets as the input schema takes them: without the read-only status."""
    return [{k: v for k, v in w.items() if k != "status"} for w in ts.values()]


def targets(c):
    return {w["name"]: w for w in c.call("GET", "/v1/settings")[1]["webhooks"]}


box = Mailbox(SMTP_PORT)
srv = http.server.ThreadingHTTPServer(("127.0.0.1", STUB_PORT), Stub)
threading.Thread(target=srv.serve_forever, daemon=True).start()

admin = Client()
s, b = admin.call("POST", "/v1/auth/login", {"email": ADMIN, "password": ADMIN_PW})
check("login admin", s == 200, b)
expect(admin, "create a plain user", "POST", "/v1/iam/users", {"email": "carol@acme.test", "password": "carol-password-1"}, 201)
carol = Client()
carol.call("POST", "/v1/auth/login", {"email": "carol@acme.test", "password": "carol-password-1"})
expect(carol, "webhooks are for super admins only", "PATCH", "/v1/settings", {"webhooks": []}, 403, "PERMISSION_DENIED")
expect(carol, "webhook test is for super admins only", "POST", "/v1/settings/integrations/webhook:json/test", status=403, code="PERMISSION_DENIED")

# ── validation
check("none by default", targets(admin) == {})
ok = {"name": "slack", "kind": "slack", "url_env": "IPAM_WEBHOOK_E2E_SLACK_URL", "enabled": True}
patch_settings(admin, "variable must carry the prefix", {"webhooks": [{**ok, "url_env": "IPAM_DATABASE_URL"}]}, 422, "VALIDATION_FAILED")
patch_settings(admin, "json needs a signing secret", {"webhooks": [{**ok, "kind": "json"}]}, 422, "VALIDATION_FAILED")
patch_settings(admin, "unknown event", {"webhooks": [{**ok, "events": ["node.moved"]}]}, 422, "VALIDATION_FAILED")
patch_settings(admin, "duplicate name", {"webhooks": [ok, ok]}, 422, "VALIDATION_FAILED")
patch_settings(admin, "webhooks cannot be null", {"webhooks": None}, 422, "VALIDATION_FAILED")

# ── private targets are refused until allowed
patch_settings(admin, "add a slack target", {"webhooks": [ok]})
b = expect(admin, "test a loopback target", "POST", "/v1/settings/integrations/webhook:slack/test")
check("  refused as private", b["ok"] is False and "webhook_allow_private_targets" in b["message"], b)
check("  nothing was sent", received("/slack") == [])
patch_settings(admin, "allow private targets", {"webhook_allow_private_targets": True})
b = expect(admin, "test again", "POST", "/v1/settings/integrations/webhook:slack/test")
check("  delivered", b["ok"] is True and "200" in b["message"], b)
msg = events("/slack")[0]
check("  slack payload", "cloudipam webhook test" in msg["text"] and msg["blocks"][0]["type"] == "section", msg)

# ── email targets
team = {"name": "team", "kind": "email", "recipients": ["ops@acme.test", "refused@acme.test"],
        "events": ["alert.firing", "alert.resolved", "overlap.detected"], "enabled": True}
patch_settings(admin, "email needs recipients", {"webhooks": [{**team, "recipients": []}]}, 422, "VALIDATION_FAILED")
patch_settings(admin, "a recipient cannot add a header", {"webhooks": [{**team, "recipients": ["a@acme.test\r\nBcc: b@acme.test"]}]}, 422, "VALIDATION_FAILED")
patch_settings(admin, "email takes no URL variable", {"webhooks": [{**team, "url_env": "IPAM_WEBHOOK_E2E_SLACK_URL"}]}, 422, "VALIDATION_FAILED")
patch_settings(admin, "only email has a digest", {"webhooks": [{**ok, "digest": True}]}, 422, "VALIDATION_FAILED")
patch_settings(admin, "add an email target", {"webhooks": [ok, team]})
check("  it needs no variable of its own", targets(admin)["team"]["status"]["url_configured"] is True, targets(admin)["team"])
b = expect(admin, "test it", "POST", "/v1/settings/integrations/webhook:team/test")
check("  sent, and names the refused address", b["ok"] is True and "except for refused@acme.test" in b["message"], b)
check("  the mail arrived", [s for s, _ in box.to("ops@acme.test")] == ["[cloudipam] cloudipam webhook test"], box.mails)

# ── every kind, with filters
patch_settings(admin, "log_export_interval_seconds", {"log_export_interval_seconds": 1})
patch_settings(admin, "add every kind", {"webhooks": [
    ok,
    {"name": "teams", "kind": "teams", "url_env": "IPAM_WEBHOOK_E2E_TEAMS_URL", "events": ["node.deleted"], "enabled": True},
    {"name": "json", "kind": "json", "url_env": "IPAM_WEBHOOK_E2E_JSON_URL", "secret_env": "IPAM_WEBHOOK_E2E_SECRET",
     "events": ["node.created", "node.deleted", "alert.firing", "alert.resolved", "overlap.detected"], "enabled": True},
    {"name": "broken", "kind": "slack", "url_env": "IPAM_WEBHOOK_E2E_BAD_URL", "enabled": True},
    team,
    {**team, "name": "digest", "recipients": ["digest@acme.test"], "digest": True},
]})
t = targets(admin)
check("targets listed by name", sorted(t) == ["broken", "digest", "json", "slack", "team", "teams"], list(t))
check("  status shows the variables are set", t["json"]["status"]["url_configured"] and t["json"]["status"]["secret_configured"], t["json"])
text = json.dumps(admin.call("GET", "/v1/settings")[1])
check("  no URL or secret in the response", "127.0.0.1" not in text and SECRET not in text, text[:300])
b = expect(admin, "test the json target", "POST", "/v1/settings/integrations/webhook:json/test")
check("  delivered", b["ok"] is True, b)
patch_settings(admin, "a target with an unset variable", {"webhooks": [*plain(targets(admin)),
    {"name": "unset", "kind": "slack", "url_env": "IPAM_WEBHOOK_E2E_UNSET", "enabled": False}]})
b = expect(admin, "test it", "POST", "/v1/settings/integrations/webhook:unset/test")
check("  names the missing variable", b["ok"] is False and "IPAM_WEBHOOK_E2E_UNSET" in b["message"], b)
patch_settings(admin, "drop it again", {"webhooks": [w for w in plain(targets(admin)) if w["name"] != "unset"]})

org = expect(admin, "create org", "POST", "/v1/orgs", {"name": "hooks.acme", "hyperscaler": "aws"}, 201)
blk = expect(admin, "create block", "POST", f"/v1/orgs/{org['id']}/blocks", {"name": "core", "cidr": "10.0.0.0/24"}, 201)
stage = expect(admin, "create stage", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "prod", "prefix_length": 25}, 201)
check("json target got the three creations", wait(lambda: len([e for e in events("/json") if e["type"] == "node.created"]) == 3),
      [e["type"] for e in events("/json")])
created = [e for e in events("/json") if e["type"] == "node.created"]
check("  in order, with resource and path", [e["resource"]["kind"] for e in created] == ["org", "block", "stage"]
      and created[1]["resource"]["cidr"] == "10.0.0.0/24" and created[1]["resource"]["path"][0]["id"] == org["id"]
      and created[1]["actor"] == ADMIN and created[1]["id"].startswith("evt_"), created[1])
check("  teams (node.deleted only) got none yet", received("/teams") == [])

hdrs, raw = received("/json")[-1]
want = "sha256=" + hmac.new(SECRET.encode(), hdrs["x-ipam-timestamp"].encode() + b"." + raw, hashlib.sha256).hexdigest()
check("json signature verifies with the documented algorithm", hdrs["x-ipam-signature"] == want, hdrs)
check("  timestamp is recent", abs(time.time() - int(hdrs["x-ipam-timestamp"])) < 60, hdrs)

expect(admin, "delete the stage", "DELETE", f"/v1/stages/{stage['id']}", status=204)
check("teams got the deletion as an adaptive card", wait(lambda: len(received("/teams")) == 1), received("/teams"))
card = events("/teams")[0]
check("  card text names the stage", card["attachments"][0]["content"]["type"] == "AdaptiveCard"
      and "deleted" in json.dumps(card) and "10.0.0.0/25" in json.dumps(card), card)
check("json got node.deleted", wait(lambda: any(e["type"] == "node.deleted" for e in events("/json"))))
ids = [e["id"] for e in events("/json") if e["type"] != "test"]
check("each event arrived exactly once", len(ids) == len(set(ids)), ids)
check("slack (all events) saw the creations too", wait(lambda: sum("created" in e.get("text", "") for e in events("/slack")) >= 3))

# ── a failing target does not hold back the others, and shows its error
check("broken target reports its failures", wait(lambda: targets(admin)["broken"]["status"]["consecutive_failures"] >= 1), targets(admin)["broken"])
check("  with the reason, without the URL", "HTTP 500" in (targets(admin)["broken"]["status"]["last_error"] or "")
      and "127.0.0.1" not in json.dumps(targets(admin)["broken"]), targets(admin)["broken"])
expect(admin, "create another block while broken fails", "POST", f"/v1/orgs/{org['id']}/blocks", {"name": "edge", "cidr": "10.1.0.0/24"}, 201)
check("  the json target still gets it", wait(lambda: len([e for e in events("/json") if e["type"] == "node.created"]) == 4))

# ── alerts: firing, resolved and overlaps are events
patch_settings(admin, "fast evaluation, low threshold", {"alert_eval_interval_seconds": 10, "utilization_warning_threshold": 0.4, "utilization_critical_threshold": 0.99})
stage = expect(admin, "carve half of the block", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "dev", "prefix_length": 25}, 201)
check("alert.firing is delivered once", wait(lambda: any(e["type"] == "alert.firing" for e in events("/json")), 90), [e["type"] for e in events("/json")])
fire = next(e for e in events("/json") if e["type"] == "alert.firing")
check("  carries the alert labels", fire["alert"]["labels"]["alertname"] == "IpamCapacityWarning" and fire["alert"]["annotations"]["summary"], fire)
other = expect(admin, "second org", "POST", "/v1/orgs", {"name": "other.acme", "hyperscaler": "aws"}, 201)
expect(admin, "overlapping block in the other org", "POST", f"/v1/orgs/{other['id']}/blocks", {"name": "clash", "cidr": "10.0.0.0/24"}, 201)
check("overlap.detected is delivered", wait(lambda: any(e["type"] == "overlap.detected" for e in events("/json")), 40), [e["type"] for e in events("/json")])
expect(admin, "free the stage", "DELETE", f"/v1/stages/{stage['id']}", status=204)
check("alert.resolved is delivered", wait(lambda: any(e["type"] == "alert.resolved" for e in events("/json")), 40), [e["type"] for e in events("/json")])
time.sleep(12)
check("firing was sent once per alert, not per evaluation", len([e for e in events("/json") if e["type"] == "alert.firing"]) == 1,
      [e["type"] for e in events("/json")])

mails = [s for s, _ in box.to("ops@acme.test")][1:]
check("the email target got the same alerts, once each, and nothing else", len(mails) == 3 and "Resolved: " in mails[-1]
      and any("overlap" in m.lower() for m in mails), mails)
check("  with the server's address in the text", BASE in box.to("ops@acme.test")[-1][1], box.to("ops@acme.test")[-1])

# ── a digest holds everything of one evaluation; an import is one transaction, so no evaluation sees half of it
before = len(box.to("digest@acme.test"))
s, b = admin.call("POST", "/v1/import", {"version": 1, "orgs": [
    {"name": n, "hyperscaler": "aws", "blocks": [{"name": f"net{i}", "cidr": f"10.{i}.0.0/16"} for i in (50, 51, 52)]} for n in ("one.acme", "two.acme")]})
check("import three ranges into two orgs", s == 200 and b["applied"], b)
check("the digest target gets one mail", wait(lambda: len(box.to("digest@acme.test")) == before + 1, 30), box.to("digest@acme.test")[before:])
subject, text = box.to("digest@acme.test")[-1]
check("  about all three", subject == "[cloudipam] 3 events: 3 overlap.detected" and all(f"10.{i}.0.0/16" in text for i in (50, 51, 52)), (subject, text))

# ── audit and metrics
b = expect(admin, "settings changes are in the audit log", "GET", "/v1/audit?kind=webhook")
check("  as webhook events", len(b["items"]) >= 1 and all(i["resource"]["kind"] == "webhook" for i in b["items"]), b)
b = expect(admin, "alert transitions are in the audit log", "GET", "/v1/audit?kind=alert")
check("  as alert events", {i["action"] for i in b["items"]} >= {"alert_firing", "alert_resolved"}, b)
req = urllib.request.Request(BASE + "/metrics")
text = urllib.request.urlopen(req).read().decode()
check("ipam_webhook_deliveries_total is exported", 'ipam_webhook_deliveries_total{result="ok",target="json"}' in text
      and 'ipam_webhook_deliveries_total{result="error",target="broken"}' in text, [l for l in text.splitlines() if "webhook" in l][:5])

# ── deleting a target
patch_settings(admin, "delete all targets", {"webhooks": []})
check("none left", targets(admin) == {})
n = len(received("/json"))
expect(admin, "change after deleting", "POST", f"/v1/orgs/{org['id']}/blocks", {"name": "late", "cidr": "10.2.0.0/24"}, 201)
time.sleep(3)
check("nothing is delivered any more", len(received("/json")) == n)

srv.shutdown()
print(f"\n{passed} passed, {failed} failed")
sys.exit(1 if failed else 0)
