# Back up and restore

This guide sets up the backup jobs of the Helm chart, tests them and restores a
dump. It is for platform engineers who run cloud-ipam on Kubernetes.

## Prerequisites

- cloud-ipam installed with the Helm chart ([Install on
  Kubernetes](install-on-kubernetes.md)).
- An object storage bucket and a PostgreSQL role with `pg_read_all_data`.

Backups run outside ipamd, as Kubernetes CronJobs in the [Helm
chart](#what-the-cronjobs-need) (`backup.*` values). The runtime image has no
shell or `pg_dump`, and a CronJob runs once however many replicas you have.

| Job | Schedule | What | Object path |
| --- | --- | --- | --- |
| `ipam-backup` | hourly | `pg_dump -Fc` of the whole database. This is the real backup. | `ipam/db/ipam-<UTC timestamp>-m<N>.dump` |
| `ipam-backup-export` (optional) | daily 02:17 UTC | `GET /v1/export?include_iam=true&format=yaml`, readable and diffable | `ipam/exports/export-<UTC timestamp>.yaml` |
| `ipam-restore-check` | Sundays 03:43 UTC | restores the newest dump into a scratch database and checks it ([Restore check](#run-the-restore-check)) | - |

Job names start with the Helm release name (`ipam` above). `ipam/` is
`backup.target.prefix`.

The export covers orgs, blocks, stages, subnetworks, secondary ranges and IAM
bindings. It does **not** cover users, groups, identity providers, settings, the
audit log, API tokens or sessions, so it adds to the dump and never replaces it.
For less than an hour of loss, use point-in-time recovery from your managed
database instead of a faster cron.

## Set up

1. Set `backup.target.type` (`s3`, also for MinIO and R2 with `endpoint`; `gcs`;
   or `azure` through rclone with `azureAccount`) and `backup.target.bucket`.
2. Create the Secret `ipam-backup-db` with `DATABASE_URL`. Use a separate
   Postgres role with `pg_read_all_data`, not the application role.
3. Export job only: create a read-only backup user with a root binding, make a
   token with `POST /v1/iam/tokens`, and store it in the Secret
   `ipam-backup-token` (`IPAM_BACKUP_TOKEN`). Check the token's expiry and renew
   it before then.
4. Annotate the ServiceAccount through `backup.serviceAccount.annotations` for
   workload identity. The identity may create objects but not delete or
   overwrite them (GCS `roles/storage.objectCreator`, S3 `s3:PutObject` only).
5. Keep `backup.images.postgres` at the server's major version (17), and pin
   every image by digest.
6. Alerts `IpamBackupStale` (2 hours), `IpamExportBackupStale` (2 days) and
   `IpamRestoreCheckStale` (8 days) are in the chart's `files/alerts.yml`, which
   the chart renders as a PrometheusRule. They need kube-state-metrics.

## What the CronJobs need

The CronJobs connect to PostgreSQL, not to ipamd: the image has no shell or
`pg_dump`. Set `backup.target.type` to `s3`, `gcs` or `azure`; the chart picks
the client image and command. Dumps go to `<prefix>db/`, exports to
`<prefix>exports/`. Use workload identity (`backup.serviceAccount.annotations`);
for MinIO or R2, `backup.target.credentialsSecret` names a Secret whose keys
become the client's environment. The backup identity may create objects, but not
delete or overwrite them. The rest of this page covers the settings and the restore.

## Bucket settings

Set these with Terraform or the console:

- Object versioning on.
- A lifecycle rule that deletes objects after 30 days (your number).
- Optionally a retention lock (GCS retention policy, S3 Object Lock), so a
  leaked credential cannot delete backups.
- Encryption at rest, with a customer-managed key if your policy needs one.
- Admin-only access. The dump holds password hashes, token hashes and the full
  audit log. Secrets are not in it, because they live in environment variables.

## Run the restore check

Every Sunday at 03:43 UTC, `restore-check` downloads the newest dump, runs
`pg_restore --no-owner --no-privileges` into a scratch database, runs `ipamd
migrate` from this release on it, prints row counts, checks that a super admin
exists and that the schema is at least the dump's `m<N>`, and then wipes the
copy. `IpamRestoreCheckStale` fires when no run succeeded for 8 days (needs
kube-state-metrics).

Set up the scratch database once. Its role must own nothing else there, because
every run starts and ends with `DROP OWNED BY CURRENT_USER`:

```sql
CREATE ROLE ipam_restore_check LOGIN PASSWORD '...';
CREATE DATABASE ipam_restore_check OWNER ipam_restore_check;
```

Its service account (`backup.restoreCheck.serviceAccount`) needs read access to
the bucket: list and get, nothing more.

## Use point-in-time recovery first

The `pg_dump` CronJob is the second, portable copy. Make the database's own
physical backups with PITR the first one:

- **Managed databases**: turn on automated backups and PITR with 7 to 35 days of
  retention, and deletion protection. Some providers delete automated backups
  together with the instance, which the dump in another account covers.
- **CloudNativePG**: archive WAL and base backups to object storage with the
  Barman Cloud plugin, and schedule base backups with a `ScheduledBackup`.
  Restore to a point in time by bootstrapping a new `Cluster` from the backup
  with `recoveryTarget.targetTime`, then point `ipam-db` at it. Do not hand-roll
  a PostgreSQL StatefulSet.

## Restore

1. Create an empty database.
2. `pg_restore -d "$DATABASE_URL" --no-owner --exit-on-error
   ipam-<timestamp>.dump`. Do not add `--clean --if-exists`: on an empty
   database it fails on the `ipam` schema.
3. Start ipamd. It applies pending migrations at startup.

**Version rule:** an older dump restores under a newer ipamd, because migrations
only move forward. A dump from a newer ipamd does not restore under an older
one. `m<N>` in the object name is the newest migration in the dump: start an
ipamd whose `migrations/` include it (the release notes list migrations per
version).

## Test

`make test-helm` runs the chart's backup and restore-check CronJobs in a kind
cluster ([Test with kind](../contributing/kubernetes-locally.md#test-with-kind)).
`make test-backup` is quicker and goes further on the data: it seeds a database,
then runs the CronJob's images against it: `postgres:17` (non-root, read-only
root) dumps, and `amazon/aws-cli` uploads to an S3 bucket served by a container
(`rclone serve s3`) on the compose network. It reads the dump back, restores
into an empty database, starts ipamd on it and compares the export byte for byte
and the audit event count. It needs a container engine and `jq`. As for the
other targets, set your own `IPAM_DB_PORT`, `E2E_PORT` and `E2E_PORT2` (second
ipamd, default 18081) and `COMPOSE_PROJECT_NAME`. The bucket is not versioned or
locked, so those settings are not tested.

## Next steps

- [Upgrade and roll back](upgrade.md)
- [Helm chart reference](../reference/helm-chart.md)
