"""Fills an empty cloudipam with the sample networks of the browser demo.

seed.py <url> <admin password>
"""

import sys

from api import PASSWORD, Session

# org: (display name, hyperscaler, labels, blocks)
# block: (name, cidr, description, stages)
# stage: (type, prefix length, subnetworks)
# subnetwork: (name, type, prefix length, region, description, labels, secondary ranges)


def net(name, size, kind="internal", region=None, text="", labels=None, ranges=()):
    return name, kind, size, region, text, labels or {}, ranges


AWS, AZURE, GCP = "eu-central-1", "westeurope", "europe-west3"
ESTATE = {
    "aws.acme.internal": ("ACME on AWS", "aws", {"owner": "platform", "cost-center": "4711"}, [
        ("aws-main", "10.20.0.0/16", "Shared VPC range, eu-central-1", [
            ("prod", 18, [
                net("eks-nodes", 19, region=AWS, text="Worker nodes of the production cluster", labels={"team": "platform"},
                    ranges=[("pods", "100.64.0.0/14"), ("services", "100.68.0.0/20")]),
                *[net(f"public-{z}", 23, "inbound", AWS + z, "Load balancers") for z in "abc"],
                *[net(f"data-{z}", 22, region=AWS + z, text="Databases", labels={"team": "data"}) for z in "abc"],
            ]),
            ("int", 19, [
                *[net(n, 22, region=AWS, labels={"team": n}) for n in ("checkout", "billing", "search", "identity", "catalog")],
                net("reports", 22, region=AWS),
                net("gateway", 23, "inbound", AWS),
            ]),
            ("dev", 19, [net("sandbox", 22, region=AWS), net("preview", 23, region=AWS)]),
            ("shared", 20, [net("dns-resolvers", 26, region=AWS), net("bastion", 27, "inbound", AWS)]),
        ]),
        ("aws-v6", "fd00:20::/48", "", []),
    ]),
    "azure.acme.internal": ("ACME on Azure", "azure", {"owner": "corporate-it"}, [
        ("hub-westeurope", "10.40.0.0/17", "Hub and spoke, West Europe", [
            ("prod", 19, [net("aks-nodes", 21, region=AZURE), net("app-gateway", 24, "inbound", AZURE),
                          net("sql", 24, region=AZURE), net("erp", 22, region=AZURE)]),
            ("test", 20, [net("erp-test", 22, region=AZURE)]),
            ("dev", 20, [net("desktops", 22, region=AZURE)]),
        ]),
    ]),
    "gcp.acme.internal": ("ACME on Google Cloud", "gcp", {"owner": "data"}, [
        ("gcp-main", "10.60.0.0/17", "Data platform, europe-west3", [
            ("prod", 18, [net("gke-nodes", 20, region=GCP, ranges=[("pods", "100.80.0.0/14")]),
                          net("dataflow", 21, region=GCP, labels={"team": "data"}), net("cloud-nat", 24, "outbound", GCP)]),
            ("dev", 19, [net("notebooks", 23, region=GCP)]),
        ]),
    ]),
    "dc.acme.internal": ("ACME data centre", "onprem", {"owner": "corporate-it"}, [
        # prod is full on purpose, and dc-legacy overlaps aws-main: both raise an alert.
        ("dc-frankfurt", "10.80.0.0/18", "Data centre Frankfurt", [
            ("prod", 20, [net("vmware", 22), net("storage", 22), net("voip", 22), net("printers", 23), net("backup", 23)]),
            ("dev", 21, [net("lab", 23)]),
        ]),
        ("dc-legacy", "10.20.0.0/20", "Old range, still routed. Overlaps aws-main.", [("prod", 21, [net("mainframe", 24)])]),
    ]),
}


def main(base, admin_password):
    admin = Session(base, "admin@cloudipam.local", admin_password)
    ids = {
        name: admin.call("POST", "/v1/iam/users",
                         {"email": f"{name}@acme.example", "display_name": display, "password": PASSWORD})["id"]
        for name, display in (("lena", "Lena Vogt"), ("marco", "Marco Rossi"), ("demo", "Demo visitor"))
    }
    netops = admin.call("POST", "/v1/iam/groups", {
        "name": "netops", "display_name": "Network operations", "members": [ids["lena"], ids["marco"]]})["id"]
    # Visitors may read everything and work on subnetworks: demo.js answers exactly those writes.
    admin.call("PUT", "/v1/iam/policy", {"resource": {"kind": "root"}, "bindings": [
        {"role": "roles/ipam.owner", "members": [{"type": "group", "id": netops}]},
        {"role": "roles/ipam.allocator", "members": [{"type": "user", "id": ids["demo"]}]}]})

    people = [Session(base, f"{name}@acme.example") for name in ("marco", "lena", "lena")]
    count = 0

    def create(path, **body):  # in turns, so the activity log shows two people
        nonlocal count
        count += 1
        return people[count % 3].call("POST", path, body)["id"]

    for org_name, (display, hyperscaler, labels, blocks) in ESTATE.items():
        org = create("/v1/orgs", name=org_name, display_name=display, hyperscaler=hyperscaler, labels=labels)
        for block_name, cidr, text, stages in blocks:
            block = create(f"/v1/orgs/{org}/blocks", name=block_name, cidr=cidr, description=text)
            for stage_type, size, subnetworks in stages:
                stage = create(f"/v1/blocks/{block}/stages", stage_type=stage_type, prefix_length=size)
                for name, kind, length, region, about, tags, ranges in subnetworks:
                    subnetwork = create(f"/v1/stages/{stage}/subnetworks", name=name, subnet_type=kind,
                                        prefix_length=length, region=region, description=about, labels=tags)
                    for range_name, range_cidr in ranges:
                        create(f"/v1/subnetworks/{subnetwork}/secondary-ranges", name=range_name, kind=range_name, cidr=range_cidr)
    print(f"created {count} networks")


main(*sys.argv[1:3])
