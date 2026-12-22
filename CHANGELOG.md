# Changelog

Notable changes per release. The project follows
[Semantic Versioning](https://semver.org/); until 1.0 a minor release may
contain breaking changes. The full notes, with artifacts and checksums, are on
the [releases page](https://github.com/Nevana/cloudIPAM/releases).

## Unreleased

- License changed from proprietary to the GNU AGPL-3.0.
- Code of conduct added.
- The image (`/licenses`) and the `ipamctl` downloads carry the license texts of
  the third-party code compiled into them.

## v0.1.0-rc.4 (2026-12-06)

- Web: animated dashboard panels, figures and utilization; animated unfolding
  in the explorer tree.
- CI: updated `setup-helm`, `setup-node`, `login-action` and `cosign-installer`.

## v0.1.0-rc.3 (2026-12-06)

- Web: the favicon follows the selected theme.
- Deploy: the Rancher Desktop LAN install is removed.

## v0.1.0-rc.2 (2026-12-06)

Breaking changes when upgrading from rc.1, in short (details and upgrade steps
in the [release notes](https://github.com/Nevana/cloudIPAM/releases/tag/v0.1.0-rc.2)):

- Helm chart values changed. Unchanged rc.1 values silently drop settings, for
  example `ingress.*`, which is replaced by the Gateway API values.
- Migration 0025 allows one identity provider per kind and stops the upgrade if
  you configured two of the same kind.
- `GET /v1/audit/export` now ends with a status line, which parsers must skip.

Added: capacity forecasting, webhooks, alert silences, four more sign-in
providers and a GitOps-friendly Helm chart.

## v0.1.0-rc.1 (2026-11-27)

First release candidate: rules enforced by PostgreSQL, auto-allocation, IPv4 and
IPv6, IAM, audit trail, import and export, web UI, Prometheus metrics, OpenAPI
3.1, Helm chart and the `ipamctl` client.
