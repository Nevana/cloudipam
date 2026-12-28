# Metrics, probes and alerts

This page lists the logs, metrics, probes, alerts and the capacity forecast of
cloudipam.

- **Logs:** one JSON line per request (`slog`), with `request_id`, matched
  route, status and duration. `IPAM_LOG_LEVEL=debug` also logs probe and static
  requests.
- **`/metrics`:** request rate and latency, allocations per level, utilization
  ratio per block and stage (labelled by `family`; stage metrics use the `stage`
  label, which is the stage name), rejection counters by error code, DB pool
  stats, alert evaluator telemetry (`ipam_alert_eval_*`,
  `ipam_alertmanager_push_total`) and log export counters. The full catalog is
  in the OpenAPI `observability` tag. Set `IPAM_METRICS_TOKEN` to require
  `Authorization: Bearer <token>`.
- **`/healthz`** is the liveness probe. **`/readyz`** checks the database and
  that no migrations are pending. `ipamd healthcheck` does the same from inside
  the distroless image.
- **`/v1/alerts`** returns `IpamCapacityWarning`, `IpamCapacityCritical`,
  `IpamCapacityExhaustionSoon`, `IpamCrossOrgOverlap` and
  `IpamSecondaryRangeOverlap` in Alertmanager v2 format (a block, whose figure is
  space carved into stages, only ever raises the warning), scoped by IAM like
  capacity: only alerts for nodes you hold a read grant on, and overlaps with
  another org's hidden block show it as `"another org"`. Critical alerts come
  first, `limit` and `offset` return a page, and the headers `X-Total-Count` and
  `X-Critical-Count` count all of them. When
  `settings.alertmanager_url` is set, the service also pushes all of them,
  unredacted, to Alertmanager.
- **Overlaps between orgs:** one alert per range. CIDRs are nested or apart, so
  everything inside the widest shared range is one group: `10.0.0.0/8` in one org
  with `10.1.0.0/16` and `10.2.0.0/16` in two others is one alert with
  `cidr="10.0.0.0/8"`. `nodes` lists the blocks (up to 100, `nodes_total` counts
  them), and the annotations name the first ones. When an org joins or leaves,
  the alert keeps its labels and start time. When you may not see the widest
  block, you get one alert for each range of yours inside it. Overlaps inside
  `accepted_overlap_ranges` raise no alert.
- **Overlaps in a block:** `IpamSecondaryRangeOverlap` fires when a secondary
  range overlaps another subnetwork of its block, or a secondary range of one:
  one alert per block and widest range, with the labels `org`, `block` and
  `cidr`. Accepted ranges and hidden networks work as above.
- **Silences:** `/v1/alert-silences` hides one alert on one block or stage, a
  block's cross-org overlaps, or one overlapping range in a block (see
  [Silence an alert you accept](../how-to/monitor-with-prometheus.md#silence-an-alert-you-accept)).
  A silence is active while it is on and before its `expires_at`. Silenced
  alerts carry `status.silencedBy`, are left out of `GET /v1/alerts` unless you
  pass `?silenced=include` or `only`, are counted as `silenced` in
  `GET /v1/status` and are not pushed to Alertmanager. Every change to a
  silence is in the audit log (kind `alert_silence`, super admins only), and
  the alert transitions as `alert_silenced` and `alert_unsilenced`.
- **Capacity forecast:** the leader records the capacity of every block and
  stage once per day (UTC; the last write of the day wins, so a day's point is
  the state at its last hourly write) in `ipam.capacity_history`, kept for
  `audit_retention_days`. At the first migration the history is rebuilt from the
  audit log for the days it still holds. A linear fit over the last 90 days (at
  least 14 points) gives `forecast: {exhausts_at, per_day, based_on_days}` on
  block and stage responses and in `GET /v1/status` (`running_out_soonest`, per
  family, earliest first, which the dashboard offers as the panel *Running out
  soonest*). `exhausts_at` is `null` when the trend is flat or falling.
  `GET /v1/blocks/{id}/capacity-history` and `GET
  /v1/stages/{id}/capacity-history` return the series (`from`, `to` as dates);
  they follow the rule of `capacity`, so a node you can only see as an ancestor
  of a grant has none. IPv4 and IPv6 are never added: each node has one family.
  The block and stage pages draw the trend with the forecast dashed. The alert
  `IpamCapacityExhaustionSoon` (a warning) fires when a forecast ends within
  `capacity_exhaustion_alert_days` (Global settings → *Forecast alert*, default
  30; 0 turns it off).
- **Webhooks** for Slack, Teams and signed JSON, and **email**: see [Set up
  webhooks](../how-to/set-up-webhooks.md) and [Send mail](../how-to/send-mail.md).
  Metric `ipam_webhook_deliveries_total{target,result}`.
- **Audit log export** to Elastic and Splunk: see [Ship audit logs](../how-to/ship-audit-logs.md#configure-the-export).
- **Prometheus rules** (`files/alerts.yml` in the Helm chart, the same rules as
  `deploy/helm/cloudipam/files/alerts.yml`) add: exhaustion forecast (`predict_linear`),
  conflict spikes, pool saturation, error rate, service down,
  `IpamAlertEvaluatorStale`, `IpamAlertEvaluatorMissing` (no worker reports),
  `IpamAlertmanagerPushFailing` and `IpamLogExportFailing`.

## Next steps

- [Monitor with Prometheus and Grafana](../how-to/monitor-with-prometheus.md)
- [Set up webhooks](../how-to/set-up-webhooks.md)
- [Ship audit logs](../how-to/ship-audit-logs.md)
