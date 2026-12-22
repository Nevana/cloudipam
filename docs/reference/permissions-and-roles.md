# Permissions and roles

This page lists the built-in roles and explains custom roles. It is for people
who grant access.

## Roles

Roles are sets of permissions. Built in:

| Role | Can |
| --- | --- |
| `roles/ipam.viewer` | read the resource and everything below it, and its access policy |
| `roles/ipam.allocator` | viewer, plus create, change and delete subnetworks and secondary ranges |
| `roles/ipam.editor` | create, change and delete everything below the resource, and silence its alerts |
| `roles/ipam.owner` | editor, plus delete orgs and manage access (grant roles) |

Super admins can add custom roles built from single permissions
(`POST /v1/iam/roles`, `GET /v1/iam/permissions` lists the valid ones). A custom
role is named `roles/custom.<name>`, is bound like a built-in one and changes
apply to all its bindings at once. Built-in roles cannot be changed or deleted,
and a role that bindings still use cannot be deleted (`409`, with the count).
Role changes are audited with the old and new permission lists. Permissions for
admin areas (users, providers, settings) stay with super admins. In the UI use
Admin → *Roles* (built-in roles open read-only); new roles show up in the Grant
access dialog at once.

## Permissions

A role is a set of these permissions. `GET /v1/iam/permissions` lists them.

| Permission | Allows |
| --- | --- |
| `ipam.iam.getPolicy` | read the access policy of a resource |
| `ipam.iam.setPolicy` | change the access policy (grant and revoke roles) |
| `ipam.audit.list` | read the change history of what you can access |
| `ipam.alerts.silence` | silence the alerts of a block or stage (editor and owner have it) |
| `ipam.orgs.get` | read orgs |
| `ipam.orgs.create` | create orgs |
| `ipam.orgs.update` | change orgs |
| `ipam.orgs.delete` | delete orgs |
| `ipam.blocks.get` | read blocks |
| `ipam.blocks.create` | create blocks |
| `ipam.blocks.update` | change blocks |
| `ipam.blocks.delete` | delete blocks |
| `ipam.stages.get` | read stages |
| `ipam.stages.create` | create stages |
| `ipam.stages.update` | change stages |
| `ipam.stages.delete` | delete stages |
| `ipam.subnetworks.get` | read subnetworks |
| `ipam.subnetworks.create` | create subnetworks |
| `ipam.subnetworks.update` | change subnetworks |
| `ipam.subnetworks.delete` | delete subnetworks |
| `ipam.secondaryRanges.get` | read secondary ranges |
| `ipam.secondaryRanges.create` | create secondary ranges |
| `ipam.secondaryRanges.update` | change secondary ranges |
| `ipam.secondaryRanges.delete` | delete secondary ranges |

## Next steps

- [Access model](../explanation/access-model.md)
- [Configure sign-in](../how-to/configure-sign-in.md)
