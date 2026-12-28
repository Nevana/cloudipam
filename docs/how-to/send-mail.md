# Send mail

This guide connects cloudipam to your mail server, so that you can invite users,
local users can reset their password and teams get alerts by mail. It is for the
people who run the server.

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

On Kubernetes, set the variables in `extraEnv`. The api pods send invitations and
password resets, the worker pods the alerts, and `extraEnv` reaches both:

```yaml
extraEnv:
  - {name: IPAM_SMTP_HOST, value: smtp.example.com}
  - {name: IPAM_SMTP_FROM, value: "cloudipam <ipam@example.com>"}
  - {name: IPAM_SMTP_USERNAME, value: ipam@example.com}
  - {name: IPAM_SMTP_PASSWORD, valueFrom: {secretKeyRef: {name: ipam-smtp, key: password}}}
```

With `networkPolicy.enabled`, allow the SMTP port in `apiEgress` and
`workerEgress`. Mail does not use the outbound proxy.

## Invite users

Under Admin → Users → **New user**, a super admin enters the email and keeps
**Mail an invitation**. The user gets a link, chooses the password with it and
signs in. Nobody else knows the password.

- The link is valid for 24 hours and works once. Change the time under Admin →
  Global settings → **Invitations valid**, or set it in the deployment (below).
- The list shows who has not accepted yet; **Invite again** mails a new link and
  ends the old one.
- Until the user has set a password, nobody can sign in to the account. The
  password must follow the [password
  rules](../explanation/access-model.md#passwords).
- If the mail server refuses the mail, no user is created and the dialog says
  why. A mail that bounces later is not noticed: check the address and invite
  again.
- You can add the user to groups and grant roles before they accept.
- To withdraw an invitation, delete or disable the user.
- Only local users are invited. People who use Google, Entra ID or another
  identity provider [sign in there](configure-sign-in.md) and need no password.
- The audit log shows who created the user and who invited them again. Accepting
  is a `password_reset` with `invitation: true`.

With the API, send `"invite": true` instead of a `password` to `POST
/v1/iam/users`. `POST /v1/iam/users/{id}/invite` invites again.

To set how long invitations are valid in the deployment, use the Helm chart:

```yaml
settings:
  inviteValidHours: 48   # 1 to 720
```

Without Helm, put `{"invite_valid_hours": 48}` into
[`IPAM_MANAGED_SETTINGS`](../reference/configuration.md). The field is then
read-only in the UI. That variable also locks the settings under Integrations.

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
the alert events, and all recipients see each other. Each event is one mail;
turn on **Digest** to get one mail for everything new instead. An evaluation of
the alerts then sends at most one mail to the target, however many alerts it
starts or ends.

In the deployment, declare it next to the other targets:

```yaml
managedSettings:
  webhooks:
    - {name: netops, kind: email, recipients: [netops@example.com], events: [alert.firing, alert.resolved, overlap.detected], digest: true, enabled: true}
```

Retries, status and events are those of [webhooks](set-up-webhooks.md). A mail
counts as delivered once the SMTP server accepts at least one recipient; refused
ones are named by **Test** and counted in the server log.

## Next steps

- [Set up webhooks](set-up-webhooks.md)
- [Configure sign-in](configure-sign-in.md)
