# Webhook events, payloads and delivery

This page lists the webhook events, the signed JSON payload and the delivery
rules.

## Events

| Event | When |
| --- | --- |
| `alert.firing` | a capacity alert starts (`IpamCapacityWarning`, `IpamCapacityCritical`, `IpamCapacityExhaustionSoon`) |
| `alert.resolved` | an alert ends; not sent for a silenced alert |
| `alert.silenced` | a silence starts hiding a firing alert |
| `alert.unsilenced` | that silence is turned off, deleted or expires while the alert still fires |
| `overlap.detected` | a range starts to be used in more than one org (`IpamCrossOrgOverlap`); an org that joins or leaves later changes the alert and sends no event. Also when a secondary range starts to overlap another network of its block (`IpamSecondaryRangeOverlap`) |
| `node.created` | an org, block, stage, subnetwork or secondary range is created |
| `node.deleted` | one of them is deleted (also by a cascade) |

Alerts are sent when they change state, not at every evaluation. A target with
no events selected receives all of them. An email target with `digest` on gets
one mail for all events since the last one, with up to 100 of them described.
The events of one evaluation always arrive together.

## Generic JSON

```json
{"id": "evt_1042", "type": "node.deleted", "occurred_at": "2027-01-02T03:04:05Z", "actor": "alice@example.com",
 "resource": {"kind": "subnetwork", "id": "…", "name": "web", "cidr": "10.0.4.0/24",
              "path": [{"kind": "org", "id": "…"}, {"kind": "block", "id": "…"}, {"kind": "stage", "id": "…"}]}}
```

Alert events carry `"alert": {"labels": {…}, "annotations": {…}}` instead of
`resource`. `id` is the audit event id, so a receiver can drop a repeat.

Requests are signed so the receiver can verify them and reject replays:

- `X-IPAM-Timestamp`: Unix seconds.
- `X-IPAM-Signature`: `sha256=` and the hex HMAC-SHA256, keyed with the secret,
  of `<timestamp>.<raw body>`.
- `X-IPAM-Event` and `X-IPAM-Delivery`: the event type and id.

```python
import hashlib, hmac, time

def verify(secret: bytes, headers, body: bytes, max_age=300) -> bool:
    ts = headers["X-IPAM-Timestamp"]
    if abs(time.time() - int(ts)) > max_age:
        return False  # too old: a replay
    want = "sha256=" + hmac.new(secret, ts.encode() + b"." + body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(want, headers["X-IPAM-Signature"])
```

## Delivery

Delivery runs on the leader replica, one cursor per target in the database,
reading the [audit log](../explanation/audit-model.md) in order like the log
export. No event is lost across a restart or a failover; delivery is at least
once, so a crash between the request and the cursor update can send one event
twice (use `id`). Alert transitions are written to the audit log as
`alert_firing` and `alert_resolved` events (super admins only), which is also
where the Elastic and Splunk exports see them.

A failing target is retried with a backoff that doubles up to 5 minutes. It does
not delay other targets or the log export. After 24 hours of failures the event
is given up and counted in `failed_total`. A new target starts at the end of the
log and does not replay history. Webhooks do not hold back the audit retention
(the log export does), so events a target has not received by the time they are
purged are lost; the 24 hour limit is far shorter than any retention.
Responses other than 2xx count as failures; redirects are not followed.

The settings page shows each target's state: missing variables, the last error,
and the last event handled. Metric:
`ipam_webhook_deliveries_total{target,result}` with `result` `ok`, `error` or
`failed` (given up).

## Next steps

- [Set up webhooks](../how-to/set-up-webhooks.md)
