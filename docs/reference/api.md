# API

This page describes how to authenticate against the cloudipam REST API and
lists its main endpoints.

The full contract is [`api/openapi.yaml`](../../api/openapi.yaml) (OpenAPI 3.1).
The server serves it at `/openapi.yaml` and, for tools without a YAML parser,
at `/openapi.json`. Errors are RFC 9457 problems with a stable error code (see
[Concepts](../explanation/concepts.md#how-the-rules-are-enforced)).

## Authentication

Browser sessions use a cookie (Secure when `IPAM_PUBLIC_URL` is `https://…`).
Automation uses API tokens: `Authorization: Bearer ipam_t_…` (see
[API tokens](../how-to/automate-with-tokens.md#api-tokens)). `/metrics` can be
protected with `IPAM_METRICS_TOKEN`.

`GET /v1/auth/me` returns the signed-in user, or `401`. `GET /v1/auth/session`
returns the same, but `204` when no one is signed in, so a page can check
without an error.

## Highlights

- CRUD for orgs, blocks, stages, subnetworks, secondary ranges, hyperscalers,
  stage types, subnet types, and settings.
- List endpoints (orgs, blocks, stages, subnetworks, secondary ranges) filter by
  label: `?label=team=payments,env!=dev,owner` (all terms must match; `env!=dev`
  also matches nodes without the label; a bare key means the label exists).
  Blocks, stages and subnetworks also take `family=ipv4|ipv6`, stages
  `stage_type`, subnetworks `region`. Filters run in the database before the
  page limit, using GIN indexes on `labels`. An invalid selector, or a filter
  the list does not have, returns `400`.
- `POST …/stages` and `POST …/subnetworks` take `{"prefix_length": 22}` for
  auto-allocation.
- Stages have a `name`, unique in the block; `POST …/stages` without one names
  the stage after its type, or `<type>-2`, `<type>-3` … when that name is taken.
- `GET /v1/blocks/{id}/next-available?prefix_length=20&count=3` returns free
  prefixes.
- `GET /v1/blocks/{id}/capacity-history?from=2027-01-01&to=2027-03-31` (and the
  same for stages) returns the daily allocation and the forecast
  ([Metrics and alerts](metrics-and-alerts.md)).
- `POST /v1/validate/cidr` is a dry run with exactly the same rules as a write.
  The UI calls it on every keystroke.
- `GET /v1/lookup?q=10.0.4.17` shows where an address lives in every org that
  contains it.
- `GET /v1/search?q=payments` finds orgs, blocks, stages, subnetworks and
  secondary ranges by a part of their name or the start of their CIDR.
- `GET /v1/tree?depth=5` returns the whole hierarchy with capacity on each node.
  It loads the whole estate in one call, which is fine for thousands of nodes.
  For larger estates, `GET /v1/tree?parent=block:<id>` returns only the children
  of one node (`depth` levels, default 1) and reads only that node's subtree;
  `child_count` on each node tells a client whether to show an expand arrow.
- `GET /v1/status` returns your capacity overview: org lines per address family,
  the 10 blocks and stages closest to full per family, and your alerts, all
  scoped by IAM and read from the last alert evaluation, so it always agrees
  with `/v1/alerts`.
- `GET /v1/alerts` returns alerts in Alertmanager v2 format (see
  [Metrics and alerts](metrics-and-alerts.md)); `?silenced=include|only` adds
  the silenced ones. Each alert names its nodes in `target`.
- `GET|POST /v1/alert-silences`, `GET|PATCH|DELETE /v1/alert-silences/{id}`
  manage alert silences; `PATCH` and `DELETE` take `If-Match`.
- `POST /v1/import`, `GET /v1/import/{id}`, `GET /v1/export` (see [Import and
  export](../how-to/import-and-export.md)).
- `GET /v1/audit`, `GET /v1/audit/{id}`, `GET /v1/audit/export` (see
  [Audit model](../explanation/audit-model.md)).
- `GET`/`PATCH /v1/settings`, `POST
  /v1/settings/integrations/{integration}/test` (test a saved Alertmanager,
  Elastic or Splunk connection), `POST /v1/iam/tokens`.
- `GET`/`PUT /v1/iam/policy` (bindings on a resource, and the ones it inherits),
  `POST /v1/iam/test-permissions` (which of the given permissions you hold on a
  resource; the UI uses it to enable actions).
- `GET`/`PUT /v1/auth/dashboard`: your saved dashboard layout ([Web
  UI](web-ui.md#dashboard)).
- Probes and metrics sit outside `/v1`: `GET /healthz` (liveness), `GET /readyz`
  (database reachable and no pending migrations), `GET /metrics` (Prometheus,
  optionally behind `IPAM_METRICS_TOKEN`).
- Writes support optimistic concurrency: send `If-Match: "<revision>"`, and a
  stale revision gets `412`.
- Capacity is returned as `capacity_by_family: {ipv4, ipv6}` on orgs; every
  `Capacity` carries `family`. `capacity` is optional on nodes you can see only
  as ancestors of a grant (`"limited": true`).

## API reference in the UI

The **API** tab (`g o`) renders the OpenAPI contract: every endpoint grouped by
tag with its parameters, request and response schemas and a ready-to-copy `curl`
line, every component schema with its fields and the endpoints that use it, and
downloads of the spec. Links such as `/api/op/createOrg` or `/api/schema/Org`
open one entry.

## Next steps

- [Command line reference](cli.md)
- [Automate with API tokens](../how-to/automate-with-tokens.md)
