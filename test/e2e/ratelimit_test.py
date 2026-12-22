"""End-to-end test for the /v1 rate limit. The server runs with a per-principal
limit of 1/s, burst 5 (see scripts/e2e.sh).

    python3 test/e2e/ratelimit_test.py http://127.0.0.1:18080 <admin password>
"""
import http.cookiejar, json, sys, time, urllib.error, urllib.request

BASE, ADMIN_PW = sys.argv[1], sys.argv[2]
failed = 0


def check(label, cond, extra=""):
    global failed
    print(("PASS " if cond else "FAIL ") + label + ("" if cond else f" {extra}"))
    failed += not cond


opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))


def call(method, path, body=None):
    req = urllib.request.Request(BASE + path, data=json.dumps(body).encode() if body else None, method=method)
    req.add_header("Content-Type", "application/json")
    try:
        r = opener.open(req)
        return r.status, r.headers
    except urllib.error.HTTPError as e:
        return e.code, e.headers


check("sign in", call("POST", "/v1/auth/login", {"email": "admin@cloud-ipam.local", "password": ADMIN_PW})[0] == 200)
time.sleep(5)  # let the bucket refill after the sign-in
codes = [call("GET", "/v1/auth/me")[0] for _ in range(10)]
check("burst of 5 passes, then 429", codes[:5] == [200] * 5 and codes[-1] == 429, codes)
status, h = call("GET", "/v1/auth/me")
check("429 carries Retry-After", status == 429 and int(h["Retry-After"]) >= 1, (status, dict(h)))
check("probes are not limited", all(call("GET", "/healthz")[0] == 200 for _ in range(20)))
time.sleep(int(h["Retry-After"]) + 0.2)
check("succeeds again after waiting", call("GET", "/v1/auth/me")[0] == 200)
sys.exit(1 if failed else 0)
