# Ship audit logs to Elastic or Splunk

This guide sends every audit event to Elastic, Splunk or both, and tells you
what to check when delivery stalls. It is for super admins and platform
engineers.

## Prerequisites

- A super admin account.
- An Elasticsearch or Splunk HTTP Event Collector endpoint, and its token.

## Configure the export

Under Admin → Integrations a super admin can send every audit event to Elastic
(bulk API) and to Splunk (HTTP Event Collector), one or both. A sink is on while
its URL is set, as with Alertmanager; the same fields are in `GET`/`PATCH
/v1/settings`.

| Setting | Meaning |
| --- | --- |
| `elastic_url` | Base URL of Elasticsearch; events go to `POST <url>/_bulk` |
| `elastic_index` | Index or data stream (default `cloud-ipam-audit`). Each event is created with its audit id as `_id`, so a batch sent twice is stored once |
| `elastic_api_key_env` | Optional: name of the variable holding an API key, sent as `Authorization: ApiKey …` |
| `splunk_hec_url` | HEC base URL (`https://splunk:8088`); events go to `/services/collector/event` |
| `splunk_token_env` | Name of the variable holding the HEC token (required with `splunk_hec_url`) |
| `splunk_index`, `splunk_sourcetype` | Optional index; sourcetype (default `cloud-ipam:audit`) |
| `log_export_batch_size`, `log_export_interval_seconds` | Events per request (500) and seconds between rounds (10) |

Tokens are never stored in the database. Put them in environment variables on
the server and enter only the variable's name, which must start with
`IPAM_LOG_EXPORT_` (e.g. `IPAM_LOG_EXPORT_SPLUNK_TOKEN`); the prefix keeps a
settings change from sending any other server variable to an arbitrary URL. The
settings page shows whether the variable is set, the last delivery and the last
error.

## Check delivery

Delivery is at least once. Each sink has a cursor in the database; a round sends
the next batch and moves the cursor only when the sink accepts it. On failure
the batch is sent again after a backoff that doubles from the interval up to 5
minutes. Replicas share the cursor and never send the same batch at once. The
first time a sink is turned on it starts from the oldest event still kept.

A round only takes events of transactions older than every transaction still
running, so the cursor never passes an event that commits late. One writing
transaction left open (a `psql` session idle after `BEGIN; UPDATE …`, say)
therefore holds the export back without any error: `pending` grows on the
settings page while `last_error` stays empty. Look for sessions `idle in
transaction` in `pg_stat_activity`. A long transaction anywhere on the database
server delays export until it ends.

Retention (`audit_retention_days`) waits for every enabled sink: an event is
deleted only once each of them has exported it. A sink that stays broken
therefore stops the purge; turning the sink off releases it. Watch
`ipam_log_export_push_total`, `ipam_log_export_events_total` and
`ipam_log_export_last_success_timestamp_seconds`, and the Prometheus rule
`IpamLogExportFailing`.

## Event format

Each event is the JSON of `GET /v1/audit/{id}` (with `before`, `after` and
`changes`) plus `@timestamp` and `service: "cloud-ipam"`; Elastic receives
`before`, `after` and the `old`/`new` of each change as JSON text, because the
same field has different types across resources and Elastic would reject the
second one; Splunk receives it as the HEC `event`, with `time`, `host` (the
replica's hostname), `source: cloud-ipam` and the configured sourcetype and
index.

## Next steps

- [Audit model](../explanation/audit-model.md)
- [Metrics and alerts](../reference/metrics-and-alerts.md)
