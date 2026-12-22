# Run a single container

This guide runs cloud-ipam as one container, without Kubernetes or Compose. It
is for small trials and for hosts that already run PostgreSQL.

## Prerequisites

- A PostgreSQL 17 database and a container engine.
- A cloud-ipam image: build it from a checkout of the repository with
  `docker build -t cloud-ipam:local .`, or use a release image
  (`ghcr.io/nevana/cloud-ipam:<version>`) from the
  [releases page](https://github.com/Nevana/cloudipam/releases) once there is
  one.

## Start the container

The image starts `ipamd` with no arguments, which serves the API, the UI and the
background work:

```sh
docker run --rm -p 8080:8080 \
  -e IPAM_DATABASE_URL='postgres://ipam:<password>@db.example.internal:5432/ipam?sslmode=require' \
  -e IPAM_PUBLIC_URL=http://localhost:8080 \
  -e IPAM_BOOTSTRAP_ADMIN_PASSWORD='<first password>' \
  cloud-ipam:local
```

Open <http://localhost:8080> and sign in as `admin@cloud-ipam.local` (or set
`IPAM_BOOTSTRAP_ADMIN_EMAIL`). The image runs as a non-root user and applies
migrations at startup.

## Next steps

- [Configuration reference](../reference/configuration.md)
- [Install on Kubernetes](install-on-kubernetes.md)
