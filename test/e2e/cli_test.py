"""End-to-end test for ipamctl against a running server. Needs an empty database.

    python3 test/e2e/cli_test.py http://127.0.0.1:18080 <admin password> bin/ipamctl
"""
import http.cookiejar, json, os, stat, subprocess, sys, tempfile, urllib.request

BASE, ADMIN_PW, CLI = sys.argv[1], sys.argv[2], sys.argv[3]
passed = failed = 0
tmp = tempfile.mkdtemp()
CONFIG = os.path.join(tmp, "cfg", "config.yaml")
ENV = {**os.environ, "IPAMCTL_CONFIG": CONFIG, "IPAM_URL": "", "IPAM_TOKEN": ""}


def check(label, cond, extra=""):
    global passed, failed
    print(("PASS " if cond else "FAIL ") + label + ("" if cond else f" {extra}"))
    passed += bool(cond)
    failed += not cond


def api(method, path, body=None, cookies=None):
    req = urllib.request.Request(BASE + path, data=json.dumps(body).encode() if body is not None else None, method=method)
    req.add_header("Content-Type", "application/json")
    r = (cookies or urllib.request.build_opener()).open(req)
    raw = r.read()
    return json.loads(raw) if raw else None


def ctl(*args, stdin=None, env=None):
    p = subprocess.run([CLI, *args], input=stdin, capture_output=True, text=True, env=env or ENV)
    return p.returncode, p.stdout, p.stderr


jar = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
api("POST", "/v1/auth/login", {"email": "admin@cloudipam.local", "password": ADMIN_PW}, jar)
token = api("POST", "/v1/iam/tokens", {"name": "ipamctl"}, jar)["token"]

# ── login
rc, out, err = ctl("login", "--url", BASE, stdin=token + "\n")
check("login succeeds", rc == 0, err)
check("  the token is never printed", token not in out + err, out)
check("  the config file is mode 0600", stat.S_IMODE(os.stat(CONFIG).st_mode) == 0o600, oct(os.stat(CONFIG).st_mode))
rc, out, err = ctl("login", "--url", BASE, stdin="ipam_t_wrong\n")
check("login with a bad token fails with exit 1", rc == 1 and "token" in err, (rc, err))

# ── import: a dry run changes nothing
estate = os.path.join(tmp, "estate.yaml")
open(estate, "w").write("""version: 1
orgs:
  - name: cli.acme
    hyperscaler: aws
    blocks:
      - name: core
        cidr: 10.0.0.0/16
""")
rc, out, err = ctl("import", "--dry-run", "-f", estate)
check("import --dry-run prints the plan", rc == 0 and "create" in out and "cli.acme" in out, (out, err))
check("  and changes nothing", api("GET", "/v1/orgs", cookies=jar)["items"] == [], "")
rc, out, err = ctl("import", "-f", estate)
check("import applies the file", rc == 0, (out, err))

# ── list / get: -o json matches the API
rc, out, err = ctl("list", "org", "-o", "json")
orgs = api("GET", "/v1/orgs?limit=500", cookies=jar)
check("list -o json equals the API body", rc == 0 and json.loads(out)["items"] == orgs["items"], (out, orgs))
org = orgs["items"][0]
rc, out, err = ctl("get", "org", org["id"], "-o", "json")
check("get -o json equals the API body", rc == 0 and json.loads(out) == api("GET", f"/v1/orgs/{org['id']}", cookies=jar), out)
rc, out, err = ctl("get", "org", org["id"])
check("get prints fields", rc == 0 and "name: cli.acme" in out, out)
rc, out, err = ctl("get", "org", org["id"], "-o", "yaml")
check("get -o yaml", rc == 0 and "name: cli.acme" in out, out)
blocks = api("GET", f"/v1/orgs/{org['id']}/blocks", cookies=jar)["items"]
block = blocks[0]
rc, out, err = ctl("list", "block", "--org", org["id"])
check("list block", rc == 0 and "core" in out and "10.0.0.0/16" in out, out)

# ── lookup, next-available, allocate
rc, out, err = ctl("lookup", "10.0.4.17")
check("lookup finds the block", rc == 0 and "cli.acme / core" in out, (out, err))
rc, out, err = ctl("next-available", "--block", block["id"], "--prefix", "18", "--count", "2")
check("next-available lists candidates", rc == 0 and out.split() == ["10.0.0.0/18", "10.0.64.0/18"], out)
rc, out, err = ctl("allocate", "stage", "--block", block["id"], "--prefix", "18", "--type", "prod")
check("allocate stage", rc == 0 and "10.0.0.0/18" in out, (out, err))
stage = api("GET", f"/v1/blocks/{block['id']}/stages", cookies=jar)["items"][0]
rc, out, err = ctl("allocate", "subnetwork", "--stage", stage["id"], "--prefix", "24", "--name", "app", "--type", "internal", "--label", "team=payments", "-o", "json")
net = json.loads(out) if rc == 0 else {}
check("allocate subnetwork with a label", rc == 0 and net.get("cidr") == "10.0.0.0/24" and net.get("labels") == {"team": "payments"}, (out, err))
rc, out, err = ctl("search", "APP")
check("search finds the subnetwork by name", rc == 0 and "cli.acme / core" in out and "/ app  10.0.0.0/24" in out, (out, err))
rc, out, err = ctl("search", "10.", "--limit", "1")
check("search says when there is more", rc == 0 and len(out.splitlines()) == 1 and "first 1" in err, (out, err))
rc, out, err = ctl("search")
check("search needs a text", rc == 2, (rc, err))
rc, out, err = ctl("list", "subnetwork", "--stage", stage["id"])
check("list subnetwork", rc == 0 and "app" in out, out)

# ── a big import runs in the background, and the command waits for it
rows = "kind,parent,name,cidr\n" + "".join(f"block,cli.acme,big{i},172.{i // 250}.{i % 250}.0/24\n" for i in range(1100))
rc, out, err = ctl("import", "-f", "-", "--dry-run", stdin=rows)
check("big import waits and prints the report", rc == 0 and "map[create:1100]" in out and "in the background" in err and "1100 of 1100" in err, (out[-200:], err))
rc, out, err = ctl("import", "-f", "-", stdin=rows + "block,cli.acme,clash,172.0.0.0/25\n")
check("a failed big import prints the errors and exits 1", rc == 1 and "clash" in out and "nothing was written" in err, (rc, out[-200:], err))

# ── export round trip
rc, out, err = ctl("export", "--org", org["id"], "-o", "json")
check("export -o json", rc == 0 and json.loads(out)["orgs"][0]["name"] == "cli.acme", (out[:200], err))
rc, out, err = ctl("export", "--org", org["id"])
check("export defaults to yaml", rc == 0 and "cli.acme" in out and "app" in out, out[:200])

# ── delete
rc, out, err = ctl("delete", "subnetwork", net["id"], stdin="n\n")
check("delete asks and stops on no", rc == 1, (rc, out, err))
rc, out, err = ctl("delete", "subnetwork", net["id"], "--revision", "999", "--yes")
check("delete with a stale revision fails with the API detail", rc == 1 and "412" in err, (rc, err))
rc, out, err = ctl("delete", "subnetwork", net["id"], "--revision", str(net["revision"]), "--yes")
check("delete --yes", rc == 0 and "Deleted" in out, (out, err))
rc, out, err = ctl("delete", "org", org["id"], "--yes")
check("delete refuses an org with children", rc == 1 and "HAS_CHILDREN" in err, (rc, err))
rc, out, err = ctl("delete", "org", org["id"], "--recursive", "--yes")
check("delete --recursive stops at a protected block", rc == 1 and "deletion protection" in err, (rc, out, err))
api("PATCH", f"/v1/blocks/{block['id']}", {"deletion_protection": False}, cookies=jar)
rc, out, err = ctl("delete", "org", org["id"], "--recursive", "--yes")
check("delete --recursive", rc == 0, (out, err))

# ── exit codes and help
rc, out, err = ctl("nope")
check("unknown command is a usage error (2)", rc == 2, (rc, err))
rc, out, err = ctl("get", "org")
check("missing id is a usage error (2)", rc == 2, (rc, err))
rc, out, err = ctl("list", "org", env={**ENV, "IPAMCTL_CONFIG": os.path.join(tmp, "none.yaml")})
check("no URL is a usage error (2)", rc == 2, (rc, err))
rc, out, err = ctl("allocate", "--help")
check("--help prints usage", "Usage:" in out, (rc, out))
rc, out, err = ctl("version")
check("version", rc == 0 and out.startswith("ipamctl "), out)

print(f"\n{passed} passed, {failed} failed")
sys.exit(1 if failed else 0)
