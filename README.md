# cloud-ipam

[![ci](https://github.com/Nevana/cloudIPAM/actions/workflows/ci.yml/badge.svg)](https://github.com/Nevana/cloudIPAM/actions/workflows/ci.yml)
[![license](https://img.shields.io/github/license/Nevana/cloudIPAM)](LICENSE)

API-first IP address management for multi-cloud estates.

Project site: [cloudipam.dev](https://cloudipam.dev)

cloud-ipam is a single static Go binary (REST API, embedded UI, Prometheus
metrics, alert evaluation) on top of PostgreSQL. PostgreSQL enforces the address
rules itself, not just the application. Access is controlled by IAM in the style
of Google Cloud, with local accounts, Google and Microsoft Entra ID sign-in.

<!-- markdownlint-disable MD033 -->
<p align="center">
  <img src="docs/images/demo.gif" alt="cloud-ipam web UI: dashboard with
  allocation map, explorer, activity view, API reference and an import dry run"
  width="900">
</p>
<!-- markdownlint-enable MD033 -->

## Quick start

You need Docker (or nerdctl) with Compose.

```sh
docker compose up --build -d
open http://localhost:8080
```

Sign in as `admin@cloud-ipam.local` with the password from
`IPAM_ADMIN_PASSWORD` (default `change-me-on-first-login`). The
[getting-started tutorial](docs/tutorials/getting-started.md) loads demo data and
walks you through your first allocation.

## Features

- **Rules the database enforces:** no overlapping siblings, containment, no
  orphaned children, safe under concurrent writers.
- **Auto-allocation:** ask for `prefix_length: 22` and get the lowest free
  range; dry-run any CIDR with `/v1/validate/cidr`.
- **IPv4 and IPv6** side by side, reported per address family.
- **IAM:** built-in roles, inherited bindings, groups, API tokens, local
  accounts, Google, Microsoft Entra ID and generic OIDC.
- **Full audit trail** written by database triggers, with retention and export
  to Elastic and Splunk.
- **Import and export** as YAML, JSON or CSV, atomic, with a dry run that
  reports every problem.
- **Web UI:** capacity dashboard with allocation map, explorer, activity view,
  built-in API reference, keyboard shortcuts.
- **Observability:** JSON logs, Prometheus metrics, health probes, capacity and
  overlap alerts pushed to Alertmanager, Grafana dashboard.
- **OpenAPI 3.1 contract** served at `/openapi.yaml` and `/openapi.json`.

## Documentation

The [documentation index](docs/README.md) groups every page by what you want to
do.

| I want to | Go to |
| --- | --- |
| Try it | [Get started](docs/tutorials/getting-started.md) |
| Run it for my team | [Install on Kubernetes](docs/how-to/install-on-kubernetes.md) |
| Manage it with OpenTofu, Terraform or Crossplane | [Manage as code](docs/how-to/manage-as-code.md) |
| Look up a setting, endpoint or role | [Reference](docs/README.md#reference) |
| Understand the design | [Concepts](docs/explanation/concepts.md) and [architecture](docs/explanation/architecture.md) |
| Report a bug, suggest a feature or ask | [Open an issue](https://github.com/Nevana/cloudIPAM/issues/new/choose) |
| Build and test the code | [Development](docs/contributing/development.md) |

## Status

This is a prototype; see
[Known limitations](docs/explanation/limitations.md). Report vulnerabilities as
described in [SECURITY.md](SECURITY.md).

## Feedback and license

Found a bug, missing a feature or stuck? Please
[open an issue](https://github.com/Nevana/cloudIPAM/issues/new/choose).
The project does not take pull requests from outside;
[CONTRIBUTING.md](CONTRIBUTING.md) explains how to help. Everyone taking part
follows the [Code of Conduct](CODE_OF_CONDUCT.md).

cloud-ipam is licensed under the [GNU AGPL-3.0](LICENSE).
