"""End-to-end API test. Needs an empty database; signs in as the bootstrap admin.

    python3 test/e2e/api_test.py http://localhost:8080 <admin password> [admin email]
"""
import json, sys, urllib.request, urllib.error

BASE = sys.argv[1]
ADMIN_PW = sys.argv[2]
ADMIN_EMAIL = sys.argv[3] if len(sys.argv) > 3 else "admin@cloudipam.local"
TOKEN = None
passed = failed = 0


def call(method, path, body=None, headers=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if TOKEN:
        req.add_header("Authorization", "Bearer " + TOKEN)
    for k, v in (headers or {}).items():
        req.add_header(k, v)
    try:
        with urllib.request.urlopen(req) as r:
            raw = r.read()
            hdrs = {k.lower(): v for k, v in r.headers.items()}
            if not raw:
                return r.status, None, hdrs
            try:
                return r.status, json.loads(raw), hdrs
            except ValueError:
                return r.status, raw.decode(), hdrs
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw), {k.lower(): v for k, v in e.headers.items()}
        except Exception:
            return e.code, raw.decode(), {k.lower(): v for k, v in e.headers.items()}


def check(label, cond, extra=""):
    global passed, failed
    if cond:
        passed += 1
        print(f"PASS {label}")
    else:
        failed += 1
        print(f"FAIL {label} {extra}")


def expect(label, method, path, body=None, status=200, code=None, headers=None):
    s, b, h = call(method, path, body, headers)
    ok = s == status and (code is None or (isinstance(b, dict) and b.get("code") == code))
    check(f"{label:52s} {status}{' ' + code if code else ''}", ok, f"got {s} {json.dumps(b)[:300]}")
    return b, h


# ── Sign in as the bootstrap admin and switch to a bearer token
s, me, h = call("POST", "/v1/auth/login", {"email": ADMIN_EMAIL, "password": ADMIN_PW})
check("admin login", s == 200, me)
cookie = h.get("set-cookie", "").split(";")[0]
s, tok, _ = call("POST", "/v1/iam/tokens", {"name": "api-test"}, {"Cookie": cookie})
check("api token", s == 201, tok)
TOKEN = tok["token"]

# ── Catalog defaults
b, _ = expect("list hyperscalers", "GET", "/v1/hyperscalers")
check("seeded 5 hyperscalers", len(b["items"]) == 5, b)
b, _ = expect("list stage types", "GET", "/v1/stage-types")
check("default stage types", [x["slug"] for x in b["items"]] == ["dev", "test", "int", "prod", "shared"], b)

# ── Orgs
org, h = expect("create org", "POST", "/v1/orgs", {"name": "eu.region.acme", "display_name": "ACME EU", "hyperscaler": "gcp", "labels": {"team": "net"}}, 201)
check("Location header", h.get("location") == f"/v1/orgs/{org['id']}", h)
check("ETag header", h.get("etag") == '"1"', h)
org2, _ = expect("create second org (aws)", "POST", "/v1/orgs", {"name": "corp.internal", "hyperscaler": "aws"}, 201)
expect("org bad dns name", "POST", "/v1/orgs", {"name": "Bad_Name", "hyperscaler": "aws"}, 422, "VALIDATION_FAILED")
expect("org unknown hyperscaler", "POST", "/v1/orgs", {"name": "x.y", "hyperscaler": "nope"}, 422, "REFERENCE_INVALID")
expect("org duplicate name", "POST", "/v1/orgs", {"name": "eu.region.acme", "hyperscaler": "aws"}, 409, "DUPLICATE")
expect("org unknown field", "POST", "/v1/orgs", {"name": "a.b", "hyperscaler": "aws", "bogus": 1}, 400, "MALFORMED_REQUEST")
expect("no password reset without a mail server", "POST", "/v1/auth/password-reset", {"email": "a@acme.test"}, 404, "NOT_FOUND")
expect("  nor with a token", "POST", "/v1/auth/password-reset/confirm", {"token": "x", "new_password": "a-new-password-1"}, 404, "NOT_FOUND")
expect("org not found", "GET", "/v1/orgs/00000000-0000-0000-0000-000000000000", status=404, code="NOT_FOUND")
expect("org garbage id → 404", "GET", "/v1/orgs/not-a-uuid", status=404, code="NOT_FOUND")

# ── Blocks
blk, _ = expect("create block", "POST", f"/v1/orgs/{org['id']}/blocks", {"name": "core", "cidr": "10.0.0.0/16"}, 201)
check("block capacity empty", blk["capacity"]["total"] == "65536" and blk["capacity"]["largest_free_prefix"] == 16, blk["capacity"])
b, _ = expect("block host bits", "POST", f"/v1/orgs/{org['id']}/blocks", {"name": "b2", "cidr": "10.1.0.1/16"}, 422, "CIDR_NOT_CANONICAL")
check("  suggests canonical", "10.1.0.0/16" in b.get("detail", ""), b)
expect("block garbage cidr", "POST", f"/v1/orgs/{org['id']}/blocks", {"name": "b2", "cidr": "10.1.0.0/33"}, 400, "CIDR_INVALID")
b, _ = expect("block overlap same org", "POST", f"/v1/orgs/{org['id']}/blocks", {"name": "b2", "cidr": "10.0.128.0/17"}, 409, "CIDR_OVERLAP")
check("  conflict listed", b.get("conflicts", [{}])[0].get("name") == "core" and b["conflicts"][0]["relation"] == "contains", b)
expect("block overlap other org OK", "POST", f"/v1/orgs/{org2['id']}/blocks", {"name": "wide", "cidr": "10.0.0.0/8"}, 201)
check("block capacity has family", blk["capacity"]["family"] == "ipv4", blk["capacity"])

# ── Capacity per address family: IPv4 and IPv6 are never added together
dual, _ = expect("create dual-stack org", "POST", "/v1/orgs", {"name": "dual.stack.test", "hyperscaler": "aws"}, 201)
expect("dual-stack: IPv4 block", "POST", f"/v1/orgs/{dual['id']}/blocks", {"name": "v4", "cidr": "192.168.0.0/24"}, 201)
b6, _ = expect("dual-stack: IPv6 block", "POST", f"/v1/orgs/{dual['id']}/blocks", {"name": "v6", "cidr": "fd10::/64"}, 201)
check("  IPv6 block capacity family", b6["capacity"]["family"] == "ipv6" and b6["capacity"]["total"] == str(2**64), b6["capacity"])
d, _ = expect("get dual-stack org", "GET", f"/v1/orgs/{dual['id']}")
fc = d.get("capacity_by_family") or {}
check("  org has capacity_by_family and no mixed capacity", "capacity" not in d and set(fc) == {"ipv4", "ipv6"}, d)
check("  each family reported on its own", (fc.get("ipv4") or {}).get("total") == "256" and (fc.get("ipv6") or {}).get("total") == str(2**64), fc)
o2, _ = expect("get single-family org", "GET", f"/v1/orgs/{org2['id']}")
check("  other family is null", o2["capacity_by_family"]["ipv4"] is not None and o2["capacity_by_family"]["ipv6"] is None, o2)

# ── Stages
prod, _ = expect("create stage explicit", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "prod", "cidr": "10.0.0.0/18"}, 201)
dev, _ = expect("create stage auto /18", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "dev", "prefix_length": 18}, 201)
check("  auto picked 10.0.64.0/18", dev["cidr"] == "10.0.64.0/18", dev)
expect("stage both cidr+prefix", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "test", "cidr": "10.0.128.0/18", "prefix_length": 18}, 422, "VALIDATION_FAILED")
expect("stage outside block", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "test", "cidr": "10.1.0.0/18"}, 422, "CIDR_NOT_CONTAINED")
expect("stage overlap sibling", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "test", "cidr": "10.0.32.0/19"}, 409, "CIDR_OVERLAP")
prod2, _ = expect("second stage of a type", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "prod", "cidr": "10.0.128.0/20"}, 201)
check("  named after the type with a suffix", prod2["name"] == "prod-2" and prod2["stage_type"] == "prod", prod2)
check("  first stage keeps the type as name", prod["name"] == "prod", prod)
expect("stage duplicate name", "POST", f"/v1/blocks/{blk['id']}/stages", {"name": "prod-2", "stage_type": "dev", "cidr": "10.0.144.0/20"}, 409, "DUPLICATE")
expect("stage bad name", "POST", f"/v1/blocks/{blk['id']}/stages", {"name": "Prod B", "stage_type": "prod", "cidr": "10.0.144.0/20"}, 422, "VALIDATION_FAILED")
ren, _ = expect("rename second stage", "PATCH", f"/v1/stages/{prod2['id']}", {"name": "prod-eu"}, 200, headers={"If-Match": f'"{prod2["revision"]}"'})
check("  renamed, type kept", ren["name"] == "prod-eu" and ren["stage_type"] == "prod", ren)
tree, _ = expect("tree with two prod stages", "GET", "/v1/tree")
names = [s["name"] for o in tree["nodes"] for b in o["children"] for s in b["children"] if s["kind"] == "stage"]
check("  tree names both stages", "prod" in names and "prod-eu" in names, names)
expect("delete second stage", "DELETE", f"/v1/stages/{prod2['id']}", status=204, headers={"If-Match": f'"{ren["revision"]}"'})
long = "l" * 60 + "-xy"  # 63 characters; the cut for "-2" lands on the hyphen
expect("create long stage type", "POST", "/v1/stage-types", {"slug": long, "display_name": "Long"}, 201)
l1, _ = expect("first stage of the long type", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": long, "cidr": "10.0.128.0/24"}, 201)
l2, _ = expect("second stage of the long type", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": long, "cidr": "10.0.129.0/24"}, 201)
check("  suffixed name fits a slug", l2["name"] == "l" * 60 + "-2", l2)
for st in (l1, l2):
    expect("delete long-type stage", "DELETE", f"/v1/stages/{st['id']}", status=204, headers={"If-Match": f'"{st["revision"]}"'})
expect("delete long stage type", "DELETE", f"/v1/stage-types/{long}", status=204)
expect("stage unknown type", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "qa", "cidr": "10.0.128.0/18"}, 422, "REFERENCE_INVALID")
b, _ = expect("next-available in block", "GET", f"/v1/blocks/{blk['id']}/next-available?prefix_length=18&count=3")
check("  candidates", b["candidates"] == ["10.0.128.0/18", "10.0.192.0/18"], b)
expect("next-available too short", "GET", f"/v1/blocks/{blk['id']}/next-available?prefix_length=8", status=422, code="VALIDATION_FAILED")
expect("stage auto exhausted", "POST", f"/v1/blocks/{blk['id']}/stages", {"stage_type": "int", "prefix_length": 16}, 409, "CAPACITY_EXHAUSTED")

# ── Subnetworks
net, _ = expect("create subnetwork", "POST", f"/v1/stages/{prod['id']}/subnetworks", {"name": "k8s-nodes-a", "subnet_type": "internal", "cidr": "10.0.0.0/20", "region": "europe-west3"}, 201)
check("  gcp reserves 4", net["usable_addresses"] == "4092", net)
net2, _ = expect("create subnetwork auto", "POST", f"/v1/stages/{prod['id']}/subnetworks", {"name": "lb", "subnet_type": "inbound", "prefix_length": 24}, 201)
check("  auto picked 10.0.16.0/24", net2["cidr"] == "10.0.16.0/24", net2)
expect("subnet outside stage", "POST", f"/v1/stages/{prod['id']}/subnetworks", {"name": "x", "subnet_type": "inbound", "cidr": "10.0.64.0/24"}, 422, "CIDR_NOT_CONTAINED")
expect("subnet overlap sibling", "POST", f"/v1/stages/{prod['id']}/subnetworks", {"name": "x", "subnet_type": "inbound", "cidr": "10.0.15.0/24"}, 409, "CIDR_OVERLAP")

# ── Secondary ranges
pods, _ = expect("secondary outside subnet OK", "POST", f"/v1/subnetworks/{net['id']}/secondary-ranges", {"name": "pods", "kind": "pods", "cidr": "100.64.0.0/14"}, 201)
expect("secondary services OK", "POST", f"/v1/subnetworks/{net['id']}/secondary-ranges", {"name": "services", "kind": "services", "cidr": "100.68.0.0/20"}, 201)
b, _ = expect("secondary overlap sibling (cross-kind)", "POST", f"/v1/subnetworks/{net['id']}/secondary-ranges", {"name": "svc2", "kind": "services", "cidr": "100.66.0.0/20"}, 409, "CIDR_OVERLAP")
check("  existing pods contains it", b["conflicts"][0]["name"] == "pods" and b["conflicts"][0]["relation"] == "contains", b)
b, _ = expect("secondary overlaps own primary", "POST", f"/v1/subnetworks/{net['id']}/secondary-ranges", {"name": "bad", "kind": "pods", "cidr": "10.0.4.0/24"}, 409, "CIDR_OVERLAP")
check("  conflict is the subnetwork", b["conflicts"][0]["kind"] == "subnetwork", b)
expect("secondary other subnet's primary OK", "POST", f"/v1/subnetworks/{net['id']}/secondary-ranges", {"name": "x", "kind": "pods", "cidr": "10.0.16.0/25"}, 201)
# Secondary ranges against the other networks of the block: warn, then reject
def dry(kind, parent, cidr, ignore=None):
    return call("POST", "/v1/validate/cidr", {"parent": {"kind": kind, "id": parent}, "cidr": cidr, **({"ignore_id": ignore} if ignore else {})})[1]
b = dry("subnetwork", net["id"], "10.0.16.128/25")
check("  the dry run warns and names the subnetwork", b["valid"] and [w["code"] for w in b["warnings"]] == ["CIDR_OVERLAP"] and "core/prod/lb" in [c["name"] for c in b["conflicts"]], b)
expect("secondary_range_overlap: unknown value", "PATCH", "/v1/settings", {"secondary_range_overlap": "maybe"}, 422, "VALIDATION_FAILED")
expect("secondary_range_overlap: reject with an overlap present", "PATCH", "/v1/settings", {"secondary_range_overlap": "reject"})
sec = f"/v1/subnetworks/{net2['id']}/secondary-ranges"
for label, cidr in (("primary of another subnetwork", "10.0.0.0/21"), ("secondary range of another subnetwork", "100.65.0.0/24"), ("wider than it", "100.0.0.0/8")):
    b = dry("subnetwork", net2["id"], cidr)
    check(f"  the dry run refuses: {label}", not b["valid"] and b["warnings"] == [] and b["violations"][0]["code"] == "CIDR_OVERLAP", b)
    expect(f"  the write too: {label}", "POST", sec, {"name": "r", "kind": "pods", "cidr": cidr}, 409, "CIDR_OVERLAP")
ahead, _ = expect("  a range that overlaps nothing yet", "POST", sec, {"name": "ahead", "kind": "pods", "cidr": "10.0.32.0/20"}, 201)
subs = f"/v1/stages/{prod['id']}/subnetworks"
b, _ = expect("  then a subnetwork on it is refused", "POST", subs, {"name": "late", "subnet_type": "internal", "cidr": "10.0.33.0/24"}, 409, "CIDR_OVERLAP")
check("  naming the range", b["conflicts"][0]["name"] == "core/prod/lb/ahead", b)
b, _ = expect("  next-available skips it", "GET", f"/v1/stages/{prod['id']}/next-available?prefix_length=20&count=4")
check("  only the last /20 is left", b["candidates"] == ["10.0.48.0/20"], b)
auto, _ = expect("  auto-allocation skips it", "POST", subs, {"name": "auto", "subnet_type": "internal", "prefix_length": 20}, 201)
check("  10.0.48.0/20", auto["cidr"] == "10.0.48.0/20", auto)
expect("  moving a subnetwork onto it is refused", "PATCH", f"/v1/subnetworks/{auto['id']}", {"cidr": "10.0.40.0/24"}, 409, "CIDR_OVERLAP")
expect("  other changes to an overlapping subnetwork work", "PATCH", f"/v1/subnetworks/{net2['id']}", {"description": "still here", "cidr": net2["cidr"]})
expect("  delete the subnetwork", "DELETE", f"/v1/subnetworks/{auto['id']}", status=204)
expect("  delete the range", "DELETE", f"/v1/secondary-ranges/{ahead['id']}", status=204)
expect("secondary_range_overlap: warn again", "PATCH", "/v1/settings", {"secondary_range_overlap": "warn"})
expect("secondary prefix_length rejected", "POST", f"/v1/subnetworks/{net['id']}/secondary-ranges", {"name": "y", "kind": "pods", "prefix_length": 24}, 400, "MALFORMED_REQUEST")

# ── Updates, revisions, orphans
expect("block shrink orphans", "PATCH", f"/v1/blocks/{blk['id']}", {"cidr": "10.0.0.0/18"}, 409, "CIDR_WOULD_ORPHAN_CHILDREN")
expect("subnet grow over own secondary", "PATCH", f"/v1/subnetworks/{net['id']}", {"cidr": "10.0.0.0/19"}, 409, "CIDR_OVERLAP")
expect("stale If-Match", "PATCH", f"/v1/orgs/{org['id']}", {"display_name": "x"}, 412, "REVISION_MISMATCH", {"If-Match": '"99"'})
o, h = expect("good If-Match", "PATCH", f"/v1/orgs/{org['id']}", {"display_name": "ACME Europe"}, 200, None, {"If-Match": '"1"'})
check("  revision bumped", o["revision"] == 2 and h.get("etag") == '"2"', o)
expect("empty patch", "PATCH", f"/v1/orgs/{org['id']}", {}, 422, "VALIDATION_FAILED")
n, _ = expect("clear nullable region", "PATCH", f"/v1/subnetworks/{net['id']}", {"region": None})
check("  region null", n["region"] is None, n)
expect("block grow OK", "PATCH", f"/v1/blocks/{blk['id']}", {"cidr": "10.0.0.0/15"})

# ── Validate (dry run)
b, _ = expect("validate non-canonical", "POST", "/v1/validate/cidr", {"parent": {"kind": "block", "id": blk["id"]}, "cidr": "10.0.0.1/18"})
check("  verdict lists canonical + overlap", (not b["valid"]) and b["canonical_cidr"] == "10.0.0.0/18" and [v["code"] for v in b["violations"]] == ["CIDR_NOT_CANONICAL", "CIDR_OVERLAP"], b)
b, _ = expect("validate ok", "POST", "/v1/validate/cidr", {"parent": {"kind": "stage", "id": prod["id"]}, "cidr": "10.0.32.0/20"})
check("  valid", b["valid"] and b["total_addresses"] == "4096", b)
b, _ = expect("validate ignore_id (edit own cidr)", "POST", "/v1/validate/cidr", {"parent": {"kind": "block", "id": blk["id"]}, "cidr": "10.0.0.0/20", "ignore_id": prod["id"]})
check("  orphan detected", [v["code"] for v in b["violations"]] == ["CIDR_WOULD_ORPHAN_CHILDREN"], b)

# ── Navigation
b, _ = expect("tree", "GET", "/v1/tree")
acme = next(n for n in b["nodes"] if n["name"] == "eu.region.acme")
check("tree depth to secondary", acme["children"][0]["children"][0]["children"][0]["children"][0]["kind"] == "secondary_range", json.dumps(acme)[:400])
b, _ = expect("tree depth=1", "GET", "/v1/tree?depth=1")
check("  no children but counts", all(n["children"] == [] for n in b["nodes"]) and acme["child_count"] == 1, b)
b, _ = expect("lookup 10.0.1.7", "GET", "/v1/lookup?q=10.0.1.7")
paths = [[p["kind"] for p in m["path"]] for m in b["matches"]]
check("  acme deepest = subnetwork, corp = block", ["org", "block", "stage", "subnetwork"] in paths and ["org", "block"] in paths, paths)
b, _ = expect("lookup pod ip", "GET", "/v1/lookup?q=100.65.3.3")
check("  secondary path", b["matches"] and b["matches"][0]["path"][-1]["name"] == "pods", b)
b, _ = expect("search by name", "GET", "/v1/search?q=ODS")
check("  finds the secondary range with its path", ["org", "block", "stage", "subnetwork", "secondary_range"] in [[p["kind"] for p in m["path"]] for m in b["matches"]], b)
b, _ = expect("search takes % and _ literally", "GET", "/v1/search?q=%25")
check("  no match", b["matches"] == [], b)
expect("search without a text", "GET", "/v1/search", status=400, code="MALFORMED_REQUEST")
expect("lookup garbage", "GET", "/v1/lookup?q=hello", status=400, code="CIDR_INVALID")
b, _ = expect("list blocks q=cidr filter", "GET", f"/v1/orgs/{org['id']}/blocks?q=10.0.5.0/24")
check("  1 match", len(b["items"]) == 1, b)

# ── Pagination
for i in range(5):
    call("POST", "/v1/orgs", {"name": f"p{i}.page.test", "hyperscaler": "onprem"})
b, _ = expect("page 1 limit 3", "GET", "/v1/orgs?limit=3")
b2, _ = expect("page 2", "GET", f"/v1/orgs?limit=3&cursor={b['next_cursor']}")
names = [o["name"] for o in b["items"] + b2["items"]]
check("  pages disjoint + ordered", len(set(names)) == 6 and names == sorted(names), names)

# ── Delete semantics
expect("delete block with children", "DELETE", f"/v1/blocks/{blk['id']}", status=409, code="HAS_CHILDREN")
expect("delete hyperscaler in use", "DELETE", "/v1/hyperscalers/gcp", status=409, code="IN_USE")
expect("delete stage type in use", "DELETE", "/v1/stage-types/prod", status=409, code="IN_USE")
expect("delete secondary", "DELETE", f"/v1/secondary-ranges/{pods['id']}", status=204)

# ── Admin
expect("create hyperscaler", "POST", "/v1/hyperscalers", {"slug": "hetzner", "display_name": "Hetzner Cloud", "reserved_ips_per_subnet": 3}, 201)
expect("disable hyperscaler", "PATCH", "/v1/hyperscalers/hetzner", {"enabled": False})
expect("org on disabled hyperscaler", "POST", "/v1/orgs", {"name": "h.test", "hyperscaler": "hetzner"}, 422, "REFERENCE_INVALID")
b, _ = expect("rename stage type", "PATCH", "/v1/stage-types/prod", {"slug": "production"})
s, st, _ = call("GET", f"/v1/stages/{prod['id']}")
check("  rename cascaded to stage", st["stage_type"] == "production", st)
expect("settings warn>=crit", "PATCH", "/v1/settings", {"utilization_warning_threshold": 0.99}, 422, "VALIDATION_FAILED")
expect("settings bad url", "PATCH", "/v1/settings", {"alertmanager_url": "ftp://x"}, 422, "VALIDATION_FAILED")
b, _ = expect("settings interval 10s", "PATCH", "/v1/settings", {"alert_eval_interval_seconds": 10})

# ── Observability
s, _, _ = call("GET", "/healthz")
check("healthz 200", s == 200)
import time
# Gauges refresh on each alert evaluation (interval was 60s at startup); wait for one.
for _ in range(80):
    req = urllib.request.urlopen(BASE + "/metrics").read().decode()
    if "ipam_utilization_ratio{" in req:
        break
    time.sleep(1)
s, al, _ = call("GET", "/v1/alerts")
names = sorted({a["labels"]["alertname"] for a in al})
check("alerts: cross-org overlap fired", "IpamCrossOrgOverlap" in names, names)
inb = [a for a in al if a["labels"]["alertname"] == "IpamSecondaryRangeOverlap"]
check("alerts: overlap in a block fired", len(inb) == 1 and inb[0]["labels"]["cidr"] == "10.0.16.0/24" and [n["kind"] for n in inb[0]["nodes"]] == ["subnetwork", "secondary_range"], inb)
ov = [a for a in al if a["labels"]["alertname"] == "IpamCrossOrgOverlap"]
check("  one alert per range, naming its blocks", len({a["labels"]["cidr"] for a in ov}) == len(ov) and all(a["nodes_total"] == len(a["nodes"]) >= 2 for a in ov), ov)
s, page, h = call("GET", "/v1/alerts?limit=1&offset=1")
check("  paged, with the counts in headers", page == al[1:2] and h.get("x-total-count") == str(len(al)), (h, page))
expect("  limit out of range", "GET", "/v1/alerts?limit=501", status=400, code="MALFORMED_REQUEST")
for bad in (["10.0.0.1/8"], ["x"], ["10.0.0.0/8", "10.0.0.0/8"]):
    expect(f"  accepted ranges {bad} rejected", "PATCH", "/v1/settings", {"accepted_overlap_ranges": bad}, 422, "VALIDATION_FAILED")
expect("  accept every overlapping range", "PATCH", "/v1/settings", {"accepted_overlap_ranges": [a["labels"]["cidr"] for a in ov], "alert_eval_interval_seconds": 10}, 200)
overlaps = lambda: [a for a in call("GET", "/v1/alerts")[1] if a["labels"]["alertname"] == "IpamCrossOrgOverlap"]
for want in ([], [a["labels"]["cidr"] for a in ov]):
    for _ in range(80):
        if [a["labels"]["cidr"] for a in overlaps()] == want:
            break
        time.sleep(1)
    check("  no overlap alert while accepted" if not want else "  the alert is back when the range leaves the list", [a["labels"]["cidr"] for a in overlaps()] == want, overlaps())
    expect("  settings back", "PATCH", "/v1/settings", {"accepted_overlap_ranges": []}, 200)
check("alerts: alertmanager-shaped", all("startsAt" in a and "labels" in a for a in al), al[:1])
for m in ["ipam_http_requests_total", "ipam_http_request_duration_seconds", "ipam_allocation_ops_total",
          "ipam_validation_rejections_total", "ipam_db_pool_connections", "ipam_allocations", "ipam_utilization_ratio"]:
    check(f"metric {m}", m in req)
check("route label is pattern, not raw id", 'route="/v1/orgs/{orgId}"' in req)
for m in ["ipam_alert_eval_last_success_timestamp_seconds", "ipam_alert_eval_interval_seconds", "ipam_alert_eval_duration_seconds"]:
    check(f"metric {m}", m in req)
check("utilization gauge has family label", 'family="ipv4"' in req and 'family="ipv6"' in req)

# ── Status: the admin's view of the same evaluation
s, st, h = call("GET", "/v1/status")
check("status 200", s == 200, st)
check("  never cached", h.get("cache-control") == "private, no-store", h)
check("  evaluation ok with replica", st["evaluation"]["state"] == "ok" and st["evaluation"]["evaluated_at"] and st["evaluation"]["replica"], st["evaluation"])
check("  super admin gets replica_name and links", st["evaluation"].get("replica_name") and st.get("links", {}).get("failed_sign_ins"), st.get("links"))
dual_line = next((o for o in st["capacity"]["orgs"] if o["org"]["name"] == "dual.stack.test"), None)
check("  dual-stack org line per family", dual_line and dual_line["capacity_by_family"]["ipv6"]["total"] == str(2**64), dual_line)
check("  closest to full per family", st["capacity"]["closest_to_full"]["ipv4"] and st["capacity"]["closest_to_full"]["ipv6"], st["capacity"]["closest_to_full"])
check("  running_out_soonest per family (empty: no node has 14 days of history)",
      st["capacity"]["running_out_soonest"] == {"ipv4": [], "ipv6": []}, st["capacity"].get("running_out_soonest"))
b, _ = expect("capacity history of a block", "GET", f"/v1/blocks/{blk['id']}/capacity-history")
check("  today's point, family and no forecast yet", b["family"] == "ipv4" and len(b["points"]) <= 1 and b["forecast"] is None, b)
b, _ = expect("capacity history window", "GET", f"/v1/blocks/{blk['id']}/capacity-history?from=2099-01-01")
check("  empty outside the window", b["points"] == [], b)
expect("capacity history bad date", "GET", f"/v1/blocks/{blk['id']}/capacity-history?to=tomorrow", status=400)
expect("exhaustion alert days out of range", "PATCH", "/v1/settings", {"capacity_exhaustion_alert_days": 4000}, 422, "VALIDATION_FAILED")
b, _ = expect("exhaustion alert off", "PATCH", "/v1/settings", {"capacity_exhaustion_alert_days": 0})
check("  stored", b["capacity_exhaustion_alert_days"] == 0, b)
for hours in (0, 721):
    expect(f"invitations valid for {hours} hours", "PATCH", "/v1/settings", {"invite_valid_hours": hours}, 422, "VALIDATION_FAILED")
expect("exhaustion alert back to 30 days", "PATCH", "/v1/settings", {"capacity_exhaustion_alert_days": 30})
s, al2, _ = call("GET", "/v1/alerts")
check("  alerts agree with /v1/alerts", sorted(json.dumps(a, sort_keys=True) for a in st["alerts"]["items"]) == sorted(json.dumps(a, sort_keys=True) for a in al2))
# ── Lazy tree
full, _ = expect("full tree", "GET", f"/v1/tree?org_id={org['id']}")
kids, _ = expect("children of an org", "GET", f"/v1/tree?parent=org:{org['id']}")
check("  equal the full tree one level down", [(n["id"], n["child_count"]) for n in kids["nodes"]] ==
      [(n["id"], n["child_count"]) for n in full["nodes"][0]["children"]] and all(n["children"] == [] for n in kids["nodes"]), kids)
deep, _ = expect("children two levels down", "GET", f"/v1/tree?parent=org:{org['id']}&depth=2")
check("  grandchildren are included", any(n["children"] for n in deep["nodes"]), deep)
expect("children of a block", "GET", f"/v1/tree?parent=block:{blk['id']}")
expect("a secondary range has no children", "GET", f"/v1/tree?parent=secondary_range:{blk['id']}", status=400, code="MALFORMED_REQUEST")
expect("malformed parent", "GET", "/v1/tree?parent=org", status=400, code="MALFORMED_REQUEST")
expect("unknown parent", "GET", "/v1/tree?parent=org:00000000-0000-0000-0000-000000000000", status=404, code="NOT_FOUND")
expect("depth out of range", "GET", f"/v1/tree?parent=org:{org['id']}&depth=5", status=400, code="MALFORMED_REQUEST")

# ── List filters
b, _ = expect("orgs by label", "GET", "/v1/orgs?label=team%3Dnet")
check("  matches the labelled org", [o["name"] for o in b["items"]] == ["eu.region.acme"], b)
b, _ = expect("orgs by label existence", "GET", "/v1/orgs?label=team")
check("  key exists", [o["name"] for o in b["items"]] == ["eu.region.acme"], b)
b, _ = expect("orgs by label inequality", "GET", "/v1/orgs?label=team!%3Dnet")
check("  others only", "eu.region.acme" not in [o["name"] for o in b["items"]] and len(b["items"]) >= 1, b)
b, _ = expect("orgs filtered, paged one at a time", "GET", "/v1/orgs?label=team%3Dnet&limit=1")
check("  no next page", b["items"] and not b.get("next_cursor"), b)
expect("blocks by family", "GET", f"/v1/orgs/{org['id']}/blocks?family=ipv6", status=200)
expect("unknown family", "GET", f"/v1/orgs/{org['id']}/blocks?family=ipv5", status=400, code="MALFORMED_REQUEST")
expect("bad selector", "GET", "/v1/orgs?label=a%3D1,a%3D2", status=400, code="MALFORMED_REQUEST")
expect("empty selector term", "GET", "/v1/orgs?label=%21x", status=400, code="MALFORMED_REQUEST")
expect("region is not an org filter", "GET", "/v1/orgs?region=eu", status=400, code="MALFORMED_REQUEST")

# ── Deletion protection
po, _ = expect("create protected org", "POST", "/v1/orgs", {"name": "protected.test", "hyperscaler": "aws", "deletion_protection": True}, 201)
check("  flag is returned", po["deletion_protection"] is True and org["deletion_protection"] is False, po)
pb, _ = expect("  block below it", "POST", f"/v1/orgs/{po['id']}/blocks", {"name": "b", "cidr": "10.9.0.0/16"}, 201)
expect("  protected org cannot be deleted", "DELETE", f"/v1/orgs/{po['id']}?recursive=true", status=409, code="IN_USE", headers={"If-Match": f'"{po["revision"]}"'})
po, _ = expect("  turn protection off", "PATCH", f"/v1/orgs/{po['id']}", {"deletion_protection": False}, 200, headers={"If-Match": f'"{po["revision"]}"'})
pb, _ = expect("  protect the block", "PATCH", f"/v1/blocks/{pb['id']}", {"deletion_protection": True}, 200, headers={"If-Match": f'"{pb["revision"]}"'})
expect("  recursive org delete stops at the protected block", "DELETE", f"/v1/orgs/{po['id']}?recursive=true", status=409, code="IN_USE", headers={"If-Match": f'"{po["revision"]}"'})
expect("  null flag rejected", "PATCH", f"/v1/blocks/{pb['id']}", {"deletion_protection": None}, 422, "VALIDATION_FAILED")
pb2, _ = expect("  block without the flag follows the setting", "POST", f"/v1/orgs/{po['id']}/blocks", {"name": "b2", "cidr": "10.10.0.0/16"}, 201)
check("  default is protected", pb2["deletion_protection"] is True, pb2)
pb2_default = pb2
pb2, _ = expect("  explicit false wins", "POST", f"/v1/orgs/{po['id']}/blocks", {"name": "b3", "cidr": "10.11.0.0/16", "deletion_protection": False}, 201)
check("  override is unprotected", pb2["deletion_protection"] is False, pb2)
pb, _ = expect("  unprotect the block", "PATCH", f"/v1/blocks/{pb['id']}", {"deletion_protection": False}, 200, headers={"If-Match": f'"{pb["revision"]}"'})
expect("  unprotect the default block", "PATCH", f"/v1/blocks/{pb2_default['id']}", {"deletion_protection": False}, 200, headers={"If-Match": f'"{pb2_default["revision"]}"'})
pb2, _ = expect("  turn the default off", "PATCH", "/v1/settings", {"protect_new_blocks": False}, 200)
pb3, _ = expect("  block follows it", "POST", f"/v1/orgs/{po['id']}/blocks", {"name": "b4", "cidr": "10.12.0.0/16"}, 201)
check("  default is off", pb3["deletion_protection"] is False, pb3)
expect("  turn the default on", "PATCH", "/v1/settings", {"protect_new_blocks": True}, 200)
expect("  null setting rejected", "PATCH", "/v1/settings", {"protect_new_blocks": None}, 422, "VALIDATION_FAILED")
expect("  unprotected org deletes recursively", "DELETE", f"/v1/orgs/{po['id']}?recursive=true", status=204, headers={"If-Match": f'"{po["revision"]}"'})

# ── Tree filters
fo, _ = expect("filter: org", "POST", "/v1/orgs", {"name": "filter.test", "hyperscaler": "aws", "labels": {"team": "payments"}}, 201)
fb, _ = expect("  block", "POST", f"/v1/orgs/{fo['id']}/blocks", {"name": "fb", "cidr": "10.70.0.0/16", "deletion_protection": False}, 201)
fs, _ = expect("  stage", "POST", f"/v1/blocks/{fb['id']}/stages", {"stage_type": "dev", "cidr": "10.70.0.0/18"}, 201)
expect("  subnet eu", "POST", f"/v1/stages/{fs['id']}/subnetworks", {"name": "eu", "subnet_type": "internal", "cidr": "10.70.0.0/24", "region": "eu-west-1"}, 201)
expect("  subnet us", "POST", f"/v1/stages/{fs['id']}/subnetworks", {"name": "us", "subnet_type": "internal", "cidr": "10.70.1.0/24", "region": "us-east-1"}, 201)
def names(nodes):
    return [x for n in nodes for x in [n["name"]] + names(n["children"])]
s, t, _ = call("GET", "/v1/tree?label=team%3Dpayments")
check("  label on the org keeps its subtree", s == 200 and [n["name"] for n in t["nodes"]] == ["filter.test"] and "us" in names(t["nodes"]), t)
s, t, _ = call("GET", "/v1/tree?region=eu-west-1")
check("  region keeps the path to the match", s == 200 and names(t["nodes"]) == ["filter.test", "fb", "dev", "eu"], t)
s, t, _ = call("GET", "/v1/tree?region=eu-west-1&family=ipv6")
check("  family and region together", s == 200 and t["nodes"] == [], t)
expect("  bad selector", "GET", "/v1/tree?label=a%3D1,a%3D2", status=400, code="MALFORMED_REQUEST")
expect("  clean up", "DELETE", f"/v1/orgs/{fo['id']}?recursive=true", status=204)

# ── Trash
to, _ = expect("trash: org", "POST", "/v1/orgs", {"name": "trash.test", "hyperscaler": "aws"}, 201)
tb, _ = expect("  block", "POST", f"/v1/orgs/{to['id']}/blocks", {"name": "tb", "cidr": "10.50.0.0/16", "deletion_protection": False, "labels": {"team": "x"}}, 201)
ts, _ = expect("  stage", "POST", f"/v1/blocks/{tb['id']}/stages", {"stage_type": "production", "cidr": "10.50.0.0/18"}, 201)
tn, _ = expect("  subnet", "POST", f"/v1/stages/{ts['id']}/subnetworks", {"name": "web", "subnet_type": "internal", "cidr": "10.50.0.0/24"}, 201)
expect("  delete the block", "DELETE", f"/v1/blocks/{tb['id']}?recursive=true", status=204)
expect("  it is gone", "GET", f"/v1/blocks/{tb['id']}", status=404, code="NOT_FOUND")
s, tr, _ = call("GET", "/v1/trash")
entry = next((e for e in tr["items"] if e["node_id"] == tb["id"]), None)
check("  trash lists it", entry and entry["kind"] == "block" and entry["cidr"] == "10.50.0.0/16" and entry["parent_id"] == to["id"], tr)
expect("  restore", "POST", f"/v1/trash/{entry['id']}/restore", status=200)
s, back, _ = call("GET", f"/v1/blocks/{tb['id']}")
check("  block is back unchanged", s == 200 and back["revision"] == tb["revision"] and back["labels"] == {"team": "x"} and back["name"] == "tb", back)
s, back, _ = call("GET", f"/v1/subnetworks/{tn['id']}")
check("  subtree is back", s == 200 and back["cidr"] == "10.50.0.0/24", back)
s, tr, _ = call("GET", "/v1/trash")
check("  restored entry left the trash", not any(e["node_id"] == tb["id"] for e in tr["items"]), tr)
expect("  delete again", "DELETE", f"/v1/blocks/{tb['id']}?recursive=true", status=204)
s, tr, _ = call("GET", "/v1/trash")
entry = next(e for e in tr["items"] if e["node_id"] == tb["id"])
tb2, _ = expect("  range allocated again", "POST", f"/v1/orgs/{to['id']}/blocks", {"name": "tb2", "cidr": "10.50.0.0/16", "deletion_protection": False}, 201)
expect("  restore over an overlap", "POST", f"/v1/trash/{entry['id']}/restore", status=409, code="CIDR_OVERLAP")
expect("  purge", "DELETE", f"/v1/trash/{entry['id']}", status=204)
expect("  purged entry is gone", "DELETE", f"/v1/trash/{entry['id']}", status=404, code="NOT_FOUND")
expect("  delete the org with its block", "DELETE", f"/v1/orgs/{to['id']}?recursive=true", status=204)
s, tr, _ = call("GET", "/v1/trash")
oe = next(e for e in tr["items"] if e["node_id"] == to["id"])
expect("  restore the org", "POST", f"/v1/trash/{oe['id']}/restore", status=200)
s, back, _ = call("GET", f"/v1/blocks/{tb2['id']}")
check("  the org's blocks came with it", s == 200, back)
expect("  retention 0 keeps no trash", "PATCH", "/v1/settings", {"trash_retention_days": 0}, 200)
expect("  delete without trash", "DELETE", f"/v1/blocks/{tb2['id']}?recursive=true", status=204)
s, tr, _ = call("GET", "/v1/trash")
check("  nothing trashed", not any(e["node_id"] == tb2["id"] for e in tr["items"]), tr)
expect("  retention out of range", "PATCH", "/v1/settings", {"trash_retention_days": 4000}, 422, "VALIDATION_FAILED")
expect("  retention back to 30", "PATCH", "/v1/settings", {"trash_retention_days": 30}, 200)
expect("  clean up the org", "DELETE", f"/v1/orgs/{to['id']}?recursive=true", status=204)

# ── Deleted subnetworks: restore, and wait before the range is reused
ro, _ = expect("reuse: org", "POST", "/v1/orgs", {"name": "reuse.test", "hyperscaler": "aws"}, 201)
rb, _ = expect("  block", "POST", f"/v1/orgs/{ro['id']}/blocks", {"name": "rb", "cidr": "10.51.0.0/16", "deletion_protection": False}, 201)
rs, _ = expect("  stage", "POST", f"/v1/blocks/{rb['id']}/stages", {"stage_type": "dev", "cidr": "10.51.0.0/24"}, 201)
rsubs = f"/v1/stages/{rs['id']}/subnetworks"
new = lambda name, **range_: {"name": name, "subnet_type": "internal", **range_}
ra, _ = expect("  subnetwork", "POST", rsubs, new("ra", prefix_length=26, labels={"team": "x"}), 201)
rr, _ = expect("  with a secondary range", "POST", f"/v1/subnetworks/{ra['id']}/secondary-ranges", {"name": "pods", "kind": "pods", "cidr": "100.90.0.0/16"}, 201)
expect("  delete it", "DELETE", f"/v1/subnetworks/{ra['id']}?recursive=true", status=204)
in_trash = lambda node: next((e for e in call("GET", "/v1/trash")[1]["items"] if e["node_id"] == node), None)
e = in_trash(ra["id"])
check("  the trash lists it with its parent", e and e["kind"] == "subnetwork" and e["parent"] == "reuse.test / rb / dev" and e["parent_id"] == rs["id"], e)
expect("  restore", "POST", f"/v1/trash/{e['id']}/restore")
s, back, _ = call("GET", f"/v1/subnetworks/{ra['id']}")
check("  same id, labels and revision", s == 200 and back["labels"] == {"team": "x"} and back["revision"] == ra["revision"], back)
check("  and its secondary range", [x["id"] for x in call("GET", f"/v1/subnetworks/{ra['id']}/secondary-ranges")[1]["items"]] == [rr["id"]])
expect("  delete it again", "DELETE", f"/v1/subnetworks/{ra['id']}?recursive=true", status=204)
check("  without a delay the range is free at once", call("GET", f"/v1/stages/{rs['id']}/next-available?prefix_length=26")[1]["candidates"] == ["10.51.0.0/26"])
expect("  delay out of range", "PATCH", "/v1/settings", {"reuse_delay_days": 366}, 422, "VALIDATION_FAILED")
expect("  delay 30 days", "PATCH", "/v1/settings", {"reuse_delay_days": 30, "trash_retention_days": 0})
expect("  purge it from the trash", "DELETE", f"/v1/trash/{in_trash(ra['id'])['id']}", status=204)
check("  next-available skips it", call("GET", f"/v1/stages/{rs['id']}/next-available?prefix_length=26&count=4")[1]["candidates"] == ["10.51.0.64/26", "10.51.0.128/26", "10.51.0.192/26"])
rc, _ = expect("  auto-allocation too", "POST", rsubs, new("rc", prefix_length=26), 201)
check("  10.51.0.64/26", rc["cidr"] == "10.51.0.64/26", rc)
expect("  delete with the trash off", "DELETE", f"/v1/subnetworks/{rc['id']}", status=204)
cap = call("GET", f"/v1/stages/{rs['id']}")[1]["capacity"]
check("  capacity counts both as free and lists them", cap["available"] == "256" and cap["largest_free_prefix"] == 24 and cap["waiting"]["addresses"] == "128"
      and [w["cidr"] for w in cap["waiting"]["ranges"]] == ["10.51.0.0/26", "10.51.0.64/26"], cap)
b, _ = expect("  a /25 still fits", "GET", f"/v1/stages/{rs['id']}/next-available?prefix_length=25&count=2")
check("  one, not two", b["candidates"] == ["10.51.0.128/25"], b)
b, _ = expect("  a /24 does not", "POST", rsubs, new("rd", prefix_length=24), 409, "CAPACITY_EXHAUSTED")
until = cap["waiting"]["ranges"][1]["until"][:10]
check("  the error says how much waits and until when", "128 addresses" in b["detail"] and until in b["detail"], b)
expect("  what never fits says nothing of it", "POST", f"/v1/blocks/{rb['id']}/stages", {"stage_type": "int", "prefix_length": 16}, 409, "CAPACITY_EXHAUSTED")
b = dry("stage", rs["id"], "10.51.0.0/27")
check("  the dry run accepts the range with a hint", b["valid"] and [w["code"] for w in b["warnings"]] == ["CIDR_RECENTLY_USED"], b)
re_, _ = expect("  an explicit CIDR may use it", "POST", rsubs, new("re", cidr="10.51.0.0/27"), 201)
cap = call("GET", f"/v1/stages/{rs['id']}")[1]["capacity"]
check("  the rest still waits", cap["waiting"]["addresses"] == "96" and cap["waiting"]["ranges"][0]["cidr"] == "10.51.0.32/27", cap)
expect("  settings back", "PATCH", "/v1/settings", {"reuse_delay_days": 0, "trash_retention_days": 30})
check("  nothing waits", "waiting" not in call("GET", f"/v1/stages/{rs['id']}")[1]["capacity"])
expect("  delete the subnetwork", "DELETE", f"/v1/subnetworks/{re_['id']}", status=204)
expect("  its range is taken again", "POST", rsubs, new("rf", cidr="10.51.0.0/28"), 201)
expect("  so a restore is refused", "POST", f"/v1/trash/{in_trash(re_['id'])['id']}/restore", status=409, code="CIDR_OVERLAP")
expect("  clean up", "DELETE", f"/v1/orgs/{ro['id']}?recursive=true", status=204)

s, spec, _ = call("GET", "/openapi.yaml")
check("openapi served", s == 200)
s, spec_json, _ = call("GET", "/openapi.json")
check("openapi served as json", s == 200 and isinstance(spec_json, dict) and "/v1/orgs" in spec_json.get("paths", {}), s)
s, html, _ = call("GET", "/")
check("ui served", s == 200)
expect("unknown api route", "GET", "/v1/nope", status=404, code="NOT_FOUND")

print(f"\n{passed} passed, {failed} failed")
sys.exit(1 if failed else 0)
