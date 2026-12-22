# Helm chart

This page lists what the Helm chart in
[`deploy/helm/cloud-ipam`](../../deploy/helm/cloud-ipam) deploys. Every value is
in `values.yaml`, and `values.schema.json` rejects bad values before anything is
applied.

The Helm chart in [`deploy/helm/cloud-ipam`](../../deploy/helm/cloud-ipam) runs
cloud-ipam on Kubernetes from the one ipamd image, in separate roles.

| Workload | Kind | What |
| --- | --- | --- |
| `<release>-api` | Deployment, HPA 2..6, PDB | REST API, UI, `/metrics` (`IPAM_ROLE=web`) |
| `<release>-worker` | Deployment, 2 replicas, PDB | Alert evaluation, Alertmanager push, audit export, housekeeping, audit retention (`IPAM_ROLE=worker`). One replica leads through an advisory lock; the other stands by. Serves only `/healthz`, `/readyz` and `/metrics`. |
| `<release>-migrate` | Job, `pre-install,pre-upgrade` hook | `ipamd migrate`. The api and worker run with `IPAM_AUTO_MIGRATE=false`. |
| `<release>-backup-before-upgrade` | Job, `pre-upgrade` hook, runs before migrate | the backup pod, once per `helm upgrade` (`backup.beforeUpgrade`) |
| `<release>-backup` | CronJob, hourly | `pg_dump` to object storage ([Back up and restore](../how-to/back-up-and-restore.md)) |
| `<release>-backup-export` | CronJob, daily, optional | `GET /v1/export` snapshot through the api Service |
| `<release>-seed` | Job, `post-install,post-upgrade` hook, optional | Imports `seed.data` through the api Service with `on_existing=skip`: creates what is missing, never changes or deletes. Uses the token of the managed service account `seed.account` (declared under `iam.serviceAccounts`). |
| `<release>-restore-check` | CronJob, weekly | Restores the newest dump into a scratch database, migrates and checks it |

The chart also renders a ServiceMonitor, a PrometheusRule (the alert rules in
`files/alerts.yml`), a Grafana dashboard ConfigMap (`files/dashboard.json`),
NetworkPolicies, an optional Gateway API HTTPRoute, and a `helm test`
pod. It does not deploy PostgreSQL, Prometheus or Grafana.

With `worker.enabled=false` there is no worker Deployment: the api pods run with
`IPAM_ROLE=all`, and one of them leads the background work.

## Values

The main groups of `values.yaml`. The comments there describe every key.

| Key | What |
| --- | --- |
| `strict` | fail the render without an https `publicURL`, `trustedProxies`, `mfa.keySecret`, `metrics.tokenSecret` and `bootstrapAdmin.existingSecret` |
| `publicURL`, `trustedProxies`, `rateLimit`, `logLevel` | `IPAM_PUBLIC_URL`, `IPAM_TRUSTED_PROXIES`, `IPAM_RATE_LIMIT*`, `IPAM_LOG_LEVEL` |
| `database` | Secret with the application role's URL, connections per pod |
| `migrate` | `databaseSecret`: a separate owner role for the migrate Job ([Database roles](../how-to/install-on-kubernetes.md#database-roles)) |
| `api`, `worker` | replicas, autoscaling, resources, PDB, `topologySpread` (boolean or a list of constraints), `podLabels`, `priorityClassName`, `terminationGracePeriodSeconds`, `strategy` |
| `scheduling` | `nodeSelector`, `tolerations`, `affinity`, `podAnnotations` for api and worker |
| `extraEnv`, `extraVolumes`, `extraVolumeMounts` | added to the api and worker pods: OIDC, log export and webhook secrets via `secretKeyRef`, an internal CA bundle ([Trust an internal CA](../how-to/install-on-kubernetes.md#trust-an-internal-ca)) |
| `proxy` | `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` for the api and worker pods ([Outbound proxy](../how-to/install-on-kubernetes.md#outbound-proxy)) |
| `settings`, `managedSettings` | `IPAM_MANAGED_SETTINGS`: typed common settings, and any field of `PATCH /v1/settings` including `webhooks` ([Settings managed by the deployment](../how-to/install-on-kubernetes.md#settings-managed-by-the-deployment)) |
| `iam` | `IPAM_MANAGED_IAM`: identity providers, groups with IdP mappings and root roles, service accounts with a token from a Secret ([Manage sign-in from the deployment](../how-to/configure-sign-in.md#manage-sign-in-from-the-deployment)) |
| `service` | type, port, `annotations` |
| `gateway` | Gateway API HTTPRoute (`hostnames` default to the host of `publicURL`); `create`: a Gateway of the chart's own instead of `parentRefs` ([Exposing the UI and API](../how-to/install-on-kubernetes.md#exposing-the-ui-and-api)) |
| `extraObjects` | further manifests (maps or `tpl` strings), e.g. ExternalSecrets as hooks |
| `mfa`, `metrics` | `IPAM_MFA_KEY`, `IPAM_METRICS_TOKEN`, ServiceMonitor, PrometheusRule, dashboard |
| `networkPolicy` | NetworkPolicies and their egress per role |
| `backup` | dumps, export, restore check |

## Next steps

- [Install on Kubernetes](../how-to/install-on-kubernetes.md)
- [Architecture](../explanation/architecture.md)
