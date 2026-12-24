# Development

This page explains how to run cloudipam on your machine, test it and change it.
For installing it, see [Install on Kubernetes](../how-to/install-on-kubernetes.md).

Use `make` targets rather than invoking the toolchain by hand (`make` lists
them). Format Go with `make fmt`.

## Prerequisites

- Go (the version in `go.mod`).
- Docker, or nerdctl (the Makefile uses nerdctl when it is installed; set
  `CONTAINER=docker` to force Docker).
- GNU Make, `python3` for the end-to-end suites, `jq` and `curl` for the demo seed.
- Optional: `node` with Playwright for `make test-ui`, `helm` and `kind` for
  `make test-helm`, Rancher Desktop for `make k3s-up`.

## Run it locally

Two ways, both on <http://localhost:8080>. Run one at a time: they use the same
port.

```sh
make dev        # PostgreSQL in a container, ipamd natively with `go run`
make up         # the whole stack in containers (db and ipam)
```

`make dev` runs ipamd with `go run`, so after a code change stop it and run
`make run` again. `make up` rebuilds the image each time, so run it again after
a change.

Then load the demo estate and users, and sign in as `admin@cloudipam.local`
with `IPAM_ADMIN_PASSWORD` (default `change-me-on-first-login`):

```sh
make seed       # demo networks, orgs and users; the password is in IPAM_ADMIN_PASSWORD
```

Other targets:

| Target | What it does |
| --- | --- |
| `make db-up` | Start only PostgreSQL, published on `127.0.0.1:5432` |
| `make run` | Run ipamd natively against the Docker database (needs `db-up`) |
| `make migrate` | Apply pending migrations to the Docker database |
| `make db-shell` | Open `psql` in the database container |
| `make db-reset` | Delete the database volume and start an empty PostgreSQL |
| `make logs`, `make ps` | Follow container logs, show container status |
| `make down` | Stop all containers (keeps the database volume) |

### Run without Docker

```sh
go run ./cmd/ipamd                    # needs PostgreSQL; see Configuration
```

Point `IPAM_DATABASE_URL` at a PostgreSQL database; migrations run at startup.
See [Configuration](../reference/configuration.md).

## Make targets

The `Makefile` wraps the common tasks (`make` lists them). It uses `nerdctl`
when it is installed, otherwise Docker (set `CONTAINER=docker` to force Docker):

```sh
make dev        # PostgreSQL in a container, ipamd natively on :8080 (go run)
make up         # the full stack in containers
make seed       # demo data into the running server
make check      # gofmt, go vet, unit tests
make test-sql   # SQL invariants, each on a freshly migrated database
make test-e2e   # API, audit, import/export and IAM end-to-end suites, each on a fresh database
make k3s-up     # the Helm chart on Rancher Desktop's K3s, served through its Traefik Gateway
```

`make dev` and `make up` both listen on :8080; run one at a time. Docker Compose
(with nerdctl or Docker) is for local work and the test suites; to try the
Kubernetes deployment, use [`make k3s-up`](kubernetes-locally.md#rancher-desktop-k3s).

## Ports and parallel runs

Every port is configurable, and the defaults are shared by all local runs. To
run next to another checkout or agent, set the ports on every `make` call:

- `IPAM_DB_PORT` (default `5432`) for PostgreSQL.
- `IPAM_LISTEN_ADDR` (for example `:18080`) for a native `ipamd`.
- `IPAM_HTTP_PORT` (default `8080`) for the Docker stack.
- `COMPOSE_PROJECT_NAME` to keep containers, networks and volumes apart.

Use the same values for every target in a session (`db-up`, `dev`, `up`, `test-e2e`).

## Database migrations

- Never edit an existing migration in `migrations/`. Add a new numbered pair,
  `NNNN_name.up.sql` and `NNNN_name.down.sql`, and keep the down migration
  working.
- Migrations are embedded by `migrations/migrations.go` and applied at startup.
- Add or update SQL invariants in `test/sql/` when a change touches a rule the
  database enforces.
- Expand and contract: during a rolling update, pods of the previous release run
  against the new schema. Add tables and columns first, and drop or rename them
  only in a later release. `/readyz` on an old pod checks only its own embedded
  migrations, so it stays ready.

## Rules the code relies on

- The database enforces the address rules (overlap, containment, unique stage
  names per block; several stages may share a type). Do not move those checks
  into the application only.
- IPv4 and IPv6 are never added together. Capacity is reported as `capacity_by_family`.
- Every API change updates `api/openapi.yaml`. The server serves it at `/openapi.json`.
- Every new endpoint checks IAM access and is covered by a test in
  `test/e2e/iam_test.py` or the matching suite.

## Commits and releases

Commits follow [Conventional Commits
1.0.0](https://www.conventionalcommits.org/en/v1.0.0/) and releases follow
[Semantic Versioning 2.0.0](https://semver.org/) with git tags without a `v`
(`0.1.0`). Do not commit `bin/`, `dist/`, `shots/`, `.env` files or
`.claude/worktrees/`. See `AGENTS.md` for the full rules.

Changes that users notice go into [`CHANGELOG.md`](../../CHANGELOG.md) under
Unreleased, in the same pull request; the comment at its top has the rules. To
release, rename Unreleased to the version and date and merge that before the tag
is pushed: the release workflow publishes this section as the release notes.
Preview them with `scripts/release-notes.sh <version>`.

## Next steps

- [Tests](testing.md)
- [Test the Helm chart locally](kubernetes-locally.md)
