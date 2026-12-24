# Agent instructions

## Git

- SemVer, tags `X.Y.Z` without a `v`; create or push tags only when asked for a
  release.
- Conventional Commits (enforced by commitlint); mark breaking changes with `!`.
  One logical change per commit. Run `make lint-commits` before pushing.
- Add changes that users notice to `CHANGELOG.md` under Unreleased, in the same
  pull request, following the comment at its top. The release workflow publishes
  the section of a version as its release notes.
- Do not rewrite pushed shared commits unless asked.

## Issues

- Planned work lives in GitHub issues, not in files.
- Every issue follows the forms in `.github/ISSUE_TEMPLATE/`, also when it is
  created through the API, which skips them: a title like a Conventional Commit
  and the form's field labels as `###` headings, in the same order. Leave out
  optional sections that would be empty.
- When closing an issue, tick the criteria that were checked and say which were
  not.
- Each open issue gets exactly one `priority: high|medium|low` label (none if
  `on hold`) and milestone `next` or `backlog` (`on hold` is always `backlog`).
  Do not work on `on hold` issues unless asked.
- Name dependencies in the body (`Blocked by #11`).
- Also label each issue with its type (`bug`, `enhancement`, `documentation`,
  `accessibility`) and `human test` when a person must check it by hand. Check
  `gh label list` first.

## Build and test

- Use `make` targets, not the toolchain by hand (`make fmt` for Go).
- After changing code or config run `make lint`; fix findings or add a reasoned
  exception to the tool's config. `make lint-tools` lists missing linters:
  install them yourself.
- After changing the Helm chart (`values.yaml`, `# @schema` annotations,
  `deploy/helm/cloudipam/schema/*.json`) run `make helm-schema` and commit the
  regenerated `values.schema.json`; never edit it by hand. `make lint` fails
  when it is out of date.
- Run tests once, at the end: `make check`, plus `make test-godb` (Go with
  database), `make test-sql` (migrations, SQL), `make test-e2e` (API, IAM,
  audit, import/export), `make test-ui` (UI). If a suite cannot run here, say
  so; never claim it passed.
- After editing `*.md` run `markdownlint-cli2 --fix <file>`. Keep inline HTML,
  silence `MD033` with `<!-- markdownlint-disable-next-line MD033 -->`.

## Parallel instances

Other agents may share the machine. Before starting containers or the server:

- Pick free ports (`lsof -iTCP:<port> -sTCP:LISTEN`), never the defaults
  `8080`, `5432`, `9090`, `9093`, `3000`.
- Pass the same `IPAM_DB_PORT`, `IPAM_LISTEN_ADDR` (e.g. `:18080`) and, for
  Docker, `IPAM_HTTP_PORT` to every `make` call, plus a unique
  `COMPOSE_PROJECT_NAME`.
- If a port is hardcoded, make it an environment variable with a default.
- `make dev` and `make up` both use :8080: never together.
- When done, `make down` only your own containers.

## Migrations

- Never edit an existing migration. Add `NNNN_name.up.sql` and a working
  `NNNN_name.down.sql`.
- Add or update invariants in `test/sql/` when a change touches a database rule.

## Rules the code relies on

- The database enforces the address rules (overlap, containment, unique stage
  names per block). Never move them into the application only.
- Never add IPv4 and IPv6 together; report `capacity_by_family`.
- Every API change updates `api/openapi.yaml`.
- Every new endpoint checks IAM access and has a test in
  `test/e2e/iam_test.py` or the matching suite.
- The runtime image is distroless, non-root, no shell: add nothing that needs one.

## Frontend

- Every `web/` change must also work on phones; desktop (>860px) must not
  change unless asked.
- Check each changed screen at 390×844 and 360×740 with touch emulation, plus
  landscape: no sideways scroll, tap targets ≥ 40×40px, inputs ≥ 16px text, no
  overlap. Extend the phone checks in `test/e2e/ui_test.js` for new screens.
- After every `web/` change also bring the browser demo in line, in the same
  pull request: run `make demo`, open the changed screens in `demo/dist` and
  adapt `demo/demo.js` (API answers), `demo/seed.py` (sample data) and the
  "You can" / "Not in the demo" lists in `demo/build.py` where needed. See
  [docs/contributing/demo.md](docs/contributing/demo.md).

## Ponytail

- Run `/ponytail` when you start writing code, `/ponytail-review` once when the
  change is complete, before the final tests.
- Never cut validation at trust boundaries, data-loss error handling or
  security checks.
- End the final message with one or two lines on what you skipped or did not
  check.
