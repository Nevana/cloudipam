"""End-to-end test of every integration against the real services from
docker-compose.integrations.yml. Needs an empty database and an ipamd started
with IPAM_LOG_EXPORT_E2E_REAL_SPLUNK_TOKEN=11111111-1111-1111-1111-111111111111.

    python3 test/e2e/integrations_test.py http://127.0.0.1:18080 <admin password>

Service addresses come from E2E_ELASTIC_URL, E2E_SPLUNK_HEC_URL,
E2E_SPLUNK_MGMT_URL, E2E_SPLUNK_PASSWORD and E2E_ALERTMANAGER_URL.
"""
import base64, http.cookiejar, json, os, ssl, sys, time, urllib.error, urllib.parse, urllib.request

BASE, ADMIN_PW = sys.argv[1], sys.argv[2]
ES = os.environ["E2E_ELASTIC_URL"]
HEC = os.environ["E2E_SPLUNK_HEC_URL"]
MGMT = os.environ["E2E_SPLUNK_MGMT_URL"]
SPLUNK_PW = os.environ["E2E_SPLUNK_PASSWORD"]
AM = os.environ["E2E_ALERTMANAGER_URL"]
passed = failed = 0
insecure = ssl.create_default_context()
insecure.check_hostname, insecure.verify_mode = False, ssl.CERT_NONE  # Splunk's management port is self-signed


def check(label, cond, extra=""):
    global passed, failed
    if cond:
        passed += 1
        print(f"PASS {label}")
    else:
        failed += 1
        print(f"FAIL {label} {extra}")


def fetch(method, url, body=None, headers=None, opener=urllib.request.urlopen):
    req = urllib.request.Request(url, data=body, method=method, headers=headers or {})
    try:
        r = opener(req, context=insecure) if opener is urllib.request.urlopen else opener(req)
        with r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()
    except (urllib.error.URLError, ConnectionError, TimeoutError):
        return 0, b""


def wait(cond, seconds, label):
    deadline = time.time() + seconds
    while time.time() < deadline:
        try:
            if cond():
                return True
        except (ValueError, KeyError):
            pass
        time.sleep(2)
    return False


ipam = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))


def api(method, path, body=None, rev=None):
    h = {"Content-Type": "application/json"}
    if rev is not None:
        h["If-Match"] = f'"{rev}"'
    s, b = fetch(method, BASE + path, json.dumps(body).encode() if body is not None else None, h, ipam.open)
    return s, json.loads(b) if b else None


def patch(body):
    return api("PATCH", "/v1/settings", body, api("GET", "/v1/settings")[1]["revision"])


def sinks():
    return {x["sink"]: x for x in api("GET", "/v1/settings/log-export")[1]["sinks"]}


def splunk_count():
    q = urllib.parse.urlencode({"search": "search index=main sourcetype=cloud-ipam:audit | stats count", "output_mode": "json"})
    auth = "Basic " + base64.b64encode(f"admin:{SPLUNK_PW}".encode()).decode()
    s, b = fetch("POST", f"{MGMT}/services/search/jobs/export", q.encode(), {"Authorization": auth})
    rows = [json.loads(l) for l in b.decode().splitlines() if l.startswith("{")]
    return int(next(r["result"]["count"] for r in rows if "result" in r)) if s == 200 else 0


# ── the services are up (Splunk is slow to start)
check("elasticsearch is up", wait(lambda: fetch("GET", ES + "/_cluster/health")[0] == 200, 180, "es"))
check("splunk HEC is up", wait(lambda: fetch("GET", HEC + "/services/collector/health")[0] == 200, 420, "splunk"))
check("alertmanager is up", wait(lambda: fetch("GET", AM + "/-/ready")[0] == 200, 60, "am"))

s, b = api("POST", "/v1/auth/login", {"email": "admin@cloud-ipam.local", "password": ADMIN_PW})
check("login admin", s == 200, b)

# ── connect all three, as the Integrations page does
s, b = patch({
    "elastic_url": ES, "elastic_index": "cloud-ipam-audit",
    "splunk_hec_url": HEC, "splunk_token_env": "IPAM_LOG_EXPORT_E2E_REAL_SPLUNK_TOKEN", "splunk_sourcetype": "cloud-ipam:audit",
    "alertmanager_url": AM, "alert_eval_interval_seconds": 10,
    "log_export_interval_seconds": 1, "log_export_batch_size": 50,
})
check("configure all integrations", s == 200, b)

org = api("POST", "/v1/orgs", {"name": "it.acme", "hyperscaler": "aws"})[1]
other = api("POST", "/v1/orgs", {"name": "it.other", "hyperscaler": "aws"})[1]
for i in range(5):
    api("POST", f"/v1/orgs/{org['id']}/blocks", {"name": f"b{i}", "cidr": f"10.{i}.0.0/16"})
# The settings row has a boolean id, node rows a string id; an org update after
# a settings change used to be rejected by Elastic's mapping and stall the sink.
api("PATCH", f"/v1/orgs/{org['id']}", {"description": "after the settings change"})
# Two orgs on one range raise IpamCrossOrgOverlap, which the evaluator pushes.
api("POST", f"/v1/orgs/{other['id']}/blocks", {"name": "wide", "cidr": "10.0.0.0/8"})
last = api("GET", "/v1/audit?limit=1")[1]["items"][0]["id"]

# ── connection tests against the real services
for n in ("elastic", "splunk", "alertmanager"):
    s, b = api("POST", f"/v1/settings/integrations/{n}/test")
    check(f"test {n} connects", s == 200 and b["ok"], b)

# ── Elastic
check("elastic caught up", wait(lambda: sinks()["elastic"]["exported_through_id"] >= last, 60, "es"), sinks()["elastic"])
fetch("POST", ES + "/cloud-ipam-audit/_refresh")
total = sinks()["elastic"]["exported_total"]
s, b = fetch("GET", ES + "/cloud-ipam-audit/_count")
check("elastic holds every exported event", s == 200 and json.loads(b)["count"] == total, b)
s, b = fetch("GET", f"{ES}/cloud-ipam-audit/_doc/{last}")
doc = json.loads(b).get("_source", {}) if s == 200 else {}
check("elastic document is the audit event", doc.get("service") == "cloud-ipam", b[:300])
check("elastic status is healthy", sinks()["elastic"]["last_error"] is None, sinks()["elastic"])

# ── Splunk
check("splunk caught up", wait(lambda: sinks()["splunk"]["exported_through_id"] >= last, 60, "splunk"), sinks()["splunk"])
total = sinks()["splunk"]["exported_total"]
check("splunk indexed every exported event", wait(lambda: splunk_count() >= total, 120, "splunk"), f"{splunk_count()} of {total}")
check("splunk status is healthy", sinks()["splunk"]["last_error"] is None, sinks()["splunk"])

# ── Alertmanager
def am_names():
    s, b = fetch("GET", AM + "/api/v2/alerts")
    return {a["labels"]["alertname"] for a in json.loads(b)} if s == 200 else set()


check("alertmanager received the overlap alert", wait(lambda: "IpamCrossOrgOverlap" in am_names(), 90, "am"), am_names())

s, _ = patch({"splunk_hec_url": "http://127.0.0.1:1", "splunk_token_env": "IPAM_LOG_EXPORT_E2E_REAL_SPLUNK_TOKEN"})
s, b = api("POST", "/v1/settings/integrations/splunk/test")
check("test reports an unreachable service", s == 200 and b["ok"] is False, b)

# A wrong HEC token must be refused (Splunk answers 403), not read as a pass.
s, _ = patch({"splunk_hec_url": HEC, "splunk_token_env": "IPAM_LOG_EXPORT_E2E_WRONG_SPLUNK_TOKEN"})
s, b = api("POST", "/v1/settings/integrations/splunk/test")
check("test refuses a variable that is not set", s == 200 and b["ok"] is False and "not set" in b["message"], b)
s, _ = patch({"splunk_token_env": "IPAM_LOG_EXPORT_E2E_BAD_SPLUNK_TOKEN"})
s, b = api("POST", "/v1/settings/integrations/splunk/test")
check("test refuses a wrong HEC token with 403", s == 200 and b["ok"] is False and "403" in b["message"], b)

# ── turning an integration off stops it
s, b = patch({"elastic_url": None, "elastic_api_key_env": None})
check("elastic can be switched off", s == 200 and not sinks()["elastic"]["enabled"], b)

print(f"\n{passed} passed, {failed} failed")
sys.exit(1 if failed else 0)
