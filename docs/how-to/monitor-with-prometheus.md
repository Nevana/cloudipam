# Monitor with Prometheus and Grafana

This guide connects Prometheus, Alertmanager and Grafana to cloudipam. It is
for platform engineers.

## Prerequisites

- Prometheus, and optionally Alertmanager and Grafana.

## Connect your monitoring

This repository does not run them locally. On Kubernetes, the Helm chart can
render, all off by default:

- `metrics.serviceMonitor.enabled`: a `ServiceMonitor` for `/metrics`.
- `metrics.prometheusRule.enabled`: the `PrometheusRule` with the alert rules,
  which Prometheus sends to Alertmanager.
- `metrics.dashboard.enabled`: the Grafana dashboard, as a `ConfigMap` for a
  Grafana sidecar (`mode: configmap`, the `grafana_dashboard` label) or as a
  `GrafanaDashboard` for the Grafana Operator (`mode: grafanaOperator`, with
  `instanceSelector` naming your Grafana).

Elsewhere, point your own Prometheus at the API's `/metrics` and load
`deploy/helm/cloudipam/files/dashboard.json` into Grafana. Set
`settings.alertmanager_url` (Admin → Integrations) to push alerts to your
Alertmanager.

## Silence an alert you accept

Some alerts describe a state you chose: a stage that is full on purpose, or an
overlap with another org that NAT already handles. Silence those, so the real
ones stand out.

1. Open the alerts list in the top bar and pick **Silence** on the alert.
2. Give a reason and a duration (1, 7 or 30 days, no end date or a date).
3. Save. At the next evaluation the alert leaves the list and the count, is
   resolved once in Alertmanager and is sent to webhooks as `alert.silenced`.

A silence covers one alert on one block or stage: a silenced
`IpamCapacityWarning` still lets `IpamCapacityCritical` through. An overlap alert
is about one range and names every block that shares it; a silence covers one of
these blocks, and the alert goes away once none of its overlaps is left. An
overlap in a block (`IpamSecondaryRangeOverlap`) is silenced as a whole, for its
range. You need
`ipam.alerts.silence` on the node, which editors and owners have; for an
overlap, on your own block. Admin → **Alert silences** lists every silence you
can see. Turn one off and on with its switch, edit its reason or end date, or
delete it. When it is turned off, deleted or past its end date, the alert comes
back at the next evaluation with its original start time (`alert.unsilenced`).
The API is `/v1/alert-silences`.

Silence an alert when the state is right for now. When the same alert is noise
everywhere, raise `utilization_warning_threshold` or
`utilization_critical_threshold` (Admin → Global settings) instead. When many
orgs use the same range on purpose, such as the default network of a cloud, add
it to *Accepted overlaps* there (`accepted_overlap_ranges`): overlaps that lie
inside an accepted range raise no alert. Silences in
Alertmanager itself still work for the alerts cloudipam pushes there; a
silence here also hides the alert in the UI, in `GET /v1/alerts` and from
webhooks.

## Next steps

- [Metrics and alerts](../reference/metrics-and-alerts.md)
- [Ship audit logs](ship-audit-logs.md)
