"""End-to-end test for the audit log exporter. Needs an empty database and an
ipamd started with IPAM_LOG_EXPORT_E2E_SPLUNK_TOKEN=e2e-hec-token.

    python3 test/e2e/logexport_test.py http://127.0.0.1:18080 <admin password>

A stub on 127.0.0.1 plays both Elastic (POST /_bulk) and Splunk HEC
(POST /services/collector/event); it can be told to fail with 503.
"""
import http.cookiejar, http.server, json, sys, threading, time, urllib.error, urllib.request

BASE, ADMIN_PW = sys.argv[1], sys.argv[2]
ADMIN = "admin@cloud-ipam.local"
passed = failed = 0


class Stub(http.server.BaseHTTPRequestHandler):
    fail = False
    poison = None  # Elastic answers 400 to a bulk that contains this text
    lock = threading.Lock()
    elastic, splunk, auth = [], [], {}

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0))).decode()
        with Stub.lock:
            Stub.auth[self.path] = self.headers.get("Authorization")
            if Stub.fail:
                self.send_response(503)
                self.end_headers()
                return
            if self.path == "/_bulk" and Stub.poison and Stub.poison in body:
                self.send_response(400)
                self.end_headers()
                self.wfile.write(b'{"error":"mapper_parsing_exception"}')
                return
            if self.path == "/_bulk":
                lines = [json.loads(l) for l in body.splitlines() if l]
                Stub.elastic += [(a["create"]["_id"], d) for a, d in zip(lines[::2], lines[1::2])]
                out = {"errors": False, "items": [{"create": {"status": 201}} for _ in lines[::2]]}
            else:
                dec, i = json.JSONDecoder(), 0
                while i < len(body):
                    ev, i = dec.raw_decode(body, i)
                    Stub.splunk.append(ev)
                    while i < len(body) and body[i].isspace():
                        i += 1
                out = {"text": "Success", "code": 0}
        data = json.dumps(out).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):  # connection tests: Elastic root and Alertmanager status
        self.send_response(200 if not Stub.fail else 503)
        self.send_header("Content-Length", "2")
        self.end_headers()
        self.wfile.write(b"{}")

    def log_message(self, *args):
        pass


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


def wait(cond, seconds=20):
    deadline = time.time() + seconds
    while time.time() < deadline:
        if cond():
            return True
        time.sleep(0.2)
    return False


def sinks(c):
    s, b = c.call("GET", "/v1/settings/log-export")
    if s != 200:
        raise SystemExit(f"log export status: {s} {b}")
    return {x["sink"]: x for x in b["sinks"]}


def patch_settings(c, label, body, status=200, code=None):
    cur = c.call("GET", "/v1/settings")[1]
    return expect(c, label, "PATCH", "/v1/settings", body, status, code, {"If-Match": f'"{cur["revision"]}"'})


srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Stub)
threading.Thread(target=srv.serve_forever, daemon=True).start()
STUB = f"http://127.0.0.1:{srv.server_address[1]}"

anon = Client()
expect(anon, "status needs a session", "GET", "/v1/settings/log-export", status=401)
admin = Client()
s, b = admin.call("POST", "/v1/auth/login", {"email": ADMIN, "password": ADMIN_PW})
check("login admin", s == 200, b)
expect(admin, "status for the super admin", "GET", "/v1/settings/log-export")
expect(admin, "create a plain user", "POST", "/v1/iam/users", {"email": "carol@acme.test", "password": "carol-password-1"}, 201)
carol = Client()
s, b = carol.call("POST", "/v1/auth/login", {"email": "carol@acme.test", "password": "carol-password-1"})
check("login carol", s == 200, b)
expect(carol, "status is for super admins only", "GET", "/v1/settings/log-export", status=403, code="PERMISSION_DENIED")
for n in ("elastic", "splunk", "alertmanager"):
    expect(carol, f"{n} test is for super admins only", "POST", f"/v1/settings/integrations/{n}/test", status=403, code="PERMISSION_DENIED")
expect(anon, "integration test needs a session", "POST", "/v1/settings/integrations/elastic/test", status=401)
expect(admin, "unknown integration", "POST", "/v1/settings/integrations/nope/test", status=404, code="NOT_FOUND")
b = expect(admin, "test with no URL set", "POST", "/v1/settings/integrations/elastic/test")
check("  reports it is off", b["ok"] is False and "no URL" in b["message"], b)
expect(carol, "settings change is for super admins only", "PATCH", "/v1/settings", {"elastic_url": "http://x:9200"}, 403, "PERMISSION_DENIED")

# ── settings and validation
st = admin.call("GET", "/v1/settings")[1]
check("defaults: both sinks off", st["elastic_url"] is None and st["splunk_hec_url"] is None, st)
check("defaults: index, sourcetype, batch, interval",
      (st["elastic_index"], st["splunk_sourcetype"], st["log_export_batch_size"], st["log_export_interval_seconds"])
      == ("cloud-ipam-audit", "cloud-ipam:audit", 500, 10), st)
patch_settings(admin, "token env must carry the prefix", {"elastic_api_key_env": "IPAM_DATABASE_URL"}, 422, "VALIDATION_FAILED")
patch_settings(admin, "HEC URL without token env", {"splunk_hec_url": STUB}, 422, "VALIDATION_FAILED")
patch_settings(admin, "batch size out of range", {"log_export_batch_size": 0}, 422, "VALIDATION_FAILED")
patch_settings(admin, "missing token is reported", {"elastic_url": STUB, "elastic_api_key_env": "IPAM_LOG_EXPORT_E2E_UNSET"})
check("  token_configured is false", not sinks(admin)["elastic"]["token_configured"])
expect(admin, "stale revision", "PATCH", "/v1/settings", {"log_export_batch_size": 10}, 412, headers={"If-Match": '"1"'})
patch_settings(admin, "back off elastic", {"elastic_url": None, "elastic_api_key_env": None})

# ── events reach both sinks
patch_settings(admin, "enable both sinks", {
    "elastic_url": STUB, "elastic_index": "ipam-e2e",
    "splunk_hec_url": STUB, "splunk_token_env": "IPAM_LOG_EXPORT_E2E_SPLUNK_TOKEN", "splunk_index": "ipam",
    "log_export_interval_seconds": 1, "log_export_batch_size": 3,
})
org = expect(admin, "create org", "POST", "/v1/orgs", {"name": "logs.acme", "hyperscaler": "aws"}, 201)
for i in range(4):
    expect(admin, f"create block {i}", "POST", f"/v1/orgs/{org['id']}/blocks", {"name": f"b{i}", "cidr": f"10.{i}.0.0/16"}, 201)
last = admin.call("GET", "/v1/audit?limit=1")[1]["items"][0]["id"]
check("elastic caught up", wait(lambda: sinks(admin)["elastic"]["exported_through_id"] >= last), sinks(admin)["elastic"])
check("splunk caught up", wait(lambda: sinks(admin)["splunk"]["exported_through_id"] >= last), sinks(admin)["splunk"])
with Stub.lock:
    eids = [int(i) for i, _ in Stub.elastic]
    sids = [e["event"]["id"] for e in Stub.splunk]
check("elastic got every event once, in order", eids == sorted(set(eids)) and eids[-1] >= last, eids)
check("splunk got the same events", sids == eids, f"{sids} vs {eids}")
check("documents name the service", all(d["service"] == "cloud-ipam" for _, d in Stub.elastic))
block_doc = next(d for _, d in Stub.elastic if d["resource"]["kind"] == "block" and d["action"] == "create")
check("documents carry resource, path and snapshot", block_doc["path"]["org_id"] == org["id"] and json.loads(block_doc["after"])["name"] == "b0", block_doc)  # Elastic gets snapshots as text
hec = Stub.splunk[-1]
check("HEC events carry index and sourcetype", hec["index"] == "ipam" and hec["sourcetype"] == "cloud-ipam:audit", hec)
check("HEC token from the environment", Stub.auth.get("/services/collector/event") == "Splunk e2e-hec-token", Stub.auth)
check("no Elastic key configured, no Authorization", Stub.auth.get("/_bulk") is None, Stub.auth)
check("status shows success", sinks(admin)["splunk"]["last_success_at"] and sinks(admin)["splunk"]["pending"] == 0)

# ── connection tests
patch_settings(admin, "point alertmanager at the stub", {"alertmanager_url": STUB})
for n in ("elastic", "splunk", "alertmanager"):
    b = expect(admin, f"test {n}", "POST", f"/v1/settings/integrations/{n}/test")
    check(f"  {n} connects", b["ok"] is True, b)
with Stub.lock:
    Stub.fail = True
b = expect(admin, "test while the service fails", "POST", "/v1/settings/integrations/elastic/test")
check("  failure is reported with its reason", b["ok"] is False and "503" in b["message"], b)
with Stub.lock:
    Stub.fail = False
patch_settings(admin, "alertmanager off again", {"alertmanager_url": None})

# ── a failing sink keeps its cursor and catches up afterwards
with Stub.lock:
    Stub.fail = True
before = sinks(admin)["elastic"]["exported_through_id"]
expect(admin, "change while the sinks fail", "PATCH", f"/v1/orgs/{org['id']}", {"description": "during outage"})
check("failure is recorded", wait(lambda: sinks(admin)["elastic"]["last_error"] is not None), sinks(admin)["elastic"])
el = sinks(admin)["elastic"]
check("  cursor did not move", el["exported_through_id"] == before and el["pending"] >= 1, el)
check("  consecutive failures counted", el["consecutive_failures"] >= 1, el)
with Stub.lock:
    Stub.fail = False
    n_before = len(Stub.elastic)
check("elastic recovers after backoff", wait(lambda: sinks(admin)["elastic"]["pending"] == 0, 30), sinks(admin)["elastic"])
el = sinks(admin)["elastic"]
check("  error cleared", el["last_error"] is None and el["consecutive_failures"] == 0, el)
with Stub.lock:
    late = [d for _, d in Stub.elastic[n_before:]]
check("  the missed update arrives", any(d["action"] == "update" and d["resource"]["kind"] == "org" for d in late), late)
upd = next(d for d in late if d["action"] == "update" and d["resource"]["kind"] == "org")
check("  updates list their changes", any(c["field"] == "description" for c in upd["changes"]), upd)

# ── an event the sink refuses for good is skipped, not retried forever
with Stub.lock:
    Stub.poison = "poison-me"
skipped = sinks(admin)["elastic"]["skipped_total"]
expect(admin, "change the sink refuses", "PATCH", f"/v1/orgs/{org['id']}", {"description": "poison-me"})
expect(admin, "change after it", "POST", f"/v1/orgs/{org['id']}/blocks", {"name": "after-poison", "cidr": "10.9.0.0/16"}, 201)
last = admin.call("GET", "/v1/audit?limit=1")[1]["items"][0]["id"]
check("elastic moves past the refused event", wait(lambda: sinks(admin)["elastic"]["exported_through_id"] >= last, 30), sinks(admin)["elastic"])
el = sinks(admin)["elastic"]
check("  one event counted as skipped", el["skipped_total"] == skipped + 1 and el["pending"] == 0, el)
check("  the next event arrived, the refused one did not", any("after-poison" in json.dumps(d) for _, d in Stub.elastic)
      and not any("poison-me" in json.dumps(d) for _, d in Stub.elastic), "elastic documents")
check("  splunk, which accepted it, got both", wait(lambda: sinks(admin)["splunk"]["exported_through_id"] >= last)
      and any("poison-me" in json.dumps(e) for e in Stub.splunk), sinks(admin)["splunk"])
with Stub.lock:
    Stub.poison = None

patch_settings(admin, "turn both sinks off", {"elastic_url": None, "splunk_hec_url": None, "splunk_token_env": None})
check("both sinks report disabled", not any(x["enabled"] for x in sinks(admin).values()))

srv.shutdown()
print(f"\n{passed} passed, {failed} failed")
sys.exit(1 if failed else 0)
