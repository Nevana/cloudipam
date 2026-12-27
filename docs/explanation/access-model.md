# Access model

This page explains how cloudipam decides who may do what: inheritance, super
admins and sign-in throttling. The model follows Google Cloud IAM.

## Bindings and inheritance

Bindings grant a role to a user or group on the **root** (global access), an
**org**, **block**, **stage** or **subnetwork**. They are **inherited**: a role
on an org applies to all its blocks, stages, subnetworks and secondary ranges.
Ancestors of something you were granted appear as *limited* nodes (name and CIDR
only), so you can navigate to it. Limited nodes carry `"limited": true` and no
`capacity`.

For non-admins, a missing and a forbidden resource both return `403`, so ids
cannot be probed. Lists are filtered by IAM in the database before the limit,
so every page is full except the last.

## Super admins

Super admins bypass IAM and manage users, groups, identity providers, catalogs
and global settings. **At least one active super admin always exists**: a
database constraint trigger refuses to demote, disable or delete the last one
(also under concurrent changes), and on startup the service creates one from
`IPAM_BOOTSTRAP_ADMIN_*` if none exists. A lost local password can be reset [by
mail](../how-to/send-mail.md#reset-passwords) or with `ipamd reset-password
<email>`.

## Passwords

Passwords of local users have 12 to 256 characters, at least 5 of them
different. Below 20 characters they also need three of these four: lower case
letters, upper case letters, digits, other characters. A longer passphrase needs
no mix. The rules apply whenever a password is set; existing passwords keep
working. For the first admin's password from the deployment
(`IPAM_BOOTSTRAP_ADMIN_PASSWORD`) only the length counts.

## Login throttling

Failed local sign-ins are counted in the database (`ipam.login_failures`, keyed
by a hash of the email), so the limit of 10 per 10 minutes holds across all
replicas and across parallel requests.

With `IPAM_TRUSTED_PROXIES` set (Helm: `trustedProxies`), the real client IP is
read from `X-Forwarded-For`, but only when the connection comes from one of
those addresses. The limit then counts per email **and** client IP, so one
person's guesses no longer lock out the account for others.

Without it, the key is the email alone, not the client IP: behind a
load balancer every user shares the proxy's address, so a per-IP key would let
one person lock out everyone. The cost is a per-account lockout: someone who knows
an email can block that account's local sign-in for up to 10 minutes. ipamd logs
a warning at startup while `IPAM_TRUSTED_PROXIES` is unset, so set it whenever
you run behind a proxy (Helm: `trustedProxies`). OIDC and
API tokens are not affected, and the client IP is still recorded in the
`SIGN_IN_FAILED` audit event.

## Next steps

- [Permissions and roles](../reference/permissions-and-roles.md)
- [Configure sign-in](../how-to/configure-sign-in.md)
