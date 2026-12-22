"""Records what a seeded cloudipam answers to the demo visitor, for demo.js.

record.py <url> <data.json>
"""

import datetime
import json
import sys

from api import Session

# Answers demo.js returns as they are, or takes as its starting point.
FIXED = [
    "/v1/auth/session", "/v1/auth/providers", "/v1/auth/dashboard", "/v1/auth/mfa", "/v1/status", "/v1/alerts",
    "/v1/alert-silences", "/v1/settings", "/v1/iam/tokens", "/v1/iam/roles", "/v1/iam/permissions",
    "/v1/iam/policy?resource_kind=root", "/v1/hyperscalers?include_disabled=true", "/v1/stage-types", "/v1/subnet-types",
    "/readyz",
]


def main(base, target):
    session = Session(base, "demo@acme.example")
    now = datetime.datetime.now(datetime.timezone.utc)

    def stamp(ago=datetime.timedelta()):
        return (now - ago).strftime("%Y-%m-%dT%H:%M:%SZ")

    def children(kind, parents, child):
        return [x for p in parents for x in session.get(f"/v1/{kind}/{p['id']}/{child}?limit=500")["items"]]

    orgs = session.get("/v1/orgs?limit=500")["items"]
    blocks = children("orgs", orgs, "blocks")
    stages = children("blocks", blocks, "stages")
    subnetworks = children("stages", stages, "subnetworks")
    data = {
        "recorded_at": stamp(),
        "get": {path: session.get(path) for path in FIXED},
        "permissions": session.call("POST", "/v1/iam/test-permissions", {"resource": {"kind": "root"}})["permissions"],
        "orgs": orgs,
        "blocks": blocks,
        "stages": stages,
        "subnetworks": subnetworks,
        "secondary_ranges": children("subnetworks", subnetworks, "secondary-ranges"),
        "history": {x["id"]: session.get(f"/v1/{kind}/{x['id']}/capacity-history")
                    for kind, nodes in (("blocks", blocks), ("stages", stages)) for x in nodes},
        "audit": [session.get(f"/v1/audit/{e['id']}") for e in session.get("/v1/audit?limit=500")["items"]],
    }
    # The server has just started, so all its alerts begin now: give them different ages.
    for i, alert in enumerate(data["get"]["/v1/alerts"]):
        alert["startsAt"] = stamp(datetime.timedelta(hours=(31, 20, 20, 9, 1700)[i % 5], minutes=17 * i))
        alert["generatorURL"] = "/v1/alerts"
    with open(target, "w", encoding="utf-8") as f:
        json.dump(data, f, separators=(",", ":"))


main(*sys.argv[1:3])
