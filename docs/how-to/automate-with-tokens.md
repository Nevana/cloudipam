# Automate with API tokens and service accounts

This guide creates API tokens and service accounts so scripts and pipelines do
not use a person's access. It is for engineers who automate cloud-ipam.

## Prerequisites

- A user who may create tokens, and a super admin for service accounts.

## API tokens

Create a token under your avatar → *Settings* → *API tokens* (or
`POST /v1/iam/tokens`) and send `Authorization: Bearer ipam_t_…`. Tokens act as
you and can be revoked. A token
cannot create other tokens (`403`); sign in to do that.

## Service accounts

A service account is a principal for automation (CI/CD, OpenTofu, Terraform,
Crossplane), so a pipeline does not run with a person's access. Only super
admins manage them (`/v1/iam/service-accounts`):

1. `POST /v1/iam/service-accounts` with `{"name": "sa-ci"}`.
2. Grant it a role with `PUT /v1/iam/policy`, using a member
   `{"type": "serviceAccount", "id": "<id>"}`. Inheritance works as for users.
3. `POST /v1/iam/service-accounts/{id}/tokens` returns an `ipam_t_…` token once.
   Tokens expire (default 90 days) and can be revoked.

In the UI use Admin → *Service accounts* (create, tokens, disable, delete); the
Grant access dialog lists service accounts next to users and groups.

A service account cannot sign in, is never a super admin and cannot join a
group. Disabling it revokes its tokens at once; deleting it removes its tokens
and bindings. The audit log shows `serviceAccount:<name>` as the actor.

## Next steps

- [Manage as code](manage-as-code.md) with OpenTofu, Terraform or Crossplane
- [API reference](../reference/api.md)
- [Command line reference](../reference/cli.md)
- [Permissions and roles](../reference/permissions-and-roles.md)
