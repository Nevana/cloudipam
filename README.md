<!-- markdownlint-disable MD013 MD033 MD041 -->
<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/hero-dark.png">
    <img src="docs/images/hero-light.png" width="640" alt="Four platforms, AWS, Azure, Google Cloud and on-prem, connected to cloudipam. In the AWS stage dev the new subnetwork checkout got the free range 10.20.10.0/24.">
  </picture>
</p>

<h1 align="center">cloudipam</h1>

<p align="center">
  Self-hosted IP address management: ask for a size, get the next free range.
</p>

<p align="center">
  <a href="https://github.com/Nevana/cloudipam/actions/workflows/ci.yml"><img src="https://github.com/Nevana/cloudipam/actions/workflows/ci.yml/badge.svg" alt="CI status"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-blue" alt="License: AGPL-3.0"></a>
</p>

<p align="center">
  <a href="https://cloudipam.dev">Website</a> ·
  <a href="https://demo.cloudipam.dev">Live demo</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="docs/README.md">Documentation</a> ·
  <a href="#opentofu-and-crossplane">OpenTofu and Crossplane</a> ·
  <a href="https://github.com/Nevana/cloudipam/issues/new/choose">Issues</a>
</p>
<!-- markdownlint-enable MD013 MD033 MD041 -->

cloudipam keeps track of the address ranges you use on AWS, Azure, Google Cloud
and on-prem, and hands out new ones. You ask for a `/24` in a stage such as
`prod`; the server picks the lowest free one and records who took it. PostgreSQL
itself refuses ranges that overlap, also when two pipelines ask at the same
moment.

It is a single Go binary with a REST API and a web UI. All it needs is a
PostgreSQL database.

> [!NOTE]
> The current release, `0.1.0-alpha.6`, is an alpha: anything may still change
> before 0.1.0. Read the [known limitations](docs/explanation/limitations.md)
> before you rely on it.

## Quick start

To look around first, open the [live demo](https://demo.cloudipam.dev): the real
web UI with sample networks, running only in your browser.

To run it yourself, you need Git and Docker with Compose. The first start builds
the image from source.

```sh
git clone https://github.com/Nevana/cloudipam.git
cd cloudipam
docker compose up --build -d
```

Open <http://localhost:8080> and sign in as `admin@cloudipam.local` with the
password `change-me-on-first-login`. The
[tutorial](docs/tutorials/getting-started.md) continues from here: it loads demo
data and makes your first allocation.

To run it for a team, [install it on Kubernetes](docs/how-to/install-on-kubernetes.md)
with the Helm chart.

## Features

- **Allocation:** ask for a prefix length and get the lowest free range, or
  check any CIDR with a dry run. IPv4 and IPv6.
- **Rules in the database:** stages and subnetworks stay inside their parent and
  never overlap a sibling, whichever client writes.
- **Access control:** roles on every level of the hierarchy, groups, service
  accounts and API tokens. Sign-in with local accounts, Google, Microsoft Entra
  ID, Okta, Auth0, Keycloak, GitLab or any OIDC provider.
- **Audit trail:** every change with who, when, before and after. Export to
  Elastic and Splunk.
- **Import and export:** YAML, JSON or CSV, all or nothing, with a dry run that
  lists every problem.
- **Monitoring:** Prometheus metrics, capacity alerts and forecasts, a Grafana
  dashboard, and alerts by mail, to Slack, Teams and your own webhook endpoints.

<!-- markdownlint-disable MD013 MD033 -->
<div align="center">
  <details name="tour" open>
    <summary><b>Desktop</b></summary>
    <br>
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="docs/images/demo-desktop-dark.gif">
      <img src="docs/images/demo-desktop-light.gif" width="800" alt="The web UI on a desktop: the dashboard with the allocation map, a new subnetwork payments that gets the next free /24, a search for one of its addresses, and the activity log">
    </picture>
  </details>
  <details name="tour">
    <summary><b>Mobile</b></summary>
    <br>
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="docs/images/demo-mobile-dark.gif">
      <img src="docs/images/demo-mobile-light.gif" width="300" alt="The web UI on a phone: the dashboard with the allocation map, a new subnetwork payments that gets the next free /24, a search for one of its addresses, and the activity log">
    </picture>
  </details>
</div>
<!-- markdownlint-enable MD013 MD033 -->

## How it works

Addresses live in a hierarchy. A subnetwork lies inside its stage, a stage
inside its block, and siblings never overlap.

| Level | Example | What it is |
| --- | --- | --- |
| Org | `aws.acme.internal` | A part of your company on one platform |
| Block | `10.20.0.0/20` | An address range the org owns |
| Stage | `dev`, `10.20.8.0/21` | An environment inside the block |
| Subnetwork | `checkout`, `10.20.10.0/24` | The range of one network, such as a cloud subnet |
| Secondary range | `pods`, `100.64.0.0/16` | An extra range on a subnetwork, for pods or services |

With an API token and the ID of a stage, one request allocates a subnetwork:

```sh
curl -X POST "http://localhost:8080/v1/stages/$STAGE_ID/subnetworks" \
  -H "Authorization: Bearer $IPAM_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name": "checkout", "subnet_type": "internal", "prefix_length": 24}'
```

The response holds the new `cidr`. The [`ipamctl`](docs/reference/cli.md)
command line does the same without `curl`. More in
[Concepts and rules](docs/explanation/concepts.md).

## OpenTofu and Crossplane

| Provider | Use it to |
| --- | --- |
| [OpenTofu provider](https://github.com/Nevana/terraform-provider-cloudipam) | Allocate ranges in the same plan that creates your cloud network |
| [Crossplane provider](https://github.com/Nevana/provider-cloudipam) | Allocate ranges as Kubernetes resources |

[Manage as code](docs/how-to/manage-as-code.md) shows both.

## Documentation

| I want to | Go to |
| --- | --- |
| Try it | [Get started](docs/tutorials/getting-started.md) |
| Run it for my team | [Install on Kubernetes](docs/how-to/install-on-kubernetes.md) |
| Connect our sign-in | [Configure sign-in](docs/how-to/configure-sign-in.md) |
| Look up a setting, endpoint or role | [Reference](docs/README.md#reference) |
| Understand the design | [Architecture](docs/explanation/architecture.md) |
| Build and test the code | [Development](docs/contributing/development.md) |

The [documentation index](docs/README.md) lists every page. Changes per version
are in the [changelog](CHANGELOG.md).

## Feedback

Found a bug, missing a feature or stuck?
[Open an issue](https://github.com/Nevana/cloudipam/issues/new/choose). The
project does not take pull requests from outside;
[CONTRIBUTING.md](CONTRIBUTING.md) explains how you can help. Please report
vulnerabilities privately, as described in [SECURITY.md](SECURITY.md).

## License

[GNU AGPL-3.0](LICENSE)
