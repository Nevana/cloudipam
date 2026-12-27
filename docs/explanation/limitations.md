# Known limitations

cloudipam is an alpha. This page lists what it does not do yet and where it
has limits.

- **IAM scope.** SCIM provisioning is not implemented yet. Entra ID users in too
  many groups get a Graph link instead of a `groups` claim; group sync is then
  skipped and a warning is logged.
- **Audit volume.** The log lives in the main database, partitioned by month
  ([Audit model](audit-model.md#monthly-partitions)); very large estates should
  still ship it to Elastic or Splunk ([Ship audit
  logs](../how-to/ship-audit-logs.md#configure-the-export)) and keep 30–90 days
  in the database.
- **Capacity forecast.** A linear fit over the last 90 days of daily points (at
  least 14). It knows nothing about seasons, planned projects or one-off jumps,
  and history exists only from the time cloudipam has recorded it (or the audit
  log reaches back). Orgs and subnetworks have none.
- **Webhooks.** Delivery is at least once. The 24 hour give-up clock restarts
  when the leader changes, and a webhook cannot use an HTTP proxy.
- **Mail.** Plain text in English, one mail per event, no digest. A password
  reset mail is tried once; if it fails, the user asks again. Invitations go to
  local users only, one at a time. SMTP servers that
  accept only OAuth (XOAUTH2) are not supported.
- **Log export lag.** The exporter only reads events of transactions older than
  every running one, so a long transaction anywhere on the database server
  delays export until it ends. A large import is such a transaction.
- **Status lag.** Replicas that do not lead the workers serve a new evaluation
  up to 5 seconds late, and a failover leaves up to about 10 seconds without a
  leader.
- **Failover after a network partition.** The old leader stops its work when its
  ping fails, but PostgreSQL releases the lock only when it notices the dead
  session, through TCP keepalives (2 hours by default). Lower
  `tcp_keepalives_idle` on the server if failover must be quicker
  ([Architecture](architecture.md#worker-failover)).
- **Single pod.** The single-pod install (`worker.enabled=false`, one replica)
  has no failover: a restart stops the API and the background work until the pod
  is back.
- **No transaction-mode pooler for the workers or migrations.** Leader election
  and the migrate Job need session-level advisory locks, so they must connect to
  PostgreSQL directly.
- **Settings take effect late.** A changed alert interval only applies after the
  current evaluation sleep ends.
- **Some Explorer actions load the whole estate.** Above 500 blocks the Explorer
  loads one level at a time, but filtering the tree by name, *Expand all* and
  following a link to a node that is not loaded load everything for the rest of
  the session ([Large estates](../reference/web-ui.md#large-estates)).

## Next steps

- [Architecture](architecture.md)
