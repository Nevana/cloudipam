"""A signed-in session for the scripts of the browser demo."""

import http.cookiejar
import json
import urllib.error
import urllib.request

# Accounts of the throwaway server that `make demo` starts, not of a real one.
PASSWORD = "demo-password-123"


class Session:
    def __init__(self, base, email, password=PASSWORD):
        self.base = base
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        self.call("POST", "/v1/auth/login", {"email": email, "password": password})

    def call(self, method, path, body=None):
        data = None if body is None else json.dumps(body).encode()
        headers = {"Content-Type": "application/json", "Origin": self.base}
        request = urllib.request.Request(self.base + path, data=data, headers=headers, method=method)
        try:
            with self.opener.open(request) as response:
                return json.loads(response.read() or "null")
        except urllib.error.HTTPError as e:
            raise SystemExit(f"{method} {path}: {e.code} {e.read().decode()}") from e

    def get(self, path):
        return self.call("GET", path)
