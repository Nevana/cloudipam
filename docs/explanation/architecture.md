# Architecture

This page explains how cloud-ipam is built and how its parts work together. It
is for operators and contributors.

cloud-ipam is a single static Go binary (REST API, embedded UI, Prometheus
metrics, alert evaluation) on top of PostgreSQL. PostgreSQL enforces the address
rules itself, not just the application.

## Components and roles

One image runs in two roles, chosen by `IPAM_ROLE`. API pods serve requests.
Worker pods run the background jobs, and one of them leads through a PostgreSQL
advisory lock while the others stand by. PostgreSQL holds all state and enforces
the address rules.

```mermaid
flowchart LR
    user["Browser or API client"]
    idp["Identity provider<br/>Google, Entra ID, generic OIDC"]
    prom["Prometheus"]
    am["Alertmanager"]
    siem["Elastic or Splunk"]
    bucket["Object storage"]

    subgraph ipamd["ipamd: one image, one binary"]
        api["Web role<br/>IPAM_ROLE=web or all<br/>REST API, UI, /metrics"]
        worker["Worker role<br/>IPAM_ROLE=all or worker<br/>one leader, others stand by"]
    end

    migrate["migrate Job<br/>pre-install, pre-upgrade"]
    backup["backup CronJob<br/>pg_dump"]
    pg[("PostgreSQL 17<br/>address rules, audit triggers,<br/>advisory lock, stored evaluation")]

    user -->|"HTTPS via Gateway"| api
    user -->|"OIDC sign-in"| idp
    api -->|"OIDC callback"| idp
    api --> pg
    worker --> pg
    migrate --> pg
    backup --> pg
    backup --> bucket
    worker -->|"alerts"| am
    worker -->|"audit export"| siem
    prom -->|"scrape /metrics"| api
    prom -->|"scrape /metrics"| worker
```

### Components

Components are grouped by where they run. The chart deploys the cloud-ipam
workloads; the other groups are services you run or already have.

#### cloud-ipam workloads (`ipamd`)

One image, two roles, set by `IPAM_ROLE`. See [Roles](#roles).

| Component                       | What it does                                                                                                                                                                                                                                             | Kind                                                                                |
|---------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|-------------------------------------------------------------------------------------|
| **API** (role `API`)            | Serves the REST API, the embedded UI and `/metrics`. Checks IAM on every request and writes to PostgreSQL. Stateless, so it scales out.                                                                                                                  | Deployment, 2 to 6 pods by default, behind a Service and a HorizontalPodAutoscaler. |
| **Worker** (role `Worker`)      | Runs the background jobs on one leader pod at a time, chosen by a PostgreSQL advisory lock: evaluates capacity and overlap alerts, pushes firing alerts to Alertmanager, ships audit events to Elastic or Splunk, runs housekeeping and audit retention. | Deployment, 2 pods by default. Only the leader does work; the other stands by.      |
| **`migrate` Job**               | Runs `ipamd migrate` before each install and upgrade. Applies the pending SQL migrations and exits.                                                                                                                                                      | Job, Helm pre-install and pre-upgrade hook, runs to completion.                     |
| **`backup-before-upgrade` Job** | Takes a `pg_dump` before each upgrade. If the dump fails, the upgrade stops.                                                                                                                                                                             | Job, Helm pre-upgrade hook.                                                         |
| **`backup` CronJob**            | Runs hourly. Takes a `pg_dump` of the database and uploads it to the bucket.                                                                                                                                                                             | CronJob.                                                                            |
| **`restore-check` CronJob**     | Runs weekly. Restores the newest dump to a scratch database to test it.                                                                                                                                                                                  | CronJob.                                                                            |

#### Data

| Component                 | What it does                                                                                                                                                            | Kind                                                                    |
|---------------------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------------------|-------------------------------------------------------------------------|
| **PostgreSQL 17**         | The only state store. Holds all data, enforces the address rules, writes the audit trail through triggers, stores the latest alert evaluation and counts failed logins. | Not part of the chart. A managed database or a CloudNativePG `Cluster`. |
| **Object storage bucket** | Receives the database dumps from the backup CronJob, and optional YAML exports.                                                                                         | External: S3, GCS or Azure Blob.                                        |

#### External services

| Component                 | What it does                                                                                                                 | Kind                                               |
|---------------------------|------------------------------------------------------------------------------------------------------------------------------|----------------------------------------------------|
| **Browser or API client** | Calls the API and the web UI over HTTPS, through the Gateway.                                                                | External client.                                   |
| **Identity provider**     | Handles sign-in (Google, Entra ID, generic OIDC). cloud-ipam receives the login callback and never stores the client secret. | External service.                                  |
| **Prometheus**            | Scrapes `/metrics` from API and worker pods.                                                                                 | External. The chart ships a ServiceMonitor for it. |
| **Alertmanager**          | Receives the alerts the worker pushes and routes them to on-call.                                                            | External service.                                  |
| **Elastic or Splunk**     | Receives the audit events the worker exports.                                                                                | External service.                                  |

### Roles

`IPAM_ROLE` decides what an `ipamd` process does: `all` runs the API and the
worker (Compose, single pod), `web` runs the API only, and `worker` runs the
worker only (the Helm worker Deployment).

## Worker failover

Every worker replica tries `pg_try_advisory_lock` every 5 seconds on a
connection of its own. The holder runs the workers and pings that connection
every 5 seconds. When the leader stops or its pod dies, its session ends,
PostgreSQL releases the lock, and a standby takes over within about 10 seconds.
If the network between the leader and the database breaks, the old leader stops
its work when its ping fails, but the server holds the lock until it notices the
dead session through TCP keepalives (`tcp_keepalives_idle`, often 2 hours by
default). Lower that setting if failover must be quick. It resumes from the
stored evaluation (alert start times survive) and from the shared log export
cursor. Rolling updates therefore need no `Recreate`. A transaction-mode pooler
breaks session locks, so the workers must reach PostgreSQL directly (see
[Database connections](../how-to/install-on-kubernetes.md#database-connections)).

## Evaluation and replicas

The leading worker (one replica with `IPAM_ROLE=all` or `worker`, elected
through an advisory lock) evaluates alerts at wall-clock multiples of the
interval and stores the result in the database. Every other replica reloads that
result every 5 seconds, so all of them serve the same status. Each `/v1/status`
response names the evaluating replica and its evaluation time. The capacity,
evaluator and log export gauges come from the leader only; a replica that loses
the lead drops them. `IpamAlertEvaluatorMissing` fires when no replica reports
an evaluation. A changed alert interval only applies after the current
evaluation sleep ends.

## Request flow

`httpapi` routes and authenticates the request and attaches a request id;
`service` authorizes through `iam`, applies the business rules inside one
transaction, and calls `repository/postgres`, which maps constraint violations
to error codes. Database triggers write the audit event in the same transaction.

## Decisions worth knowing

- Rules live in the database as well as the service (see [Concepts](concepts.md#how-the-rules-are-enforced)).
- Secrets are referenced by environment variable name and never stored.
- Of the replicas with `IPAM_ROLE=all|worker`, the one holding the leader
  advisory lock (`internal/leader`) evaluates alerts, exports the audit log and
  runs housekeeping; it stores each evaluation in `ipam.evaluation`, which every
  other replica serves. The log export cursor lives in the database too, so a
  new leader continues where the old one stopped.
- Migrations ship inside the binary.
- Login throttling is in PostgreSQL (`ipam.login_failures`), so it holds across
  replicas.

## Next steps

- [Concepts](concepts.md)
- [Project layout](../contributing/project-layout.md)
- [Helm chart reference](../reference/helm-chart.md)
