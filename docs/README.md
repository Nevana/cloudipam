# cloudipam documentation

cloudipam is a self-hosted IP address manager for your clouds and your data
centre.

New here? Start with these three pages:

1. [Get started with Docker Compose](tutorials/getting-started.md) runs it on
   your computer.
2. [Concepts and rules](explanation/concepts.md) explains orgs, blocks, stages
   and subnetworks.
3. [Install on Kubernetes](how-to/install-on-kubernetes.md) sets it up for your
   team.

The sections below list every page: tutorials to learn, how-to guides for one
task, reference to look things up, explanation for the background.

## Tutorials

Learn by doing, from nothing to a working result.

| Page | What you do |
| --- | --- |
| [Get started with Docker Compose](tutorials/getting-started.md) | Start cloudipam, load demo data and make your first allocation |

## How-to guides

Steps for one task. Each page assumes you know the basics.

| Page | What you do |
| --- | --- |
| [Install on Kubernetes](how-to/install-on-kubernetes.md) | Install with Helm, expose it, restrict the network |
| [Run a single container](how-to/run-a-single-container.md) | Run cloudipam without Kubernetes or Compose |
| [Configure sign-in](how-to/configure-sign-in.md) | Connect Google, Entra ID or OIDC, set up two-factor sign-in |
| [Automate with API tokens](how-to/automate-with-tokens.md) | Create tokens and service accounts |
| [Manage as code](how-to/manage-as-code.md) | Use the OpenTofu or the Crossplane provider |
| [Import and export](how-to/import-and-export.md) | Load and export networks in the web UI |
| [Set up webhooks](how-to/set-up-webhooks.md) | Notify Slack, Teams or an HTTPS endpoint |
| [Send mail](how-to/send-mail.md) | Connect your mail server for invitations, password resets and alerts |
| [Ship audit logs](how-to/ship-audit-logs.md) | Send audit events to Elastic or Splunk |
| [Monitor with Prometheus and Grafana](how-to/monitor-with-prometheus.md) | Scrape metrics, load rules and the dashboard |
| [Harden for a public deployment](how-to/harden-for-public-deployment.md) | TLS, the admin password, trusted proxies and `/metrics` before going public |
| [Back up and restore](how-to/back-up-and-restore.md) | Set up dumps, test them, restore |
| [Upgrade and roll back](how-to/upgrade.md) | Move between versions |
| [Run a public demo](how-to/run-a-public-demo.md) | Let strangers read a sample server without a password |
| [Verify a release](how-to/verify-a-release.md) | Check signatures and the SBOM |

## Reference

Facts to look up.

| Page | Contents |
| --- | --- |
| [Configuration](reference/configuration.md) | Environment variables, `ipamd` commands, image |
| [API](reference/api.md) | Authentication and endpoints; links to the OpenAPI contract |
| [Command line](reference/cli.md) | `ipamctl` |
| [Web UI](reference/web-ui.md) | Dashboard, navigation, shortcuts |
| [Permissions and roles](reference/permissions-and-roles.md) | Built-in roles, custom roles, every permission |
| [Metrics, probes and alerts](reference/metrics-and-alerts.md) | What cloudipam exposes for monitoring |
| [Import and export formats](reference/import-export-formats.md) | YAML, JSON and CSV, import rules |
| [Webhook events and payloads](reference/webhook-payloads.md) | Events, signed JSON, delivery |
| [Helm chart](reference/helm-chart.md) | What the chart deploys |
| [Versioning and support](reference/versioning-and-support.md) | SemVer, upgrade paths, supported versions |

## Explanation

Background that helps you understand the design.

| Page | Contents |
| --- | --- |
| [Concepts and rules](explanation/concepts.md) | Hierarchy, rules in the database, allocation, glossary |
| [Architecture](explanation/architecture.md) | Components, roles, failover |
| [Access model](explanation/access-model.md) | Inheritance, super admins, sign-in throttling |
| [Audit model](explanation/audit-model.md) | What is recorded and how it is stored |
| [Known limitations](explanation/limitations.md) | What cloudipam does not do yet |

## Contributing

Feedback goes into issues: see [CONTRIBUTING.md](../CONTRIBUTING.md). These
pages are for building and changing the code yourself.

| Page | Contents |
| --- | --- |
| [Development](contributing/development.md) | Run locally, ports, migrations, rules, commits |
| [Tests](contributing/testing.md) | Test suites and when to run them |
| [Test the Helm chart locally](contributing/kubernetes-locally.md) | K3s and kind |
| [Project layout](contributing/project-layout.md) | Which directory holds what |
| [Publish the website](contributing/website.md) | Deploy `site/` to cloudipam.dev |
| [Publish the demo](contributing/demo.md) | Build and deploy `demo/` to demo.cloudipam.dev |
