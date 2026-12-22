# Get started with Docker Compose

This tutorial starts cloud-ipam on your computer, loads demo data and walks you
through your first allocation. It is for anyone who wants to try cloud-ipam in
about five minutes.

## Prerequisites

- Git.
- Docker or nerdctl with Compose.
- `curl` and `jq` for the demo data.

## Start cloud-ipam

1. Get the code and start PostgreSQL and cloud-ipam. The first start builds the
   image, so it takes a few minutes:

   ```sh
   git clone https://github.com/Nevana/cloudipam.git
   cd cloudipam
   docker compose up --build -d
   ```

2. Load the demo data, which the steps below use:

   ```sh
   IPAM_ADMIN_PASSWORD=change-me-on-first-login ./scripts/seed-demo.sh
   ```

3. Open <http://localhost:8080> and sign in as `admin@cloud-ipam.local` with the
   password `change-me-on-first-login`. Change it under your avatar →
   *Settings* → *Security*.

To choose the first password yourself, set `IPAM_ADMIN_PASSWORD` before the
first start and use the same value for the demo data.

The demo data also creates two users to try out access control, both with the
password `demo-password-123`: `alice@acme.test` can view one org, and
`bob@acme.test` can allocate in one stage through the group `netops`.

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

## Clean up

`docker compose down` stops cloud-ipam and keeps your data. To delete the data
too, run `docker compose down --volumes`.

## Next steps

- [Concepts: the hierarchy and the rules](../explanation/concepts.md)
- [Load your existing networks](../how-to/import-and-export.md)
- [Install on Kubernetes](../how-to/install-on-kubernetes.md)
- [Develop cloud-ipam](../contributing/development.md)
