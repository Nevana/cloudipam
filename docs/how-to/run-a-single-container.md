# Run a single container

This guide runs cloudipam as one container, without Kubernetes or Compose. It
is for small trials and for hosts that already run PostgreSQL.

## Prerequisites

- A PostgreSQL 17 database and a container engine.
- A cloudipam image: the command below uses a release image; the
  [releases page](https://github.com/Nevana/cloudipam/releases) lists the
  versions. To build it from a checkout instead, run
  `docker build -t cloudipam:local .` and use that name.

## Start the container

The image starts `ipamd` with no arguments, which serves the API, the UI and the
background work:

```sh
docker run --rm -p 8080:8080 \
  -e IPAM_DATABASE_URL='postgres://ipam:<password>@db.example.internal:5432/ipam?sslmode=require' \
  -e IPAM_PUBLIC_URL=http://localhost:8080 \
  -e IPAM_BOOTSTRAP_ADMIN_PASSWORD='<first password>' \
  ghcr.io/nevana/cloudipam:0.1.0-alpha.1
```

Open <http://localhost:8080> and sign in as `admin@cloudipam.local` (or set
`IPAM_BOOTSTRAP_ADMIN_EMAIL`). The image runs as a non-root user and applies
migrations at startup.

## Next steps

- [Configuration reference](../reference/configuration.md)
- [Install on Kubernetes](install-on-kubernetes.md)
- [Harden for a public deployment](harden-for-public-deployment.md)
