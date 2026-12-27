# Set up webhooks

This guide sends cloudipam events to Slack, Microsoft Teams or any HTTPS
endpoint. It is for super admins who want chat notifications or automation.

## Prerequisites

- A super admin account.
- Access to the environment variables of the server.

Webhooks suit teams that have no Alertmanager or want to start automation on a
change. A super admin sets the targets up under Admin → Integrations →
**Webhooks and email**, or with `PATCH /v1/settings`. Targets are global.

## Targets

| Field | Meaning |
| --- | --- |
| `name` | Unique, lower case (`a-z`, `0-9`, `_`, `-`). It cannot be changed: delete the target and add a new one |
| `kind` | `slack` (incoming webhook), `teams` (Workflows webhook, sent as an Adaptive Card) `json` (generic, signed) or `email` ([Send mail](send-mail.md)) |
| `url_env` | Name of the server variable holding the URL; not for `email` |
| `secret_env` | Name of the server variable holding the signing secret; required for `json` |
| `recipients` | Only for `email`: 1 to 50 addresses |
| `events` | Event types to send; empty means all |
| `enabled` | Pause a target without deleting it |

Slack and Teams URLs are secrets, so they never go into the database. Put the
URL (and the signing secret) in an environment variable on the server and enter
only its name, which must start with `IPAM_WEBHOOK_` (for example
`IPAM_WEBHOOK_SLACK_URL`), the same way as the [log
export](ship-audit-logs.md#configure-the-export). On Kubernetes use
`extraEnv` in the chart's values, and declare the targets under
`managedSettings.webhooks`; they are then read-only in the UI ([Settings managed
by the deployment](install-on-kubernetes.md#settings-managed-by-the-deployment)).
No API response, log line or audit
event contains a URL or a secret. The list in `PATCH /v1/settings` (`webhooks`)
replaces the whole list; a target that stays keeps its delivery progress.

```sh
curl -X PATCH "$IPAM/v1/settings" -H "If-Match: \"$REV\"" -H 'Content-Type: application/json' \
  -d '{"webhooks": [{"name": "ops", "kind": "slack", "url_env": "IPAM_WEBHOOK_SLACK_URL",
                     "events": ["alert.firing", "node.deleted"], "enabled": true}]}'
```

**Test** (`POST /v1/settings/integrations/webhook:{name}/test`) sends a `test`
event to the saved target and reports the HTTP result.

## Private addresses

By default a webhook cannot reach private, loopback, link-local or
carrier-grade NAT addresses, so a target cannot probe the internal network
(SSRF). The check runs on the connection that is made, after name resolution.
Set `webhook_allow_private_targets` for an in-cluster receiver. Proxy variables
(`HTTPS_PROXY`) are not used. Email targets always use the server's own SMTP
server, so this does not apply to them.

## Next steps

- [Send mail](send-mail.md)
- [Webhook events, payloads and delivery](../reference/webhook-payloads.md)
- [Ship audit logs](ship-audit-logs.md)
