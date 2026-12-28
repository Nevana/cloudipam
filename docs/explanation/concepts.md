# Concepts and rules

This page explains the hierarchy of orgs, blocks, stages, subnetworks and
secondary ranges, how the database enforces the rules and how allocation works.

## The hierarchy

```text
Org                  DNS name (corp.internal), one hyperscaler
 └─ IP Block         CIDR; never overlaps another block of the same org
     └─ Stage        CIDR ⊆ block; named, typed (dev/test/int/prod/shared/…); several of one type allowed
         └─ Subnet   CIDR ⊆ stage; typed (inbound/outbound/internal/…)
             └─ Secondary range   any CIDR (pods/services), never overlapping its
                                  siblings or its subnetwork's primary CIDR
```

- IPv4 and IPv6 are never added together. Capacity is reported per address
  family (`capacity_by_family`).
- A block can hold several stages of the same type. Stages have a `name`, unique
  in the block; creating one without a name names it after its type, or
  `<type>-2`, `<type>-3` … when that name is taken.
- A block shows two figures: **Carved**, the share given to stages, which
  decides whether another stage fits and drives the block's colour and alerts,
  and **Used by subnetworks**, what its stages actually use. A block can be
  fully carved and still nearly empty, so a block turns amber at most and its
  alert is always a warning; the stages' own alerts go critical when their space
  actually runs out.

## How the rules are enforced

Every rule is checked twice. The service checks it first inside the write
transaction and returns precise errors that list the conflicting nodes.
PostgreSQL enforces it again, so concurrent writers cannot get around it. Do not
move these checks into the application only.

| Rule | Database mechanism | API error |
| --- | --- | --- |
| CIDR has no host bits | `cidr` column type | `422 CIDR_NOT_CANONICAL` (suggests the fix) |
| Siblings never overlap | `EXCLUDE USING gist (parent_id WITH =, cidr inet_ops WITH &&)` | `409 CIDR_OVERLAP` |
| Stage ⊆ block, subnetwork ⊆ stage | deferrable constraint trigger (`IP001`) | `422 CIDR_NOT_CONTAINED` |
| Parent can't shrink away from children | constraint trigger (`IP002`) | `409 CIDR_WOULD_ORPHAN_CHILDREN` |
| Secondary range ∩ own subnetwork primary = ∅ | constraint triggers on both tables (`IP003`) | `409 CIDR_OVERLAP` |
| Secondary range ∩ other networks of the block = ∅, when `secondary_range_overlap` is `reject` | constraint triggers on both tables (`IP003`) | `409 CIDR_OVERLAP` |

Creating a child under a parent locks the parent row. This serialises
auto-allocation (`prefix_length` instead of `cidr`) under one parent, so two
callers can never receive the same prefix. Every change is written to
`ipam.audit_log` with the actor and request id (see [Audit model](audit-model.md)).

### Secondary ranges and other subnetworks

Most clouds refuse a subnetwork whose primary or secondary range overlaps
another one in the same network. cloudipam does not know your networks, and one
block can hold several that reuse the same pod range. So Global settings →
*Secondary ranges* (`secondary_range_overlap`) decides what happens when a
secondary range overlaps another subnetwork of its block, or a secondary range
of one:

- `warn` (default) allows it. The form and `POST /v1/validate/cidr` show a
  warning, and the alert `IpamSecondaryRangeOverlap` fires.
- `reject` refuses it with `409 CIDR_OVERLAP`, and auto-allocation of
  subnetworks skips such ranges. Overlaps that exist already stay and keep their
  alert.

Different blocks are not compared with each other.

## Deletion protection

Orgs, blocks and stages carry `deletion_protection`. While it is on, a trigger
(`IP005`) refuses the delete, also when a parent's recursive delete cascades to
it, and the API returns `409 IN_USE`. Changing the flag needs the delete
permission on the node. New blocks are protected unless the create request
sets `deletion_protection`; Global settings → *Protect new blocks*
(`protect_new_blocks`, default on) changes that default.

## Trash

Deleting an org, block, stage or subnetwork keeps a copy of its subtree (rows
and role bindings) in `ipam.trash` for *Keep deleted* days
(`trash_retention_days`, default 30; 0 turns the trash off). `GET /v1/trash`
lists what you could restore, `POST /v1/trash/{id}/restore` brings it back with
the same ids, revisions and labels, and `DELETE /v1/trash/{id}` purges it now.
Restoring needs the create permission on the parent. The leader purges old
entries hourly.

Trashed nodes are gone from every read, list and export, and no longer take
part in overlap checks. A restore therefore fails with `409 CIDR_OVERLAP` when
the range has been allocated again, and with `409 IN_USE` while its parent is
still deleted. Bindings of users, groups or roles deleted meanwhile are
dropped. Secondary ranges deleted on their own are not trashed. The restore is
audited as creates; a purge is not audited separately. In the UI: Activity →
*Trash*.

## Allocation

A new stage or subnetwork can be created in **auto** mode: give a prefix length
and the server takes the lowest free range of that size. In the UI, typing `/22`
in the CIDR field does the same. `GET
/v1/blocks/{id}/next-available?prefix_length=20&count=3` lists free prefixes
without allocating, and `POST /v1/validate/cidr` is a dry run with exactly the
rules of a write.

### Wait before a range is reused

The range of a deleted subnetwork is free at once, and auto-allocation often
takes it next. Old firewall rules, routes and DNS records then point at the
wrong network. Set Global settings → *Reuse after* (`reuse_delay_days`, 0 to 365,
default 0) to let such a range wait:

- Auto-allocation and `next-available` skip it until that many days after the
  delete. The delay also covers subnetworks deleted before you set it, and it
  does not depend on the trash.
- You can still ask for the range with an explicit `cidr`. The form and the dry
  run say that it was in use until recently.
- Capacity counts it as available. `capacity.waiting` of the stage lists the
  waiting ranges, and the allocation bar marks them.
- When only waiting ranges are left, `409 CAPACITY_EXHAUSTED` says how many
  addresses wait and when the size fits again.

Moving or shrinking a subnetwork and deleting a stage or block start no delay.

## Optimistic concurrency

Writes support `If-Match: "<revision>"`; a stale revision gets `412`.

## Glossary

| Term | Meaning |
| --- | --- |
| Org | A DNS name such as `corp.internal`, on one hyperscaler |
| Hyperscaler | The cloud provider an org belongs to, for example AWS or GCP |
| Block | A CIDR that never overlaps another block of the same org |
| Stage | A named, typed CIDR inside a block, such as `prod` or `dev` |
| Subnetwork | A typed CIDR inside a stage |
| Secondary range | An extra CIDR on a subnetwork, for pods or services |
| Service account | A principal for automation; it has no password |
| API token | A secret `ipam_t_…` string that acts as a user or service account |

## Next steps

- [Get started](../tutorials/getting-started.md)
- [Architecture](architecture.md)
