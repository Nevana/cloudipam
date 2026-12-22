# Get started with Docker Compose

This tutorial starts cloud-ipam on your computer, loads demo data and walks you
through your first allocation. It is for anyone who wants to try cloud-ipam in
about five minutes.

## Prerequisites

- Docker or nerdctl with Compose.
- `curl` and `jq` for the optional demo data.

## Start cloud-ipam

```sh
docker compose up --build -d          # PostgreSQL + ipam on http://localhost:8080
IPAM_ADMIN_PASSWORD=change-me-on-first-login ./scripts/seed-demo.sh   # optional demo data (curl + jq)
open http://localhost:8080
```

Sign in as `admin@cloud-ipam.local` with the password from `IPAM_ADMIN_PASSWORD`
(default `change-me-on-first-login`), then change it under your avatar →
*Settings* → *Security*. The demo seed also creates `alice@acme.test` (viewer on
one org) and
`bob@acme.test` (allocator on one stage via the `netops` group), both with
password `demo-password-123`.

The stack listens on `127.0.0.1` only, because it starts with a well-known admin
password. To reach it from another machine on purpose, set a strong
`IPAM_ADMIN_PASSWORD` first and start it with `IPAM_HTTP_BIND=0.0.0.0` (and
`IPAM_PUBLIC_URL` for the address people use).

## Make your first allocation

1. In the **Explorer**, open the org `eu.region.acme`, then the block
   `core-eu-1`, then the stage `dev`.
2. Create a subnetwork. Leave the mode on **auto**, type `/24` in the CIDR
   field, name it `my-first-subnet` and pick a type. cloud-ipam takes the
   lowest free `/24` in the stage.
3. Press **Create**. The new subnetwork appears under the stage, and the
   allocation bar of the stage shows the range as used.

## Next steps

- [Concepts: the hierarchy and the rules](../explanation/concepts.md)
- [Load your existing networks](../how-to/import-and-export.md)
- [Install on Kubernetes](../how-to/install-on-kubernetes.md)
- [Develop cloud-ipam](../contributing/development.md)
