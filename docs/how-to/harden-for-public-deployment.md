# Harden for a public deployment

The defaults are built for running cloudipam on your own machine or inside a
private network. Before you expose an instance to the public internet, work
through the steps below. None of them is a fix for a vulnerability: they close
the gaps that only matter once untrusted clients can reach the server.

This guide is for platform engineers. It assumes you already have cloudipam
running (see [Run a single container](run-a-single-container.md) or
[Install on Kubernetes](install-on-kubernetes.md)) and a reverse proxy, ingress
or gateway in front of it.

## The short checklist

| Do this | Why |
| --- | --- |
| Serve over HTTPS and set a `https://` public URL | Turns on the `Secure` session cookie and HSTS |
| Set the bootstrap admin password, or change the generated one | The default account must not stay reachable |
| Tell cloudipam which proxies to trust | Keeps the sign-in limit per client, not per account |
| Decide who may read `/metrics` | Open by default; restrict it if that is not what you want |

On Kubernetes the chart can enforce the whole list for you: see
[Enforce it with Helm](#enforce-it-with-helm).

## Serve over HTTPS

Terminate TLS in your proxy, ingress or gateway and set
[`IPAM_PUBLIC_URL`](../reference/configuration.md) to the `https://` address
users reach. The scheme is what matters: a `https://` public URL marks the
session cookie `Secure` so it never travels in clear text, and sends
`Strict-Transport-Security` (HSTS, `max-age=31536000`) on every response. With a
`http://` URL both stay off, which is correct for local development but not for
a public instance.

On Kubernetes, set `publicURL` and give the Gateway or HTTPRoute its
certificate (`gateway.create.certificateRefs`, e.g. a `cert-manager` Secret).
OIDC redirect URIs and the links in alerts also use this URL, so set it before
you connect a provider.

## Set the bootstrap admin password

When no super admin exists, cloudipam creates one from
`IPAM_BOOTSTRAP_ADMIN_EMAIL` (default `admin@cloudipam.local`) and
`IPAM_BOOTSTRAP_ADMIN_PASSWORD`. If you leave the password unset, ipamd
generates a random one and logs it **once** at startup — fine for a quick trial,
but easy to miss and impossible to read back later.

For a public instance, set `IPAM_BOOTSTRAP_ADMIN_PASSWORD` to a secret value
(on Kubernetes, `bootstrapAdmin.existingSecret` with the key
`IPAM_BOOTSTRAP_ADMIN_PASSWORD`). The Compose file reads it from
`IPAM_ADMIN_PASSWORD`. If an instance has already started with the well-known
development default, change it before you expose it:

```sh
ipamd reset-password admin@cloudipam.local
```

Better still, connect [single sign-on](configure-sign-in.md) and keep the local
admin only as a break-glass account.

## Tell cloudipam which proxies to trust

Behind a proxy every request arrives from the proxy's address, so the real
client IP is in `X-Forwarded-For`. cloudipam believes that header only for
connections from the addresses in
[`IPAM_TRUSTED_PROXIES`](../reference/configuration.md) (Helm: `trustedProxies`),
a comma-separated list of the proxy addresses or CIDRs.

Set it whenever you run behind a proxy. Without it:

- The failed-sign-in limit (10 per 10 minutes) keys on the email alone, because
  every client would otherwise share the proxy's IP. Anyone who knows an email
  can then lock that account out of local sign-in for up to ten minutes. OIDC
  and API tokens are unaffected. See
  [Login throttling](../explanation/access-model.md#login-throttling).
- Audit events and the per-IP rate-limit bucket record the proxy's address, not
  the client's.

ipamd logs a warning at startup while `IPAM_TRUSTED_PROXIES` is unset.

## Decide who may read `/metrics`

`/metrics` is **open by default**, with no authentication. That is deliberate:
unauthenticated scraping is how Prometheus normally works, and the endpoint
exposes only operational counters (request rates, utilization, pool stats), no
IPAM data and no secrets. On a typical deployment the endpoint sits on an
internal network that only Prometheus can reach, and you can leave it open.

If your `/metrics` is reachable from somewhere you would rather it were not, you
have two options, and you can use both:

- Restrict it at the network layer — a `NetworkPolicy`, firewall rule or a proxy
  that does not route `/metrics` from outside. The chart's `networkPolicy`
  limits the metrics port to the ingress controller and Prometheus.
- Require a token: set [`IPAM_METRICS_TOKEN`](../reference/configuration.md)
  (Helm: `metrics.tokenSecret`) and the endpoint then needs
  `Authorization: Bearer <token>`. Point your scraper's bearer token at the same
  value; the chart's `ServiceMonitor` wires this up for you.

Leaving `/metrics` open is a supported choice, not an oversight — only turn the
token on if your threat model calls for it.

## Enforce it with Helm

The chart has a `strict` switch that fails the render unless the instance is
configured for production. With `strict: true` the chart refuses to install
unless all of these are set:

- `publicURL` is a real `https://` URL
- `trustedProxies` is set
- `metrics.tokenSecret` is set
- `bootstrapAdmin.existingSecret` is set
- `mfa.keySecret` is set (so local admins can use two-factor sign-in; see
  [Two-factor sign-in](configure-sign-in.md#two-factor-sign-in))

Turn it on once the values above are in place, so a later change cannot
accidentally ship an instance without them.

## Next steps

- [Configure sign-in](configure-sign-in.md) — connect an identity provider and
  turn on two-factor sign-in.
- [Configuration reference](../reference/configuration.md) — every environment
  variable in one place.
- [Access model](../explanation/access-model.md) — how authorization and sign-in
  throttling work.
