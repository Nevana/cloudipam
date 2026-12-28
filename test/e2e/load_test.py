#!/usr/bin/env python3
"""Times the main calls on the estate of load.sql (1,000 blocks, 10,000 stages,
50,000 subnetworks) and fails when one is slower or larger than its limit. The
limits are about ten times what a small machine needs, so they catch a call that
grows with the wrong thing, not a slow runner.

    python3 test/e2e/load_test.py http://localhost:8080 "$ADMIN_PASSWORD"
"""
import json
import sys
import time
import urllib.error
import urllib.request

BASE, PASSWORD = sys.argv[1].rstrip("/"), sys.argv[2]
cookie, failed = "", 0


def call(method, path, body=None):
    data = json.dumps(body).encode() if body is not None else None
    kind = "application/merge-patch+json" if method == "PATCH" else "application/json"
    req = urllib.request.Request(BASE + path, data=data, method=method, headers={"Content-Type": kind, "Cookie": cookie})
    try:
        with urllib.request.urlopen(req, timeout=120) as r:
            return r.status, r.read(), r.headers
    except urllib.error.HTTPError as e:
        return e.code, e.read(), e.headers


def check(label, ok, extra=""):
    global failed
    failed += not ok
    print(f"{'PASS' if ok else 'FAIL'} {label}{'' if ok else f'  {extra}'}")


def measure(label, max_ms, max_kb, method, path, body=None, want=200, runs=3):
    """body may be a function of the run. The fastest run counts: the others may have waited for the machine."""
    best = float("inf")
    for i in range(runs):
        start = time.monotonic()
        status, raw, _ = call(method, path, body(i) if callable(body) else body)
        best = min(best, (time.monotonic() - start) * 1000)
        if status != want:
            check(label, False, f"got {status} {raw[:300]!r}")
            return None
    kb = len(raw) / 1024
    check(f"{label:42s} {best:8.0f} ms (limit {max_ms:6d})  {kb:8.0f} KB (limit {max_kb:6d})", best <= max_ms and kb <= max_kb, "over the limit")
    return json.loads(raw)


status, _, headers = call("POST", "/v1/auth/login", {"email": "admin@cloudipam.local", "password": PASSWORD})
check("sign in", status == 200, status)
cookie = headers["Set-Cookie"].split(";")[0]

# The evaluation that sees the estate: alerts, status and the dashboard read its result.
call("PATCH", "/v1/settings", {"alert_eval_interval_seconds": 10})
alerts = []
for _ in range(120):
    alerts = json.loads(call("GET", "/v1/alerts")[1])
    if len({a["labels"]["alertname"] for a in alerts} & {"IpamCrossOrgOverlap", "IpamSecondaryRangeOverlap"}) == 2:
        break
    time.sleep(1)
names = [a["labels"]["alertname"] for a in alerts]
check("one alert per range shared by 20 orgs", names.count("IpamCrossOrgOverlap") == 50, names.count("IpamCrossOrgOverlap"))
check("one alert per block with a shared pod range", names.count("IpamSecondaryRangeOverlap") == 1000, names.count("IpamSecondaryRangeOverlap"))
metrics = call("GET", "/metrics")[1].decode()
took = {k: float(next(line.split()[-1] for line in metrics.splitlines() if line.startswith(f"ipam_alert_eval_duration_seconds_{k}"))) for k in ("sum", "count")}
mean = took["sum"] / took["count"]
check(f"{'alert evaluation':42s} {mean * 1000:8.0f} ms (limit {20000:6d})", mean <= 20, "over the limit")

org = measure("list orgs", 5000, 200, "GET", "/v1/orgs?limit=100")["items"][0]
block = measure("list the blocks of an org", 3000, 200, "GET", f"/v1/orgs/{org['id']}/blocks?limit=100")["items"][0]
stage = measure("list the stages of a block", 2000, 100, "GET", f"/v1/blocks/{block['id']}/stages")["items"][0]
measure("tree, orgs and blocks", 5000, 3000, "GET", "/v1/tree?depth=2")
measure("tree, one block", 2000, 200, "GET", f"/v1/tree?parent=block:{block['id']}")
measure("tree, everything", 20000, 60000, "GET", "/v1/tree", runs=2)
measure("status", 3000, 1000, "GET", "/v1/status")
measure("alerts, first page", 3000, 1000, "GET", "/v1/alerts?limit=50")
measure("alerts, all", 5000, 10000, "GET", "/v1/alerts")
hits = measure("lookup of an address", 1000, 50, "GET", "/v1/lookup?q=10.7.16.9")
check("  found in every org", hits and len(hits["matches"]) == 20, hits)
measure("search by name", 3000, 200, "GET", "/v1/search?q=n3")
measure("next-available in a block", 1000, 10, "GET", f"/v1/blocks/{block['id']}/next-available?prefix_length=20&count=3")
subnetworks = f"/v1/stages/{stage['id']}/subnetworks"
for mode in ("warn", "reject"):
    call("PATCH", "/v1/settings", {"secondary_range_overlap": mode, "reuse_delay_days": 30})
    measure(f"allocate a subnetwork ({mode})", 1000, 10, "POST", subnetworks,
            lambda i, mode=mode: {"name": f"new-{mode}-{i}", "subnet_type": "internal", "prefix_length": 28}, want=201, runs=5)
measure("dry run of a CIDR", 1000, 10, "POST", "/v1/validate/cidr", {"parent": {"kind": "stage", "id": stage["id"]}, "cidr": "10.0.15.0/24"})
measure("activity, first page", 3000, 500, "GET", "/v1/audit?limit=100")
dump = measure("export, everything", 60000, 60000, "GET", "/v1/export?format=json", runs=1)
check("  with every org", dump and len(dump["orgs"]) == 20)

print(f"\n{failed} failed")
sys.exit(1 if failed else 0)
