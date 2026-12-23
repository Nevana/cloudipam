# Changelog

Notable changes per release. The project follows
[Semantic Versioning](https://semver.org/); until 1.0 a minor release may
contain breaking changes. The full notes, with artifacts and checksums, are on
the [releases page](https://github.com/Nevana/cloudipam/releases).

## 0.1.0-alpha.3 (2026-12-23)

- Web UI on phones: a tidier top bar and Explorer toolbar; the Zen switch is in
  the account menu.
- Fix: the bottom bar on phones highlights the active tab for users without
  Admin.
- Live demo at <https://demo.cloudipam.dev>, with sample data in the browser.

## 0.1.0-alpha.2 (2026-12-22)

- Access-control fix: the user and group directory (`GET /v1/iam/users`,
  `GET /v1/iam/groups`) is no longer readable by every signed-in user; it now
  requires a super admin or a user who can grant access (`ipam.iam.setPolicy`).
- Website and documentation polish, including refreshed web UI screenshots.

## 0.1.0-alpha.1 (2026-12-22)

First public release, an alpha: anything may still change before 0.1.0.

- Address rules enforced by PostgreSQL: no overlapping ranges, containment, safe
  under concurrent writers; auto-allocation for IPv4 and IPv6.
- IAM with roles, groups, service accounts, API tokens and single sign-on; audit
  trail with export to Elastic and Splunk.
- Web UI with dashboard, explorer, activity view, themes and API reference.
- Import and export, webhooks, capacity forecasting, alerts and alert silences,
  Prometheus metrics, OpenAPI 3.1.
- Helm chart, multi-platform image and the `ipamctl` client. Image and chart are
  signed; the image has an SBOM and provenance.
- Licensed under the GNU AGPL-3.0. The image (`/licenses`) and the `ipamctl`
  downloads carry the license texts of the third-party code compiled into them.
