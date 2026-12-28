"""End-to-end import/export test. Needs an empty database; signs in as the bootstrap admin.

    python3 test/e2e/transfer_test.py http://127.0.0.1:18080 <admin password>
"""
import csv, io, json, sys, time, urllib.error, urllib.parse, urllib.request

BASE, ADMIN_PW = sys.argv[1], sys.argv[2]
ADMIN = "admin@cloudipam.local"
passed = failed = 0


def call(method, path, body=None, token=None, content_type="application/json", raw=None):
    data = raw.encode() if raw is not None else (json.dumps(body).encode() if body is not None else None)
    req = urllib.request.Request(BASE + path, data=data, method=method)
    req.add_header("Content-Type", content_type)
    if token:
        req.add_header("Authorization", "Bearer " + token)
    try:
        r = urllib.request.urlopen(req)
        status, out, hdrs = r.status, r.read(), {k.lower(): v for k, v in r.headers.items()}
    except urllib.error.HTTPError as e:
        status, out, hdrs = e.code, e.read(), {k.lower(): v for k, v in e.headers.items()}
    try:
        return status, json.loads(out) if out else None, hdrs
    except ValueError:
        return status, out.decode(), hdrs


def check(label, cond, extra=""):
    global passed, failed
    if cond:
        passed += 1
        print(f"PASS {label}")
    else:
        failed += 1
        print(f"FAIL {label} {extra}")


def expect(label, method, path, body=None, status=200, code=None, token=None):
    s, b, _ = call(method, path, body, token or TOKEN)
    ok = s == status and (code is None or (isinstance(b, dict) and b.get("code") == code))
    check(f"{label:58s} {status}{' ' + code if code else ''}", ok, f"got {s} {json.dumps(b)[:300]}")
    return b


def imp(label, text, query="", status=200, token=None, content_type="application/yaml"):
    s, b, _ = call("POST", "/v1/import" + ("?" + query if query else ""), raw=text, token=token or TOKEN, content_type=content_type)
    check(f"{label:58s} {status}", s == status, f"got {s} {json.dumps(b)[:400]}")
    return b if isinstance(b, dict) else {}


def actions(res):
    return {(i["kind"], i["path"]): i["action"] for i in res.get("items", [])}


def export(query, token=None):
    s, b, h = call("GET", "/v1/export?" + query, token=token or TOKEN)
    return s, b, h


# ── sign in
s, me, h = call("POST", "/v1/auth/login", {"email": ADMIN, "password": ADMIN_PW})
cookie = h.get("set-cookie", "").split(";")[0]
req = urllib.request.Request(BASE + "/v1/iam/tokens", data=json.dumps({"name": "transfer"}).encode(), method="POST")
req.add_header("Content-Type", "application/json")
req.add_header("Cookie", cookie)
TOKEN = json.loads(urllib.request.urlopen(req).read())["token"]

# The round trip below deletes the estate; imported blocks follow protect_new_blocks.
expect("imported blocks may be deleted", "PATCH", "/v1/settings", {"protect_new_blocks": False})

ESTATE = """version: 1
orgs:
  - name: eu.region.acme
    display_name: ACME EU
    hyperscaler: gcp
    labels: {team: net}
    blocks:
      - name: core
        cidr: 10.0.0.0/12
        description: Core network
        stages:
          - stage_type: prod
            cidr: 10.0.0.0/14
            subnetworks:
              - name: gke-a
                subnet_type: internal
                prefix_length: 20
                region: europe-west3
                secondary_ranges:
                  - {name: pods, kind: pods, cidr: 10.4.0.0/16}
          - stage_type: dev
            prefix_length: 16
"""

# ── dry run writes nothing
res = imp("dry run of a new estate", ESTATE, "dry_run=true")
check("  every resource would be created", res.get("summary") == {"create": 6} and not res["applied"] and res["dry_run"], res)
sub = next(i for i in res["items"] if i["kind"] == "subnetwork")
check("  prefix_length shows the allocated CIDR", sub["cidr"] == "10.0.0.0/20" and sub["line"] == 15, sub)
b = expect("nothing was written", "GET", "/v1/orgs")
check("  no orgs", b["items"] == [], b)

# ── import
res = imp("import the estate", ESTATE)
check("  applied", res.get("applied") and res["summary"] == {"create": 6}, res)
check("  dev got the next free /16", next(i for i in res["items"] if i["path"] == "eu.region.acme/core/dev")["cidr"] == "10.4.0.0/16", res)
org = expect("org exists", "GET", "/v1/orgs")["items"][0]
check("  org fields imported", org["display_name"] == "ACME EU" and org["labels"] == {"team": "net"}, org)
tree = expect("tree", "GET", "/v1/tree")["nodes"]
check("  2 stages under core", len(tree[0]["children"][0]["children"]) == 2, tree)
audit = expect("audit by request id", "GET", f"/v1/audit?request_id={res['request_id']}")
check("  6 create events share the import's request id", len(audit["items"]) == 6, audit)

res = imp("same file again", ESTATE)
check("  everything unchanged", res.get("summary") == {"unchanged": 6} and res["applied"], res)

# ── a second stage of the same type, told apart by name
TWO = """kind,parent,name,cidr,type
stage,eu.region.acme/core,prod-b,10.8.0.0/16,prod
subnetwork,eu.region.acme/core/prod-b,web,10.8.0.0/24,internal
"""
res = imp("CSV: second prod stage by name", TWO, content_type="text/csv")
check("  both created", actions(res) == {("stage", "eu.region.acme/core/prod-b"): "create",
                                         ("subnetwork", "eu.region.acme/core/prod-b/web"): "create"}, res)
s, doc, _ = export("format=json")
stages = {x["name"]: x["stage_type"] for x in doc["orgs"][0]["blocks"][0]["stages"]}
check("  export names both prod stages", stages == {"prod": "prod", "dev": "dev", "prod-b": "prod"}, stages)
res = imp("same CSV again", TWO, content_type="text/csv")
check("  matched by name, unchanged", res.get("summary") == {"unchanged": 2}, res)
s, csv_text, _ = export("format=csv")
check("  CSV export carries the type", "stage,eu.region.acme/core,prod-b,10.8.0.0/16,,prod" in csv_text, csv_text[:600])

# ── existing resources: skip by default, update on request
CHANGE = """kind,parent,name,cidr,prefix_length,type,description,labels
block,eu.region.acme,core,,,,Core network (EU),
subnetwork,eu.region.acme/core/prod,gke-b,10.0.16.0/20,,internal,,env=prod;tier=1
"""
res = imp("CSV: changed block, new subnet (skip)", CHANGE, content_type="text/csv")
a = actions(res)
check("  block skipped, subnet created", a == {("block", "eu.region.acme/core"): "skip", ("subnetwork", "eu.region.acme/core/prod/gke-b"): "create"}, res)
check("  skip lists the differing field", res["items"][0]["changes"] == ["description"], res)
res = imp("CSV again with on_existing=update", CHANGE, "on_existing=update", content_type="text/csv")
check("  block updated", actions(res)[("block", "eu.region.acme/core")] == "update", res)
blocks = expect("block after update", "GET", f"/v1/orgs/{org['id']}/blocks")["items"]
check("  description changed, cidr kept", blocks[0]["description"] == "Core network (EU)" and blocks[0]["cidr"] == "10.0.0.0/12", blocks)

# ── all or nothing, every error reported
BAD = """kind;parent;name;cidr;type
subnetwork;eu.region.acme/core/prod;ok-net;10.0.32.0/24;internal
subnetwork;eu.region.acme/core/prod;clash;10.0.0.0/24;internal
secondary_range;eu.region.acme/core/prod/clash;pods;10.5.0.0/16;pods
block;eu.region.acme;core;;
block;eu.region.acme;core;;
stage;eu.region.acme/missing;prod;10.1.0.0/16;
"""
res = imp("semicolon CSV with errors", BAD, content_type="text/csv", status=422)
by_line = {i["line"]: i for i in res.get("items", [])}
check("  valid row would be created", by_line[2]["action"] == "create", by_line)
check("  overlap is an error with the conflict", by_line[3]["action"] == "error" and by_line[3]["error"]["code"] == "CIDR_OVERLAP"
      and by_line[3]["error"]["conflicts"][0]["name"] == "gke-a", by_line[3])
check("  child of the failed subnet is not attempted", by_line[4]["error"]["code"] == "REFERENCE_INVALID" and "line 3" in by_line[4]["error"]["detail"], by_line[4])
check("  duplicate path", by_line[6]["error"]["code"] == "DUPLICATE" and "line 5" in by_line[6]["error"]["detail"], by_line[6])
check("  unknown parent", by_line[7]["error"]["code"] == "NOT_FOUND", by_line[7])
check("  not applied", not res["applied"] and res["summary"]["error"] == 4, res)
names = [n["name"] for n in expect("subnets after the failed import", "GET", "/v1/tree")["nodes"][0]["children"][0]["children"][1]["children"]]
check("  ok-net was rolled back", "ok-net" not in names, names)

s, b, _ = call("POST", "/v1/import", raw="version: 1\norgs:\n  - name: x.y\n    colour: red\n", token=TOKEN, content_type="application/yaml")
check(f"{'unknown field is a parse error with its line':58s} 400", s == 400 and b["code"] == "MALFORMED_REQUEST" and "line 4" in b["detail"], b)
s, b, _ = call("POST", "/v1/import?format=xml", raw="<x/>", token=TOKEN)
check(f"{'unknown format':58s} 400", s == 400, b)

# ── IAM bindings: ignored unless asked for, then only added
alice = expect("create alice", "POST", "/v1/iam/users", {"email": "alice@acme.test", "password": "alice-password-1"}, 201)
expect("create group netops", "POST", "/v1/iam/groups", {"name": "netops"}, 201)
GRANT = """{"version": 1, "orgs": [{"name": "eu.region.acme", "blocks": [{"name": "core",
  "iam": [{"role": "roles/ipam.viewer", "members": ["user:ALICE@acme.test", "group:netops"]}]}]}]}"""
res = imp("JSON binding without include_iam", GRANT, content_type="application/json")
check("  binding ignored", actions(res)[("binding", "eu.region.acme/core")] == "ignored", res)
res = imp("JSON binding with include_iam", GRANT, "include_iam=true", content_type="application/json")
item = next(i for i in res["items"] if i["kind"] == "binding")
check("  members added", item["action"] == "create" and item["changes"] == ["user:ALICE@acme.test", "group:netops"], item)
pol = expect("block policy", "GET", f"/v1/iam/policy?resource_kind=block&resource_id={blocks[0]['id']}")
check("  viewer bound to both", sorted(m["type"] for m in pol["bindings"][0]["members"]) == ["group", "user"], pol)
res = imp("same binding again", GRANT, "include_iam=true", content_type="application/json")
check("  binding unchanged", actions(res)[("binding", "eu.region.acme/core")] == "unchanged", res)
res = imp("unknown member and role", GRANT.replace("group:netops", "group:nobody").replace("viewer", "nope"), "include_iam=true",
          content_type="application/json", status=422)
check("  unknown role reported", next(i for i in res["items"] if i["kind"] == "binding")["error"]["code"] == "REFERENCE_INVALID", res)

# ── export
s, doc, h = export("format=json")
check(f"{'export everything as JSON':58s} 200", s == 200 and h["content-type"].startswith("application/json"), doc)
check("  attachment name", 'filename="cloudipam-' in h.get("content-disposition", ""), h)
core = doc["orgs"][0]["blocks"][0]
check("  nested with all fields, no ids", core["description"] == "Core network (EU)" and "id" not in core
      and core["stages"][0]["subnetworks"][0]["secondary_ranges"][0]["kind"] == "pods", doc)
check("  no IAM unless asked for", "iam" not in core, core)
s, doc, _ = export("format=json&include_iam=true")
check("  include_iam exports bindings by email and name", doc["orgs"][0]["blocks"][0]["iam"] ==
      [{"role": "roles/ipam.viewer", "members": ["user:alice@acme.test", "group:netops"]}], doc["orgs"][0]["blocks"][0].get("iam"))
stage_id = tree[0]["children"][0]["children"][0]["id"]
s, text, h = export(f"resource_kind=stage&resource_id={stage_id}&format=csv&include_iam=true")
rows = list(csv.DictReader(io.StringIO(text)))
check(f"{'export one stage as CSV':58s} 200", s == 200 and h["content-type"].startswith("text/csv"), text)
check("  ancestors, the stage and its subtree, no siblings", [(r["kind"], r["name"]) for r in rows] ==
      [("org", "eu.region.acme"), ("block", "core"), ("stage", "prod"), ("subnetwork", "gke-a"),
       ("secondary_range", "pods"), ("subnetwork", "gke-b")], rows)
check("  ancestor bindings are left out", all(r["kind"] != "binding" for r in rows), rows)
s, yml, h = export(f"resource_kind=org&resource_id={org['id']}")
check(f"{'export an org as YAML (default)':58s} 200", s == 200 and yml.startswith("version: 1\norgs:\n") and "cidr: 10.4.0.0/16" in yml, yml[:200])
s, b, _ = export("resource_kind=secondary_range&resource_id=" + stage_id)
check(f"{'export of a secondary range is refused':58s} 400", s == 400, b)

# ── round trip: export, delete, import gives the same estate
s, full, _ = export("format=json&include_iam=true")
expect("delete the org recursively", "DELETE", f"/v1/orgs/{org['id']}?recursive=true", status=204)
res = imp("re-import the export", json.dumps(full), "include_iam=true", content_type="application/json")
check("  everything created again", res.get("applied") and set(res["summary"]) == {"create"}, res)
s, again, _ = export("format=json&include_iam=true")
check("  export after the round trip is identical", again == full, json.dumps(again)[:300])

# ── deletion protection: in the file, and changed only by those who may delete
expect("custom role: update blocks, not delete them", "POST", "/v1/iam/roles", {"name": "updater", "title": "Updater",
       "permissions": ["ipam.orgs.get", "ipam.blocks.get", "ipam.blocks.update"]}, 201)
PROTECT = "kind,parent,name,description,deletion_protection\nblock,eu.region.acme,core,%s,%s\n"
res = imp("protect the block", PROTECT % ("kept", "true"), "on_existing=update", content_type="text/csv")
check("  listed as a change", res["items"][0]["changes"] == ["description", "deletion_protection"], res)
s, text, _ = export("format=csv")
check("  the CSV export carries it", "deletion_protection" in text and ",true" in text, text[:300])
carol = expect("create carol", "POST", "/v1/iam/users", {"email": "carol@acme.test", "password": "carol-password-1"}, 201)
IAM = """{"version": 1, "orgs": [{"name": "eu.region.acme", "iam": [{"role": "roles/custom.updater", "members": ["user:carol@acme.test"]}]}]}"""
imp("grant carol the role", IAM, "include_iam=true", content_type="application/json")
s, _, h = call("POST", "/v1/auth/login", {"email": "carol@acme.test", "password": "carol-password-1"})
req = urllib.request.Request(BASE + "/v1/iam/tokens", data=b'{"name":"c"}', method="POST")
req.add_header("Content-Type", "application/json")
req.add_header("Cookie", h.get("set-cookie", "").split(";")[0])
carol_tok = json.loads(urllib.request.urlopen(req).read())["token"]
imp("she may change the description", PROTECT % ("by carol", "true"), "on_existing=update", token=carol_tok, content_type="text/csv")
res = imp("but not the protection", PROTECT % ("by carol", "false"), "on_existing=update", token=carol_tok, content_type="text/csv", status=422)
check("  permission denied", res["items"][0]["error"]["code"] == "PERMISSION_DENIED", res)
imp("admin removes the protection", PROTECT % ("by carol", "false"), "on_existing=update", content_type="text/csv")

# ── a viewer can export but not import
alice_tok = None
s, _, h = call("POST", "/v1/auth/login", {"email": "alice@acme.test", "password": "alice-password-1"})
req = urllib.request.Request(BASE + "/v1/iam/tokens", data=b'{"name":"a"}', method="POST")
req.add_header("Content-Type", "application/json")
req.add_header("Cookie", h.get("set-cookie", "").split(";")[0])
alice_tok = json.loads(urllib.request.urlopen(req).read())["token"]
expect("admin creates a second org", "POST", "/v1/orgs", {"name": "corp.internal", "hyperscaler": "aws"}, 201)
s, doc, _ = export("format=json", token=alice_tok)
check(f"{'viewer exports only what they can see':58s} 200", s == 200 and [o["name"] for o in doc["orgs"]] == ["eu.region.acme"]
      and [b["name"] for b in doc["orgs"][0]["blocks"]] == ["core"], doc)
res = imp("viewer imports a new subnet", "kind,parent,name,cidr,type\nsubnetwork,eu.region.acme/core/prod,x,10.0.40.0/24,internal\n",
          token=alice_tok, content_type="text/csv", status=422)
check("  permission denied per item", res["items"][0]["error"]["code"] == "PERMISSION_DENIED", res)
res = imp("viewer probes an invisible org", "kind,parent,name,cidr\nblock,corp.internal,b,10.0.0.0/8\n",
          token=alice_tok, content_type="text/csv", status=422)
check("  reported like a missing parent", res["items"][0]["error"]["code"] == "NOT_FOUND", res)

# ── large imports run in the background
def follow(job, token=None):
    for _ in range(300):
        s, b, _ = call("GET", f"/v1/import/{job['id']}", token=token or TOKEN)
        if s != 200 or b["status"] != "running":
            return b
        time.sleep(0.2)
    return b


rows = lambda n, extra="": "kind,parent,name,cidr,hyperscaler\norg,,acme.size,,aws\n" + "".join(f"block,acme.size,b{i},10.{i // 250}.{i % 250}.0/24,\n" for i in range(n)) + extra
res = imp("1000 resources are answered directly", rows(999), "dry_run=true", content_type="text/csv")
check("  with the report", res["summary"] == {"create": 1000}, res.get("summary"))
job = imp("a bigger dry run becomes a job", rows(1200), "dry_run=true", content_type="text/csv", status=202)
check("  with an id and the size", job.get("total") == 1201 and job["status"] == "running" and job["dry_run"], job)
job = follow(job)
check("  succeeds with the usual report", job["status"] == "succeeded" and job["done"] == 1201 and job["result"]["summary"] == {"create": 1201}, str(job)[:300])
job = follow(imp("a big file with one error", rows(1200, "block,acme.size,clash,10.0.0.0/25,\n"), content_type="text/csv", status=202))
errors = [i for i in job["result"]["items"] if i["action"] == "error"]
check("  fails and names the error", job["status"] == "failed" and [e["error"]["code"] for e in errors] == ["CIDR_OVERLAP"], errors)
b = expect("  and wrote nothing", "GET", "/v1/orgs")
check("  no such org", "acme.size" not in [o["name"] for o in b["items"]], b)
job = follow(imp("the big import", rows(1200), content_type="text/csv", status=202))
check("  applied", job["status"] == "succeeded" and job["result"]["applied"], str(job)[:300])
b = next(o for o in expect("  the org is there", "GET", "/v1/orgs")["items"] if o["name"] == "acme.size")
check("  with all blocks", b["block_count"] == 1200, b)
expect("someone else cannot read the job", "GET", f"/v1/import/{job['id']}", status=404, code="NOT_FOUND", token=alice_tok)
expect("an unknown job", "GET", "/v1/import/00000000-0000-0000-0000-000000000000", status=404, code="NOT_FOUND")
job = imp("alice checks a big file", rows(1200), "dry_run=true", content_type="text/csv", status=202, token=alice_tok)
check("  she reads her own job", follow(job, alice_tok)["result"]["summary"]["error"] == 1201, "")
expect("  and so does a super admin", "GET", f"/v1/import/{job['id']}")
s, b, _ = call("GET", f"/v1/import/{job['id']}", token="ipam_t_wrong")
check(f"{'a job needs sign-in':58s} 401", s == 401, b)
imp("more than 100,000 resources are refused", rows(100_000), "dry_run=true", content_type="text/csv", status=400)

print(f"\n{passed} passed, {failed} failed")
sys.exit(1 if failed else 0)
