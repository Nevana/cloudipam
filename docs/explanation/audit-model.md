# Audit model

This page explains what cloudipam records for every change, who can see it and
how it is stored.

## Change history

Every change is recorded by database triggers, in the same transaction as the
change itself. Each event records:

- who made it and with which request id
- the before/after snapshots (secrets are never recorded)
- where the resource sat in the hierarchy at that moment, so the history of a
  deleted subnetwork still appears under its stage

Sign-ins, failed sign-ins (with a reason), sign-outs, password resets
by mail and API token changes are recorded too.

- **UI:** every node has a *History* section (that node and everything below
  it). The **Activity** view (`g h`) lists all changes you may see. You can
  filter it by kind, action, actor, time and text, open an event for a
  field-by-field diff, and jump to all other changes made in the same request.
- **API:**
  - `GET /v1/audit?resource_kind=stage&resource_id=…` (add `descendants=false`
    for the node alone; other filters are `kind`, `action`, `actor`,
    `request_id`, `since`, `until`, `q`)
  - `GET /v1/audit/{id}` returns the event with its snapshots.
  - `GET /v1/audit/export` streams NDJSON, for example to a SIEM. The last
    line is
    `{"export":"complete"}` (or `{"export":"failed",...}`); a file
    without it was cut off.
- **Visibility** follows IAM. `ipam.audit.list`, which every built-in role
  includes, shows the history of what you can access. Events about users,
  groups, providers, catalogs, settings and sign-ins are for super admins only.
- **Retention:** Global settings → *Keep history* (`audit_retention_days`,
  default 400; 0 keeps everything). Expired events are purged hourly.

Alert transitions (`alert_firing`, `alert_resolved`) are recorded as events too,
for super admins, because [webhooks](../how-to/set-up-webhooks.md) and the
export read them from here.

The log lives in the main database, in one table partitioned by month (below).
Very large estates should ship it to Elastic or Splunk (below) and keep 30–90
days in the database.

### Monthly partitions

`ipam.audit_log` is partitioned by month on `occurred_at` (UTC), one table per
month (`audit_log_p202701`). Whole months are dropped instead of deleted row by
row, so retention causes no bloat and backups stay small. Nothing changes for
the API, the UI or the exporter: ids stay unique and ordered, and `GET
/v1/audit/{id}` finds an event by id in every partition.

- **Creation:** the leader makes sure the current month and the next two have a
  partition, every hour and at every migration. A row outside every partition
  lands in a default partition (`audit_log_default`) instead of failing the
  write; the next maintenance moves it to its month. The invariant tests check
  that the default partition stays empty.
- **Retention:** a month is dropped as a whole once it ends before the
  retention period and every enabled log sink has exported all of it. Events of
  the month in which the retention boundary falls (and of older months a broken
  sink still holds back) are deleted row by row, as before, so retention is
  exact to the day and not rounded to months.
- **Primary key:** `(id, occurred_at)`, as a partitioned table needs the
  partition column in its keys.
- **Backups and restores:** a partition is an ordinary table; `pg_dump` and
  point-in-time recovery treat it as such. To free space quickly, lower
  `audit_retention_days`; the next hourly run drops the months.

## Next steps

- [Ship audit logs](../how-to/ship-audit-logs.md)
- [Webhook events](../reference/webhook-payloads.md)
