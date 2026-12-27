# Configure sign-in

This guide connects Google, Microsoft Entra ID, Okta, Auth0, Keycloak, GitLab
or another OIDC provider, and
sets up two-factor sign-in. It is for super admins.

## Prerequisites

- A super admin account.
- Access to the environment variables of the server.

## Identity providers

Configured under Admin → Identity providers. **Add provider** asks for the
kind first and then shows only the fields that kind needs. There is at most one
provider per kind; the local provider always exists and cannot be deleted.
**Test** in a provider's row fetches its OpenID Connect discovery document.

| Kind | You configure | Notes |
| --- | --- | --- |
| Local | – | always on; argon2id passwords, 10 failed attempts per 10 min are throttled |
| Google | client id, secret env var, optional allowed domains | issuer `https://accounts.google.com`; allowed domains check the Workspace `hd` claim |
| Microsoft Entra ID | tenant id, client id, secret env var | issuer `https://login.microsoftonline.com/{tenant}/v2.0`; users keyed by `oid`; `groups` claim (group object ids) |
| Okta | issuer, client id, secret env var | org URL such as `https://acme.okta.com`, or an authorization server |
| Auth0 | issuer, client id, secret env var | tenant URL such as `https://acme.eu.auth0.com/` |
| Keycloak | issuer, client id, secret env var | realm URL such as `https://sso.acme.com/realms/acme`; add a groups mapper |
| GitLab | client id, secret env var, optional issuer | issuer `https://gitlab.com` unless you enter a self-managed URL; groups from `groups_direct` |
| Generic OIDC | issuer, client id, secret env var | any provider with discovery |

Setup for every federated kind: create an OAuth / app registration with the redirect
URI shown in the provider row (`<IPAM_PUBLIC_URL>/v1/auth/oidc/<id>/callback`),
put the client secret in an environment variable on the server (e.g.
`IPAM_OIDC_GOOGLE_SECRET`, `IPAM_OIDC_ENTRA_SECRET` in `docker-compose.yml`),
and add the provider with that variable's *name*. Secrets are never stored in
the database. Users are created on first sign-in (or pre-provision them and turn
off auto-provisioning); IdP groups map to IPAM groups under Admin → Groups.

An unlinked, pre-created account is bound to the first sign-in with the same
email, except for Entra ID: it does not verify the `email` claim and a tenant
guest can carry any address. For Entra, only a tenant member (the optional
claim `acct` is `0`) is linked by email. Otherwise an admin creates the user
with `external_subject` set to the person's `oid` (`POST /v1/iam/users`), and
the sign-in matches by `oid`. A sign-in whose email belongs to an unlinked
account it cannot link to is refused.

Entra ID users in too many groups get a Graph link instead of a `groups` claim;
group sync is then skipped and a warning is logged.

## Manage sign-in from the deployment

On Kubernetes the chart can declare identity providers, groups and service
accounts, so a fresh cluster or a restored database signs people in without
clicks. The values become `IPAM_MANAGED_IAM`
([Configuration](../reference/configuration.md)):

```yaml
extraEnv:
  - {name: IPAM_OIDC_ENTRA_SECRET, valueFrom: {secretKeyRef: {name: ipam-oidc, key: entra}}}
iam:
  identityProviders:
    - {id: corp, kind: entra, display_name: Acme, tenant_id: 8f2c0000-0000-0000-0000-000000000000,
       client_id: 3b1d0000-0000-0000-0000-000000000000, client_secret_env: IPAM_OIDC_ENTRA_SECRET}
  groups:
    - name: ipam-owners
      display_name: IPAM owners
      mappings: [{provider: corp, external_group: 5d7e0000-0000-0000-0000-000000000000}] # Entra group object id
      roles: [roles/ipam.owner]
    - {name: ipam-readers, mappings: [{provider: corp, external_group: 9a410000-0000-0000-0000-000000000000}], roles: [roles/ipam.viewer]}
```

- Providers take the fields of `POST /v1/iam/identity-providers` and the same
  checks. The secret stays in a Secret; `client_secret_env` names the variable
  from `extraEnv`. With External Secrets Operator, add the ExternalSecret to
  `extraObjects` like any other.
- Groups take a name, display name, description, IdP `mappings` and `roles`.
  The roles are bound at the root, so they apply to every org; bindings lower
  in the tree are still set in the UI. A role may be built in or custom, but
  must exist at startup.
- Every API pod applies them at startup as `system:deployment` and writes only
  what differs, so the audit log shows real changes. A typo, an unknown role or
  a mapping to an unknown provider stops the pod; the old pods keep serving.
- The UI and API show them as "managed by the deployment" and refuse to edit
  or delete them, or to change their root bindings (`403 PERMISSION_DENIED`).
  **Test** still works. Remove an entry from the values and it stays, but
  becomes editable. An existing group or service account with the same name is
  taken over: its mappings and root roles become exactly the declared ones, and
  a disabled service account is enabled.
- Users are not declared: they are created at their first sign-in
  (`auto_provision`) and get their groups from the IdP claim at every sign-in.

### Replace the bootstrap admin

`bootstrapAdmin` creates a local super admin once, at the first start, when no
super admin exists. Changing `bootstrapAdmin.email` or its Secret later has no
effect: the account is not reconciled. Change the password in the UI (avatar
menu → *Settings*) or with `ipamd reset-password <email>`.

Groups grant roles on the data, but super admin (managing users, providers and
settings) is a flag on a user, not a role, so no group mapping makes someone a
super admin. To hand platform administration to the IdP:

1. Declare the provider and an owners group as above, with
   `settings.requireMfaLocalAdmins: true`.
2. Sign in once through the IdP, then, as the bootstrap admin, make that user a
   super admin under Admin → Users.
3. Keep the local admin as a break-glass account for when the IdP is down: it
   must set up two-factor sign-in before it can do anything else. Or disable it
   under Admin → Users; the database refuses to disable the last active super
   admin.

## Two-factor sign-in

Local accounts can add an authenticator app (TOTP, RFC 6238). Google, Entra ID
and OIDC users get theirs from their identity provider. The server needs
`IPAM_MFA_KEY` ([Configuration](../reference/configuration.md)); without it
setup is refused and the UI says so.

- **Set up:** avatar menu → *Settings* → *Security* shows a secret and an
  `otpauth://` link for the app (`POST /v1/auth/mfa/totp`), then asks for a code
  (`POST /v1/auth/mfa/totp/confirm`). That turns it on and shows ten one-time
  recovery codes, once. The secret is stored encrypted (AES-256-GCM); recovery
  codes only as hashes.
- **Sign in:** a correct password returns `mfa_required` and a challenge (five
  minutes) instead of a session; `POST /v1/auth/login/mfa` takes the challenge
  and a code or a recovery code. The previous, current and next 30-second code
  are accepted, and a code works once. Every password and every code counts
  toward the [login limit](../explanation/access-model.md#login-throttling);
  wrong codes are audited as `SIGN_IN_FAILED` (reason `bad_mfa`), setup as
  `MFA_ENABLED`.
- **Lost password:** with a mail server, users [reset it by
  mail](send-mail.md#reset-passwords). They still need a code to sign in.
- **Lost device:** a super admin removes it under Admin → Users or with `DELETE
  /v1/iam/users/{id}/mfa` (`MFA_RESET`). With shell access: `ipamd
  reset-password <email> --reset-mfa`.
- **Policy:** Global settings → *Require MFA for local super admins*
  (`require_mfa_local_admins`, default off). A local super admin without
  two-factor then gets `403 MFA_REQUIRED` from everything except `/v1/auth/*`
  until they set it up. API tokens and service accounts are not affected.

## Next steps

- [Access model](../explanation/access-model.md)
- [Permissions and roles](../reference/permissions-and-roles.md)
- [Configuration reference](../reference/configuration.md)
