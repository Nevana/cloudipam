# Configuration

This page lists the environment variables, the `ipamd` commands and the Compose
variables of cloudipam.

The server reads environment variables. Runtime behaviour (alert thresholds,
audit retention) is changed under Admin → Global settings, and the Alertmanager,
Elastic and Splunk connections under Admin → Integrations, or via `PATCH
/v1/settings`.

| Variable | Default |
| --- | --- |
| `IPAM_DATABASE_URL` | `postgres://ipam:ipam@localhost:5432/ipam?sslmode=disable` |
| `IPAM_LISTEN_ADDR` | `:8080` |
| `IPAM_LOG_LEVEL` | `info` (`debug` also logs probe and static requests) |
| `IPAM_AUTO_MIGRATE` | `true` (with `false`, run `ipamd migrate` separately) |
| `IPAM_ROLE` | `all` (default): API plus background work (alert evaluation, audit export, housekeeping, retention). `web`: API only, serving the evaluation another replica stored. `worker`: background work only, serving `/healthz`, `/readyz` and `/metrics` and no API. Any number of `all` or `worker` replicas may run: one of them leads through a PostgreSQL advisory lock and runs the background work, the others stand by and take over within about 10 seconds. The lock needs a direct database connection, not a transaction-mode pooler. `IPAM_WORKERS` (`true`, `false`, `only`) is a deprecated alias that applies when `IPAM_ROLE` is unset. |
| `IPAM_MANAGED_SETTINGS` | unset. A JSON object with fields of `PATCH /v1/settings` (for example `{"alertmanager_url": "http://am:9093", "splunk_hec_url": "https://splunk:8088", "splunk_token_env": "IPAM_LOG_EXPORT_SPLUNK_TOKEN"}`). `webhooks` replaces the whole list of targets. Every replica applies it at startup, as `system:deployment`, writing only when a value differs; those fields are then read-only in the API and the UI ("managed by the deployment"). Whenever the variable is set, the Integrations settings (`alertmanager_url`, `elastic_*`, `splunk_*`, `log_export_*`) are read-only too, so set them here, not in the UI. An unknown field or an invalid value stops startup. |
| `IPAM_MANAGED_IAM` | unset. A JSON object with `identity_providers` (the bodies of `POST /v1/iam/identity-providers`), `groups` (`name`, `display_name`, `description`, `mappings` of `{provider, external_group}`, `roles` bound at the root) and `service_accounts` (`name`, `roles` bound at the root, `token_env`: the variable holding its API token, 32 to 512 characters). Every API replica applies it at startup, after the bootstrap admin, as `system:deployment`, writing only what differs. Those providers, groups (with their mappings and root roles) and service accounts are then read-only in the API and the UI (`managed: true`); a removed entry stays and becomes editable. An unknown field, an invalid value, an unknown role or a mapping to an unknown provider stops startup. See [Manage sign-in from the deployment](../how-to/configure-sign-in.md#manage-sign-in-from-the-deployment). |
| `IPAM_DB_MAX_CONNS` | `10` |
| `IPAM_PUBLIC_URL` | `http://localhost:8080` (OIDC redirect URIs, alert links; `https://…` also marks the session cookie Secure) |
| `IPAM_TRUSTED_PROXIES` | unset. Comma-separated addresses or CIDRs of the reverse proxies in front of the server. Only from these is `X-Forwarded-For` believed (for the client IP in audit events and the sign-in limit). See [IAM](../explanation/access-model.md#login-throttling). |
| `IPAM_RATE_LIMIT` | `on` (default) or `off`. Token-bucket limit on `/v1` routes; probes, `/metrics` and the UI files are never limited. A request must pass a per-principal bucket (the user, or the token for API tokens) and a per-client-IP bucket. Writes (`POST`, `PATCH`, `PUT`, `DELETE`) cost 5 tokens. Over the limit: `429`, `Retry-After`; every `/v1` response carries `RateLimit-Limit`, `RateLimit-Remaining`, `RateLimit-Reset`. Counted in memory per replica, so the effective limit is `replicas × limit`. Super admins are not exempt. Without `IPAM_TRUSTED_PROXIES`, every client behind a proxy shares the proxy's IP bucket. Counted in `ipam_http_rate_limited_total{key}`. |
| `IPAM_RATE_LIMIT_PRINCIPAL` | `20/s,100` (requests per second, burst) |
| `IPAM_RATE_LIMIT_IP` | `50/s,200` |
| `IPAM_BOOTSTRAP_ADMIN_EMAIL` | `admin@cloudipam.local` (super admin created when none exists) |
| `IPAM_BOOTSTRAP_ADMIN_PASSWORD` | unset: a random password is generated and logged once |
| `IPAM_METRICS_TOKEN` | unset: `/metrics` is open; set to require `Authorization: Bearer <token>` |
| `IPAM_MFA_KEY` | unset: local users cannot set up two-factor sign-in. 32 random bytes, base64 (`openssl rand -base64 32`); seals the TOTP secrets in the database. Losing or changing it locks out everyone who uses two-factor until a super admin resets them. See [IAM](../how-to/configure-sign-in.md#two-factor-sign-in). |
| `IPAM_DEMO` | `off` (default) or `on`: anyone who can reach the server may sign in without a password and read all networks. Nothing can be changed that way. See [Run a public demo](../how-to/run-a-public-demo.md). |
| `IPAM_SMTP_HOST` | unset: no mail is sent. Host name of the SMTP server for [invitations, password resets and email targets](../how-to/send-mail.md). |
| `IPAM_SMTP_FROM` | sender address, required with a host, for example `cloudipam <ipam@example.com>` |
| `IPAM_SMTP_TLS` | `starttls` (default), `tls` (TLS from the start) or `none` (unencrypted, only without a password) |
| `IPAM_SMTP_PORT` | `587` with `starttls`, `465` with `tls`, `25` with `none` |
| `IPAM_SMTP_USERNAME`, `IPAM_SMTP_PASSWORD` | unset: no sign-in at the SMTP server. Set both or neither. |
| *(any name)* | OIDC client secrets, referenced by name from identity provider settings |
| `IPAM_LOG_EXPORT_*` | Elastic API key and Splunk HEC token, referenced by name from the log export settings |
| `IPAM_WEBHOOK_*` | Webhook URLs (Slack and Teams URLs are secrets) and signing secrets, referenced by name from the webhook targets ([Webhooks](../how-to/set-up-webhooks.md)) |

Secrets (OIDC client secrets, log export tokens, webhook URLs, the SMTP
password) are never stored in the database; settings hold only the variable's name.

## Commands

`ipamd` has these subcommands:

| Command | Purpose |
| --- | --- |
| `ipamd` (no argument) | serve the API and UI |
| `ipamd migrate` | apply pending migrations and exit |
| `ipamd healthcheck` | probe the running server; used as the container health check |
| `ipamd reset-password <email>` | reset a local account's password |

## Container image

The runtime image is distroless, runs as a numeric non-root UID and has no
shell. Migrations are embedded in the binary and applied at startup unless
`IPAM_AUTO_MIGRATE=false`.

## Docker Compose

`docker-compose.yml` starts PostgreSQL 17 and `ipam` on :8080. From your shell
or a `.env` file it reads `IPAM_DB_PASSWORD`, `IPAM_DB_PORT`,
`IPAM_ADMIN_EMAIL`, `IPAM_ADMIN_PASSWORD` (the bootstrap admin),
`IPAM_METRICS_TOKEN`, `IPAM_MFA_KEY`, the `IPAM_SMTP_*` variables, the OIDC secrets
`IPAM_OIDC_GOOGLE_SECRET` and `IPAM_OIDC_ENTRA_SECRET`, and the log export secrets
`IPAM_LOG_EXPORT_ELASTIC_API_KEY` and `IPAM_LOG_EXPORT_SPLUNK_TOKEN`.

## Next steps

- [Install on Kubernetes](../how-to/install-on-kubernetes.md)
- [Helm chart reference](helm-chart.md)
