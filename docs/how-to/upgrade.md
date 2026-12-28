# Upgrade and roll back

This guide upgrades cloudipam to a newer version and rolls back if needed. It
is for operators; the support policy is in [Versioning and
support](../reference/versioning-and-support.md).

## Prerequisites

- A backup you can restore ([Back up and restore](back-up-and-restore.md)).

## Upgrade with Helm

`helm upgrade` renders the ExternalSecrets, dumps the database
(`backup-before-upgrade`; the upgrade stops if it fails), runs the migrate Job,
then rolls the api and worker pods. Helm waits 5 minutes for hooks by default:
pass a `--timeout` longer than a dump takes, or set
`backup.beforeUpgrade=false`. Enabling `backup` in the same upgrade that first
creates its ServiceAccount fails the hook; enable it in an earlier upgrade, or
set `backup.beforeUpgrade=false` once. During the rollout, old api pods run
against the new schema, so every migration must be backward compatible with the
previous release
([Database migrations](../contributing/development.md#database-migrations)). With
ArgoCD, the Helm hooks become `PreSync` hooks; the Job's `before-hook-creation`
delete policy keeps a failed Job for inspection until the next sync.

## Migrations

`ipamd` applies pending SQL migrations at startup (`IPAM_AUTO_MIGRATE=true`, the
default), or on demand with `ipamd migrate`, which applies them and exits. The
Helm chart runs `ipamd migrate` in a `pre-upgrade` Job and starts the api and
worker with `IPAM_AUTO_MIGRATE=false`
([Upgrade with Helm](#upgrade-with-helm)). A lock in the database makes
concurrent runs safe.

`GET /readyz` fails while migrations are pending, so a new pod receives no
traffic before the schema is current. An old pod checks only its own embedded
migrations and stays ready.

Pods of the previous release run against the new schema during a rolling
update, so a migration must not break the previous MINOR: add tables and
columns first, and drop or rename them only in a later release
([Database migrations](../contributing/development.md#database-migrations)).

## Upgrade to 0.1.0-alpha.6

`IpamCrossOrgOverlap` is now one alert per range instead of one per pair of
blocks. For an upgrade from 0.1.0-alpha.5 or older this means:

- **Rolling updates:** while a new worker and an old api pod run at the same
  time, the old pod shows the names and ranges of all orgs in an overlap alert,
  also to users who may not see those orgs. This ends with the last old api pod.
  If that matters to you, scale the api Deployment to 0 before the upgrade and
  back up after it; the api is down in between. An autoscaler pauses while the
  Deployment is at 0. Upgrades that stop the old version first, such as Docker
  Compose with one server, are not affected.
- **Webhooks and mail:** each overlap that is not silenced is reported once
  more, as the new alert. The old alerts get no `alert.resolved`, so close them
  by hand if your receiver keeps them open.

## Rolling back

`ipamd` has no `migrate down` command: it applies migrations forward only and
ignores the `.down.sql` files. To go back to an older version:

1. Stop the new version.
2. Restore the dump taken before the upgrade into an empty database ([Backup and
   restore](back-up-and-restore.md#restore)). The Helm chart takes one before
   each `helm upgrade` (`backup.beforeUpgrade`). `m<N>` in its name is the
   newest migration it holds.
3. Start the older `ipamd` against the restored database.

Changes made after the dump are lost. Take a backup before every upgrade; the
Compose stack has no backup job, so use `pg_dump` yourself.

An older `ipamd` cannot run against a schema migrated by a newer one. Rolling
back only the pods, without restoring, is safe only when the newer release
added no migration.

## Next steps

- [Back up and restore](back-up-and-restore.md)
- [Versioning and support](../reference/versioning-and-support.md)
