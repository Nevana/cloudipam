# Install on Kubernetes

This guide installs cloudipam on Kubernetes with the Helm chart, from a
database and Secrets to a signed-in admin. It is for platform engineers who run
the service.

## Prerequisites

- Kubernetes with Helm 3.
- A PostgreSQL 17 database that the cluster reaches directly: managed (Cloud
  SQL, RDS, Azure Flexible Server) or a CloudNativePG `Cluster`. Do not put a
  transaction-mode pooler in front of it.
- An `ipamd` image your cluster can pull: a release image such as
  `ghcr.io/nevana/cloudipam:<version>`, or your own build (`make image`) pushed
  to your registry.

## Quick install

The chart in [`deploy/helm/cloudipam`](../../deploy/helm/cloudipam) runs
cloudipam from the `ipamd` image. The chart never holds secret values, so
put the database URL in a Secret first:

```sh
kubectl create namespace ipam
kubectl -n ipam create secret generic ipam-db \
  --from-literal=DATABASE_URL='postgres://ipam:<password>@db.example.internal:5432/ipam?sslmode=require'

helm upgrade --install ipam deploy/helm/cloudipam -n ipam \
  --set publicURL=https://ipam.example.com \
  --set image.tag=0.1.0-alpha.6 \
  --set backup.target.bucket=acme-ipam-backups
helm test ipam -n ipam
```

To install a released chart instead of the repository copy, use the OCI chart
with the same values, after you verify its signature (see
[Verify a release](verify-a-release.md#verify-signatures-and-the-sbom)):

```sh
helm upgrade --install ipam oci://ghcr.io/nevana/charts/cloudipam \
  --version 0.1.0-alpha.6 -n ipam
```

Pass `image.digest=sha256:...` instead of `image.tag` to pin the image by
digest. The chart runs a migration Job before each install and upgrade. Expose
the UI with `gateway.enabled`. Backups need a second
Secret, `ipam-backup-db`, holding a `pg_read_all_data` role; to skip backups,
set `--set backup.enabled=false`.

Sign in as `admin@example.com` (the chart's `bootstrapAdmin.email`). Without
`bootstrapAdmin.existingSecret`, the api pod logs a generated password once:
`kubectl -n ipam logs deploy/ipam-api`.

## Prepare secrets for production

1. Create the Secrets. The chart only names them; create them by hand, with
   External Secrets Operator or with Sealed Secrets.

   | Secret | Key | Used by |
   | --- | --- | --- |
   | `ipam-db` | `DATABASE_URL` | api, worker, migrate (the application role) |
   | `ipam-backup-db` | `DATABASE_URL` | backup (a role with `pg_read_all_data`) |
   | `ipam-restore-check-db` | `DATABASE_URL` | restore-check (see below) |
   | `ipam-backup-token` | `IPAM_BACKUP_TOKEN` | export job, if enabled |
   | `bootstrapAdmin.existingSecret` | `IPAM_BOOTSTRAP_ADMIN_PASSWORD` | api; without it, the api logs a generated password once |
   | `metrics.tokenSecret` | `IPAM_METRICS_TOKEN` | api, worker and the ServiceMonitor |
   | `mfa.keySecret` | `IPAM_MFA_KEY` | api; seals two-factor secrets ([Configure sign-in](configure-sign-in.md#two-factor-sign-in)) |

   OIDC client secrets, log export tokens and webhook URLs and signing secrets
   go into `extraEnv` (api and worker pods) as ordinary Kubernetes env entries:
   `{name: IPAM_OIDC_ENTRA_SECRET, valueFrom: {secretKeyRef: {name: ipam-oidc,
   key: entra}}}`.
   The settings in the UI hold only the variable's name.

   With External Secrets Operator, pass the ExternalSecrets through
   `extraObjects`:

   ```yaml
   extraObjects:
     - apiVersion: external-secrets.io/v1
       kind: ExternalSecret
       metadata:
         name: ipam-db
         annotations:
           helm.sh/hook: pre-install,pre-upgrade
           helm.sh/hook-weight: "-10"
           helm.sh/hook-delete-policy: before-hook-creation
       spec:
         secretStoreRef: {name: vault, kind: ClusterSecretStore}
         target: {name: ipam-db, creationPolicy: Orphan}
         data: [{secretKey: DATABASE_URL, remoteRef: {key: cloudipam/db, property: url}}]
   ```

   As `pre-install,pre-upgrade` hooks the Secrets exist before the migrate Job
   starts, and `creationPolicy: Orphan` keeps the Secret when Helm re-creates
   the hook on every upgrade. `helm uninstall` leaves the ExternalSecrets and
   Secrets in place; delete them by hand.
2. Install as under [Quick install](#quick-install), with
   `--create-namespace`, `--set image.digest=sha256:...` instead of
   `image.tag`, and `--set strict=true`. With `strict`, the render fails unless
   `publicURL` is an https URL other than the example, and `trustedProxies`,
   `mfa.keySecret`, `metrics.tokenSecret` and `bootstrapAdmin.existingSecret`
   are set. Without it, the defaults install with no two-factor sign-in, an
   open `/metrics`, a generated admin password in the log and a per-email-only
   sign-in limit.

   See `values.yaml` for every option. `values.schema.json` rejects bad values
   before anything is applied.

Label the namespace `pod-security.kubernetes.io/enforce: restricted`. Every pod
already meets that profile: non-root numeric UID, read-only root filesystem, no
capabilities, `RuntimeDefault` seccomp. No pod mounts a service account token.

## Run a single pod

Single mode runs one pod that serves the API and does the background work (alert
evaluation, audit export, housekeeping). It is the smallest install and suits a
single team or a trial:

```sh
helm upgrade --install ipam deploy/helm/cloudipam -n ipam \
  --set publicURL=https://ipam.example.com \
  --set image.tag=0.1.0-alpha.6 \
  --set backup.target.bucket=acme-ipam-backups \
  --set worker.enabled=false \
  --set api.autoscaling.enabled=false \
  --set api.replicas=1
```

`worker.enabled=false` removes the worker Deployment, and the api pod runs with
`IPAM_ROLE=all`. A single pod has no failover: a restart stops the API and the
background work until the pod is back. The default install runs 2 to 6 api pods
and 2 worker replicas; see [Architecture](../explanation/architecture.md) for
the roles, [Network policies](#network-policies), [Back up and
restore](back-up-and-restore.md) and [Upgrade and roll back](upgrade.md).

## Exposing the UI and API

Set `gateway.enabled` for a Gateway API `HTTPRoute` (`gateway.networking.k8s.io/v1`):

```yaml
gateway:
  enabled: true
  parentRefs: [{name: public-gw, namespace: gateway, sectionName: https}]
  timeouts: {request: 120s} # large imports and exports
```

The hostname defaults to the host of `publicURL`. The Gateway's namespace must
allow routes from this namespace (`allowedRoutes`), and the Gateway's pods need
ingress to the api (add them to `networkPolicy.apiFrom`).

To leave shared Gateways alone, let the chart create a Gateway of its own in
the release namespace (`gateway.create`). It gets one listener per hostname and
admits routes from its own namespace only; the HTTPRoute attaches to it and
`parentRefs` is ignored:

```yaml
gateway:
  enabled: true
  create:
    enabled: true
    className: traefik # your GatewayClass
    protocol: HTTPS    # or HTTP
    port: 443          # the controller's listener port (Traefik: the entrypoint's port)
    certificateRefs: [{name: ipam-tls}] # Secrets in the release namespace
```

The chart does not create the certificate. Point `certificateRefs` at a Secret
that a cert-manager `Certificate` fills (in `extraObjects`, or with
cert-manager's Gateway support through `gateway.create.annotations`).

Set `trustedProxies` to the CIDRs of the Gateway pods. Without it the
sign-in limit counts per email only and anyone who knows an email can lock that
account out for 10 minutes; ipamd logs a warning at startup. See
[Access model](../explanation/access-model.md#login-throttling).

## Settings managed by the deployment

Two values become `IPAM_MANAGED_SETTINGS`. `settings` holds the common
settings as typed keys, which `values.schema.json` checks (types and ranges)
before anything is applied:

```yaml
settings:
  utilizationWarningThreshold: 0.8   # > 0 and < 1
  utilizationCriticalThreshold: 0.9  # above the warning threshold, at most 1
  alertEvalIntervalSeconds: 60       # 10 to 3600
  auditRetentionDays: 365            # 0 keeps events forever
  trashRetentionDays: 30             # 0 deletes at once
  reuseDelayDays: 0                  # days before the range of a deleted subnetwork is auto-allocated again
  capacityExhaustionAlertDays: 30    # 0 turns the forecast alert off
  inviteValidHours: 24               # how long invitations by mail work
  acceptedOverlapRanges: []          # overlaps between orgs inside these raise no alert
  secondaryRangeOverlap: warn        # or reject: overlaps with other subnetworks of the block
  protectNewBlocks: true
  requireMfaLocalAdmins: true
  webhookAllowPrivateTargets: false
  dashboardDefaultLayout:            # what users without their own layout see
    - {panel: Closest to full, x: 0, "y": 0, w: 12, h: 8}
    - {panel: Alerts, x: 0, "y": 8, w: 6, h: 9}
```

`dashboardDefaultLayout` must name the UI's panels ([Web UI →
Dashboard](../reference/web-ui.md#dashboard)): a typo fails `helm install`.
Quote the key `"y"`: unquoted, YAML reads `y` as `true`.
Users who saved their own layout keep it across `helm upgrade`; the others, and
anyone who presses "Reset layout", get the new default.

`managedSettings` takes any field of `PATCH /v1/settings` under its API name;
the schema lists the allowed names, so a typo fails `helm install`, not the
pods. It wins when a key is in both:

```yaml
managedSettings:
  alertmanager_url: http://alertmanager-operated.monitoring.svc:9093
  splunk_hec_url: https://splunk.example.com:8088
  splunk_token_env: IPAM_LOG_EXPORT_SPLUNK_TOKEN
  webhooks:
    - {name: ops-slack, kind: slack, url_env: IPAM_WEBHOOK_SLACK_URL, events: [alert.firing, alert.resolved], enabled: true}
    - {name: siem, kind: json, url_env: IPAM_WEBHOOK_SIEM_URL, secret_env: IPAM_WEBHOOK_SIEM_SECRET, enabled: true}
extraEnv:
  - {name: IPAM_LOG_EXPORT_SPLUNK_TOKEN, valueFrom: {secretKeyRef: {name: ipam-splunk, key: token}}}
  - {name: IPAM_WEBHOOK_SLACK_URL, valueFrom: {secretKeyRef: {name: ipam-webhooks, key: slack}}}
  - {name: IPAM_WEBHOOK_SIEM_URL, valueFrom: {secretKeyRef: {name: ipam-webhooks, key: siem-url}}}
  - {name: IPAM_WEBHOOK_SIEM_SECRET, valueFrom: {secretKeyRef: {name: ipam-webhooks, key: siem-secret}}}
```

`webhooks` replaces the whole list of targets: targets not in it are deleted.
Slack and Teams URLs are secrets, so they stay in `extraEnv`; the
target only names the variable. See [Webhooks](set-up-webhooks.md).

Every pod applies them at startup, as `system:deployment`, and writes only what
differs, so the audit log shows real changes. The UI shows those fields
read-only, marked "managed by the deployment", and the API refuses to change
them. **Test connection** and a webhook's **Test** still work. Fields you leave
out stay editable in the UI, except the Integrations settings (Alertmanager,
Elastic, Splunk and their export pace): the chart always owns those, so set them
under `managedSettings`. A field you remove from the values keeps its last value
and becomes editable again.

The rules that tie fields together (the warning threshold below the critical
one, a Splunk URL needs a token variable) are checked by ipamd at startup: a
pod with a bad combination does not start, and the old pods keep serving.

## Identity and access managed by the deployment

`iam.identityProviders`, `iam.groups` and `iam.serviceAccounts` declare sign-in
providers, IdP group mappings with the roles they grant at the root, and
service accounts with a token from a Secret. The chart passes them to the api
pods as `IPAM_MANAGED_IAM`; they are read-only in the UI and API. See [Manage
sign-in from the deployment](configure-sign-in.md#manage-sign-in-from-the-deployment),
which also covers replacing the bootstrap admin.

The daily export (`backup.export`) needs the token of a read-only identity.
Declare it, so the export works from the first install:

```sh
kubectl -n ipam create secret generic ipam-backup-token \
  --from-literal=IPAM_BACKUP_TOKEN="ipam_t_$(openssl rand -base64 32 | tr '+/' '-_' | tr -d '=')"
```

```yaml
iam:
  serviceAccounts:
    - {name: sa-backup, roles: [roles/ipam.viewer], tokenSecret: {secret: ipam-backup-token, key: IPAM_BACKUP_TOKEN}}
backup:
  export: {enabled: true, tokenSecret: ipam-backup-token}
```

The api pods read the token (32 to 512 characters) as `IPAM_SA_TOKEN_SA_BACKUP`
and store only its hash. A new value in the Secret replaces the token at the
next rollout (`kubectl rollout restart deploy/ipam-api`); the old one stops
working. The token cannot be revoked in the UI; rotate the Secret instead.

What stays in the UI: hyperscalers, stage and subnet types, custom roles,
users, manual group members and bindings below the root are data, not
deployment settings, and the chart does not seed or own them. They live in the
database, so the backups and the export cover them. A managed group may name a
custom role, which must then exist before the pods start.

## Trust an internal CA

The image is distroless and has no shell, so a CA bundle cannot be installed
into it. Mount the bundle with `extraVolumes` and `extraVolumeMounts` instead,
and point Go's TLS stack at it. `SSL_CERT_DIR` adds the certificates in that
directory to the system roots; `SSL_CERT_FILE` replaces the system bundle, so
the file must then hold the public roots too (Google, Entra ID).

```sh
kubectl -n ipam create configmap corp-ca --from-file=corp-ca.crt
```

```yaml
extraVolumes:
  - {name: corp-ca, configMap: {name: corp-ca}}
extraVolumeMounts:
  - {name: corp-ca, mountPath: /etc/ipam/ca, readOnly: true}
extraEnv:
  - {name: SSL_CERT_DIR, value: /etc/ipam/ca}
```

The api and worker pods get both. The bundle then covers an internal OIDC
issuer, Splunk, Elastic, Alertmanager and webhook targets.

## Outbound proxy

Set `proxy.http` and `proxy.https` when the pods reach the internet only through
a proxy:

```yaml
proxy:
  https: http://proxy.corp.example:3128
  noProxy: [localhost, 127.0.0.1, .svc, .cluster.local, .corp.example, 10.0.0.0/8]
```

The chart then sets `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` on the api and
worker pods. OIDC discovery and token calls, Alertmanager, Elastic and Splunk go
through the proxy unless the host matches `noProxy`. Webhooks always connect
directly, because ipamd checks the address it dials against private ranges. The
database connection is not HTTP and never uses the proxy. Write in-cluster URLs
with their full name (`http://alertmanager-operated.monitoring.svc:9093`) so the
`.svc` entry keeps them direct; a short name such as
`alertmanager-operated.monitoring` would go to the proxy. With
`networkPolicy.enabled`, allow the proxy's port in `apiEgress` and
`workerEgress`.

## Scheduling and metadata

`api` and `worker` each take `podLabels`, `priorityClassName`,
`terminationGracePeriodSeconds` and `strategy` (the Deployment strategy).
`scheduling` holds `nodeSelector`, `tolerations`, `affinity` and
`podAnnotations` once, for both. `topologySpread` is `true` (spread
over zones and nodes, `ScheduleAnyway`; the api default), `false` (the worker
default) or a list of `topologySpreadConstraints` used as given, with the
`labelSelector` filled in for that component:

```yaml
api:
  podLabels: {team: network}
  priorityClassName: platform-critical
  strategy: {type: RollingUpdate, rollingUpdate: {maxUnavailable: 0, maxSurge: 1}}
  topologySpread:
    - {maxSkew: 1, topologyKey: topology.kubernetes.io/zone, whenUnsatisfiable: DoNotSchedule}
service:
  annotations: {networking.gke.io/load-balancer-type: Internal}
gateway:
  hostnames: [ipam.internal.example.com]
```

`podLabels` must not repeat the chart's own `app.kubernetes.io/*` labels.
`gateway.hostnames` serves the same backend under more names (it replaces the
host of `publicURL`, so list that too); sign-in still redirects to `publicURL`.

## Seed orgs, hyperscalers and root blocks

To rebuild a fresh cluster from Git, put the [import
YAML](../reference/import-export-formats.md) in `seed.data` and set
`seed.enabled=true`. A Job imports it after every install and upgrade with
`on_existing=skip`: it creates what is missing, never changes what exists and
never deletes. Edits made in the UI therefore win, and removing an entry from
the values removes nothing from the cluster.

The Job uses the token of a managed service account. Declare it under
`iam.serviceAccounts` with a Secret that holds a random token of 32 to 512
characters. The account shows up read-only in the UI:

```yaml
iam:
  serviceAccounts:
    - name: sa-seed
      roles: [roles/ipam.editor]
      tokenSecret: {secret: ipam-seed-token, key: token}
seed:
  enabled: true
  data: |
    version: 1
    orgs:
      - name: eu.region.acme
        hyperscaler: gcp
```

## Network policies

They are on by default and allow only DNS, the database port
(`networkPolicy.database.port`, any destination unless
`networkPolicy.database.to` names peers) and per-role egress:

- `api`: port 443 (OIDC issuers). Ingress on the http port from
  `networkPolicy.apiFrom` (every source if empty), the export job and `helm
  test`. Sign-in calls the issuer from the api pods: discovery, keys and token
  exchange. Google (`accounts.google.com`, `oauth2.googleapis.com`,
  `www.googleapis.com`), Entra ID (`login.microsoftonline.com`) and the hosted
  Okta, Auth0 and GitLab all use 443, so the default works for managed and
  hand-made providers alike. A self-hosted issuer on another port (Keycloak on
  8443) or one reached through a proxy needs that port in `apiEgress`.
- `worker`: ports 443, 9093, 9200 and 8088 (Alertmanager, Elastic, Splunk HEC).
  Because the integration **Test** button runs in the api pods, narrow
  `apiEgress` too if you rely on this against SSRF.
- `migrate`, `backup`, `restore-check`: port 443 (object storage) and the api
  Service.

Tighten `apiEgress`, `workerEgress` and `backupEgress` to the hosts or CIDRs you
actually use.

The render fails when `alertmanager_url`, `elastic_url` or `splunk_hec_url`
(from `managedSettings`) uses a port that no `workerEgress` rule allows, for
example Alertmanager on 9094: add `{port: 9094, protocol: TCP}` to a rule.
Without the check the worker would time out with no visible error. The check
cannot see `to` peers, webhook URLs (they live in Secrets) or URLs set in the
UI.

## Database connections

Each api and worker pod opens up to `database.maxConns` connections. Keep
`(api.autoscaling.maxReplicas + 1) × database.maxConns`, plus the jobs, below
the server's `max_connections`. With more than about 10 pods, put PgBouncer or
the CloudNativePG `Pooler` in front of the api in transaction mode. The migrate
Job and the worker leader election take session-level advisory locks, which do
not work through a transaction-mode pooler. It reads the same
`database.existingSecret`, so keep that URL pointed at PostgreSQL directly (or
at a session-mode pool) and route only the api through the transaction pooler.

## Database roles

By default one role does everything: the migrate Job, the api and the worker
use `database.existingSecret`, and that role owns the schema. To keep DDL rights
away from the running pods, give the migrate Job its own owner role with
`migrate.databaseSecret` (a Secret with key `DATABASE_URL`) and grant the
application role only what it needs. As the owner role (`ipam_owner` here),
after the first migration:

```sql
GRANT USAGE ON SCHEMA ipam TO ipam_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA ipam TO ipam_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA ipam TO ipam_app;
GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA ipam TO ipam_app;
GRANT SELECT ON public.schema_migrations TO ipam_app;
ALTER DEFAULT PRIVILEGES FOR ROLE ipam_owner IN SCHEMA ipam
  GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO ipam_app;
ALTER DEFAULT PRIVILEGES FOR ROLE ipam_owner IN SCHEMA ipam
  GRANT USAGE, SELECT ON SEQUENCES TO ipam_app;
ALTER DEFAULT PRIVILEGES FOR ROLE ipam_owner IN SCHEMA ipam
  GRANT EXECUTE ON FUNCTIONS TO ipam_app;
```

The default privileges cover what later migrations create. Audit retention
creates and drops monthly partitions; those functions run with the owner's
rights (`SECURITY DEFINER`), so the application role needs no `CREATE`. The
backup role still needs `pg_read_all_data`. A restore with `pg_restore
--no-owner` makes the restoring role the owner: run it as the owner role and
apply the grants again.

## Next steps

- [Harden for a public deployment](harden-for-public-deployment.md)
- [Back up and restore](back-up-and-restore.md)
- [Upgrade](upgrade.md)
- [Verify a release before you deploy](verify-a-release.md)
- [Helm chart reference](../reference/helm-chart.md)
- [Architecture](../explanation/architecture.md)
