# Changelog

<!-- markdownlint-configure-file { "MD013": false, "MD024": { "siblings_only": true } } -->

All notable changes to cloudipam are documented in this file. The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html); until 1.0 a minor release may contain breaking changes.

<!--
The release workflow publishes the section of a version as its release notes.

- Add a line under Unreleased in the pull request that makes the change, with a link to it.
- Use Added, Changed, Deprecated, Removed, Fixed and Security, in this order. Leave out empty ones.
- Write for people who run or use cloudipam: what changes for them, not how it was built. Skip website, CI, tests and refactoring.
- Say everything once and link the docs for details, with full URLs. Keep each entry on one line: release notes show line breaks.
- Start what breaks compatibility with **Breaking:** and say what to do before the upgrade.
- For a release, rename Unreleased to the version and date, start with one or two sentences (what it brings, who should upgrade soon), add a new empty Unreleased, and update the links at the end of the file.
-->

## [Unreleased]

### Added

- **SBOM as a download.** The GitHub release has the software bill of materials of the image as an SPDX file for each platform, so you no longer need `docker buildx` to read it. See [Verify a release](https://github.com/Nevana/cloudipam/blob/main/docs/how-to/verify-a-release.md). ([#67](https://github.com/Nevana/cloudipam/pull/67))

### Fixed

- `/metrics` accepts the token set in `IPAM_METRICS_TOKEN` (Helm: `metrics.tokenSecret`) on every server. Before, only workers did; all others answered `401`, so Prometheus could not scrape them. ([#68](https://github.com/Nevana/cloudipam/pull/68))

## [0.1.0-alpha.6] - 2026-12-28

cloudipam finds more overlaps, brings deleted subnetworks back and copes with large estates. If you use the alert `IpamCrossOrgOverlap` in Alertmanager or webhooks, read the breaking change before the upgrade.

### Added

- **Invite users by mail.** With a mail server, a super admin enters only the email address, and the new user chooses the password with the mailed link. The link is valid for 24 hours, which you can change in the global settings or in the deployment. Before, the admin had to pass on a first password. See [Invite users](https://github.com/Nevana/cloudipam/blob/main/docs/how-to/send-mail.md#invite-users). ([#48](https://github.com/Nevana/cloudipam/pull/48))
- **Search by name in the API and `ipamctl`.** `GET /v1/search?q=` and `ipamctl search` find orgs, blocks, stages, subnetworks and secondary ranges by a part of their name or the start of their CIDR. ([#63](https://github.com/Nevana/cloudipam/pull/63))
- **Import up to 100,000 resources.** The full export of a large estate can be imported again; the limit was 1,000 resources and 5 MB, now it is 100,000 and 20 MB. Above 1,000 resources the import runs in the background: `POST /v1/import` answers `202` with a job, and the web UI and `ipamctl` show its progress. It is still all or nothing. See [Import and export formats](https://github.com/Nevana/cloudipam/blob/main/docs/reference/import-export-formats.md#behaviour). ([#63](https://github.com/Nevana/cloudipam/pull/63))
- **Overlapping secondary ranges are found.** A pod or service range that overlaps another subnetwork of the same block, or a secondary range of one, now shows a warning in the form and raises the alert `IpamSecondaryRangeOverlap`. Set `secondary_range_overlap` to `reject` to refuse such ranges. See [Secondary ranges and other subnetworks](https://github.com/Nevana/cloudipam/blob/main/docs/explanation/concepts.md#secondary-ranges-and-other-subnetworks). ([#63](https://github.com/Nevana/cloudipam/pull/63))
- **Deleted subnetworks can be restored.** They go to the trash with their secondary ranges, labels and role bindings, like orgs, blocks and stages. ([#63](https://github.com/Nevana/cloudipam/pull/63))
- **Wait before a range is reused.** With the global setting `reuse_delay_days`, auto-allocation leaves the range of a deleted subnetwork alone for up to 365 days, so old firewall rules and DNS records do not point at a new network. Off by default. See [Wait before a range is reused](https://github.com/Nevana/cloudipam/blob/main/docs/explanation/concepts.md#wait-before-a-range-is-reused). ([#63](https://github.com/Nevana/cloudipam/pull/63))
- **Accepted overlaps.** Ranges that several orgs use on purpose, such as `172.31.0.0/16`, raise no overlap alert once you add them to the global setting `accepted_overlap_ranges`. ([#63](https://github.com/Nevana/cloudipam/pull/63))
- **Alerts by mail as a digest.** With `digest` on, an email target gets one mail for everything new instead of one per event. See [Send alerts](https://github.com/Nevana/cloudipam/blob/main/docs/how-to/send-mail.md#send-alerts). ([#63](https://github.com/Nevana/cloudipam/pull/63))

### Changed

- **Breaking:** `IpamCrossOrgOverlap` is one alert per range with all blocks that share it, instead of one per pair of blocks: 50 orgs with the same range gave 1,225 alerts and now give one. Its labels name only the range (`cidr`); `org`, `block`, `other_org`, `other_block` and `other_cidr` are gone, so change Alertmanager routes and webhook receivers that use them. In the API, `nodes` lists the blocks. Silences keep working. Read [Upgrade to 0.1.0-alpha.6](https://github.com/Nevana/cloudipam/blob/main/docs/how-to/upgrade.md#upgrade-to-010-alpha6) before a rolling update. See [Metrics and alerts](https://github.com/Nevana/cloudipam/blob/main/docs/reference/metrics-and-alerts.md). ([#63](https://github.com/Nevana/cloudipam/pull/63))
- **Stricter passwords for local users.** A new password needs three of these: lower case, upper case, digits, other characters; from 20 characters on, any mix will do. Existing passwords keep working. See [Passwords](https://github.com/Nevana/cloudipam/blob/main/docs/explanation/access-model.md#passwords). ([#48](https://github.com/Nevana/cloudipam/pull/48))

### Fixed

- The dashboard and the alert list stay fast when many blocks of different orgs overlap; the list loads 50 alerts at a time, and `GET /v1/status` returns the first 100 with the counts of all. ([#63](https://github.com/Nevana/cloudipam/pull/63))
- Exports and imports keep the deletion protection of orgs, blocks and stages. Before, an imported org or stage was unprotected and nothing said so. Files without `deletion_protection` import as before. See [Import and export formats](https://github.com/Nevana/cloudipam/blob/main/docs/reference/import-export-formats.md#behaviour). ([#63](https://github.com/Nevana/cloudipam/pull/63))
- The search in the top bar finds every stage and subnetwork in estates with more than 500 blocks. Before, it missed those that were not loaded yet and said that nothing matched. ([#63](https://github.com/Nevana/cloudipam/pull/63))
- On phones, an org with a long name no longer makes the dashboard scroll sideways. ([#63](https://github.com/Nevana/cloudipam/pull/63))

## [0.1.0-alpha.5] - 2026-12-27

cloudipam can now send mail: password resets for local users, and alerts to any address. Nothing changes until you set up a mail server.

### Added

- **Mail through your own SMTP server.** Off until you set `IPAM_SMTP_HOST`. See [Send mail](https://github.com/Nevana/cloudipam/blob/main/docs/how-to/send-mail.md). ([#44](https://github.com/Nevana/cloudipam/pull/44))
- **Password reset by mail.** Local users who forgot their password get a link from the sign-in page, so nobody has to run `ipamd reset-password` on the server. ([#44](https://github.com/Nevana/cloudipam/pull/44))
- **Alerts by mail.** A new target kind `email` sends capacity and overlap alerts to a list of addresses, next to Slack, Teams and JSON webhooks. ([#44](https://github.com/Nevana/cloudipam/pull/44))

### Fixed

- The Helm chart accepts the webhook events `alert.silenced` and `alert.unsilenced` in `managedSettings`. ([#44](https://github.com/Nevana/cloudipam/pull/44))

## [0.1.0-alpha.4] - 2026-12-24

You can now open a cloudipam server to the public as a read-only demo. Upgrade soon if people without admin rights use your server: they could read its settings until now.

### Added

- **Read-only demo mode.** With `IPAM_DEMO=on`, visitors explore the web UI, the API and `ipamctl` without an account and cannot change your data. Use a separate server with made-up data, because visitors can read all of it. See [Run a public demo](https://github.com/Nevana/cloudipam/blob/main/docs/how-to/run-a-public-demo.md). ([#34](https://github.com/Nevana/cloudipam/pull/34))
- **Guide for servers on the internet.** What to set before you expose cloudipam: HTTPS, the admin password, trusted proxies and metrics. See [Harden for a public deployment](https://github.com/Nevana/cloudipam/blob/main/docs/how-to/harden-for-public-deployment.md). ([#35](https://github.com/Nevana/cloudipam/pull/35))

### Fixed

- On phones, the arrow of a row in the Explorer opens that row, not the one selected before. ([#28](https://github.com/Nevana/cloudipam/pull/28))
- The utilization figure on the dashboard no longer breaks into several lines in narrow windows. ([#28](https://github.com/Nevana/cloudipam/pull/28))
- On phones, the sign-in page scrolls in landscape, "Create token" is no longer cut off, and the pencil in the access table is easier to tap. ([#34](https://github.com/Nevana/cloudipam/pull/34))

### Security

- **Settings are for admins only.** Every signed-in user could read the full server settings, such as the Elastic, Splunk and Alertmanager addresses, webhooks and the MFA policy. Now only super admins can; everyone else gets just the few values the web UI needs. No secrets were exposed. Affects 0.1.0-alpha.3 and older. ([#32](https://github.com/Nevana/cloudipam/pull/32))

## [0.1.0-alpha.3] - 2026-12-23

The web UI is tidier on phones, and you can try cloudipam in the browser. If you still run 0.1.0-alpha.1, upgrade soon because of the security fix in 0.1.0-alpha.2.

### Added

- Live demo at [demo.cloudipam.dev](https://demo.cloudipam.dev), with sample data in the browser. ([#19](https://github.com/Nevana/cloudipam/pull/19))

### Changed

- On phones, the top bar and the Explorer toolbar are tidier, and the Zen switch is in the account menu. ([#22](https://github.com/Nevana/cloudipam/pull/22))

### Fixed

- On phones, the bottom bar highlights the active tab for users without Admin. ([#22](https://github.com/Nevana/cloudipam/pull/22))

## [0.1.0-alpha.2] - 2026-12-23

A security fix for who may read the user directory. Upgrade soon if several people use your server.

### Security

- **The user directory is restricted.** Every signed-in user could list all users and groups (`GET /v1/iam/users`, `GET /v1/iam/groups`), including emails and who is super admin or has no two-factor sign-in. Now only super admins and users who can grant access (`ipam.iam.setPolicy`) can. Affects 0.1.0-alpha.1. ([#17](https://github.com/Nevana/cloudipam/pull/17))

## [0.1.0-alpha.1] - 2026-12-22

First public release of cloudipam, a self-hosted IP address manager for AWS, Azure, Google Cloud and on-prem. It is an alpha: anything may still change before 0.1.0.

### Added

- **No overlapping ranges.** PostgreSQL enforces the address rules, also when several people or pipelines allocate at the same time. cloudipam picks the next free IPv4 or IPv6 range for you.
- **Access control and audit.** Roles, groups, service accounts, API tokens and single sign-on. The audit trail can be exported to Elastic and Splunk.
- **Web UI.** Dashboard, explorer, activity view, themes and a built-in API reference.
- **Automation.** An OpenAPI 3.1 API, webhooks, import and export, and the `ipamctl` command line client.
- **Operations.** Capacity forecasts, alerts and silences, Prometheus metrics, and a Helm chart with migrations and backups.
- **Signed artifacts.** Image and chart are signed; the image has an SBOM and provenance. The image (`/licenses`) and the `ipamctl` downloads carry the license texts of third-party code.

[Unreleased]: https://github.com/Nevana/cloudipam/compare/0.1.0-alpha.6...HEAD
[0.1.0-alpha.6]: https://github.com/Nevana/cloudipam/compare/0.1.0-alpha.5...0.1.0-alpha.6
[0.1.0-alpha.5]: https://github.com/Nevana/cloudipam/compare/0.1.0-alpha.4...0.1.0-alpha.5
[0.1.0-alpha.4]: https://github.com/Nevana/cloudipam/compare/0.1.0-alpha.3...0.1.0-alpha.4
[0.1.0-alpha.3]: https://github.com/Nevana/cloudipam/compare/0.1.0-alpha.2...0.1.0-alpha.3
[0.1.0-alpha.2]: https://github.com/Nevana/cloudipam/compare/0.1.0-alpha.1...0.1.0-alpha.2
[0.1.0-alpha.1]: https://github.com/Nevana/cloudipam/commits/0.1.0-alpha.1
