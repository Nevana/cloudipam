# Send mail

This guide connects cloudipam to your mail server, so that local users can reset
their password and teams get alerts by mail. It is for the people who run the
server.

cloudipam runs no mail service. It hands its mail to an SMTP server you already
have, and sends none until you set one.

## Prerequisites

- An SMTP server that accepts mail from cloudipam, and an address to send from.
- Access to the environment variables of the server.
- `IPAM_PUBLIC_URL` set to the address people open: the links in the mails use it.

## Connect the mail server

```sh
IPAM_SMTP_HOST=smtp.example.com
IPAM_SMTP_FROM="cloudipam <ipam@example.com>"
IPAM_SMTP_USERNAME=ipam@example.com
IPAM_SMTP_PASSWORD=…
```

The connection uses STARTTLS on port 587. Set `IPAM_SMTP_TLS=tls` for a server
that expects TLS from the start (port 465). `none` sends mail unencrypted and
works only without a password, for a relay in the same network. `IPAM_SMTP_PORT`
overrides the port. A wrong combination stops startup. All variables are in the
[configuration reference](../reference/configuration.md).

The server signs in with AUTH PLAIN or AUTH LOGIN. For a certificate of an
internal CA see [Trust an internal
CA](install-on-kubernetes.md#trust-an-internal-ca).

On Kubernetes, set the variables in `extraEnv`. The api pods send the password
resets, the worker pods the alerts, and `extraEnv` reaches both:

```yaml
extraEnv:
  - {name: IPAM_SMTP_HOST, value: smtp.example.com}
  - {name: IPAM_SMTP_FROM, value: "cloudipam <ipam@example.com>"}
  - {name: IPAM_SMTP_USERNAME, value: ipam@example.com}
  - {name: IPAM_SMTP_PASSWORD, valueFrom: {secretKeyRef: {name: ipam-smtp, key: password}}}
```

With `networkPolicy.enabled`, allow the SMTP port in `apiEgress` and
`workerEgress`. Mail does not use the outbound proxy.

## Reset passwords

The sign-in page now shows **Forgot password?**. It mails a link that is valid
for one hour and works once. Setting the new password signs the user out
everywhere and revokes their API tokens. Two-factor sign-in stays on.

- Only enabled local accounts get a mail. Google, Entra ID and other OIDC users
  reset their password at their identity provider.
- The page answers the same whether or not the account exists.
- At most 3 requests per email and 30 per client address in ten minutes. Set
  [`IPAM_TRUSTED_PROXIES`](../explanation/access-model.md#login-throttling)
  behind a proxy, or all users share one address.
- A reset is in the audit log as `password_reset`. If a mail cannot be sent, the
  server log says why.

Whoever reads a user's mailbox can reset their password. Super admins should
therefore use [two-factor sign-in](configure-sign-in.md#two-factor-sign-in).

## Send alerts

Add a target of the kind **Email** under Admin → Integrations → **Webhooks and
email**, enter the recipients and press **Test**. New email targets start with
the alert events; each event is one mail, and all recipients see each other.

In the deployment, declare it next to the other targets:

```yaml
managedSettings:
  webhooks:
    - {name: netops, kind: email, recipients: [netops@example.com], events: [alert.firing, alert.resolved, overlap.detected], enabled: true}
```

Retries, status and events are those of [webhooks](set-up-webhooks.md). A mail
counts as delivered once the SMTP server accepts at least one recipient; refused
ones are named by **Test** and counted in the server log.

## Next steps

- [Set up webhooks](set-up-webhooks.md)
- [Configure sign-in](configure-sign-in.md)
