# Project layout

This page maps the repository: which directory holds what. It is for
contributors.

## Packages and directories

```text
api/openapi.yaml               the contract (OpenAPI 3.1), also served at /openapi.yaml
migrations/                    SQL migrations, embedded and applied at startup
cmd/ipamd/                     entrypoint: serve | migrate | healthcheck | reset-password; picks the role from IPAM_ROLE
internal/cidr/                 pure prefix math: canonical form, containment, free-space search
internal/domain/               entities, inputs, error codes, field validation
internal/repository/postgres/  SQL access; maps constraint violations to error codes
internal/service/              business rules, auto-allocation, transactions (authorized via IAM)
internal/transfer/             import/export formats: YAML, JSON and CSV to one list of items
internal/iam/                  roles, bindings, inheritance, users, groups, providers, sign-in flows
internal/auth/                 argon2id passwords, tokens, OIDC client
internal/httpapi/              routing, RFC 9457 problems, middleware, probes
internal/alerting/             capacity / overlap alerts, stored evaluation (leader writes, others read), Alertmanager push
internal/leader/               advisory-lock leader election for the background work
internal/logexport/            audit log shipping to Elastic and Splunk
internal/webhook/              Slack, Teams, signed JSON and email notifications
internal/mail/                 plain-text mail through the operator's SMTP server
internal/metrics/              Prometheus registry and DB pool collector
internal/migrate/              embedded migrations: load, apply, count pending
internal/reqctx/               request id and actor carried in the context
web/static/                    vanilla HTML/CSS/JS UI (embedded)
demo/                          the browser demo at demo.cloudipam.dev: the web UI with recorded sample data
deploy/helm/cloudipam/        the Helm chart (API, worker, jobs, monitoring, network policies)
test/alertmanager/            Alertmanager config for make test-integrations
scripts/                       e2e runner, demo seed, backup and Helm test scripts
test/                          SQL invariants, end-to-end suites, Helm test values, fake OIDC provider
```

For a diagram of the components and how they talk, see [Architecture](../explanation/architecture.md#components-and-roles).

## Next steps

- [Architecture](../explanation/architecture.md)
- [Development](development.md)
