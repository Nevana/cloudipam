# Test the Helm chart locally

This page deploys the Helm chart to Rancher Desktop (K3s) or to a kind cluster.
It is for contributors who change the chart.

## Prerequisites

- Rancher Desktop for `make k3s-up`; `kind`, `kubectl`, `helm` and a container
  engine for `make test-helm`.

## Make targets

`make k3s-up` deploys the Helm chart to Rancher Desktop's K3s, behind its
Traefik Gateway, and smoke-tests it (`scripts/helm-k3s.sh`). `make k3s-down`
removes the release.

## Rancher Desktop (K3s)

Docker Compose stays the way to run cloud-ipam locally and to run the test
suites. To try the Helm chart itself, `make k3s-up` deploys it to the K3s
cluster that Rancher Desktop ships, and serves it through K3s's bundled Traefik
as the Gateway API implementation:

1. It applies `test/helm/traefik-gateway.yaml`, a `HelmChartConfig` that turns
   on Traefik's `kubernetesGateway` provider and lets routes from every
   namespace attach to its Gateway `kube-system/traefik-gateway` (listener
   `web`, port 80). K3s upgrades Traefik with it once. The Gateway API CRDs
   already come with K3s. If you have your own `traefik` HelmChartConfig, the
   script does not overwrite it; merge the file into yours.
2. It builds the image straight into the cluster's image store (`nerdctl
   --namespace k8s.io build`, or `docker build` with dockerd), so nothing is
   pushed.
3. It starts PostgreSQL and an S3 server from `test/helm/deps.yaml` in the
   namespace `cloud-ipam` (data in emptyDirs, lost when those pods restart),
   creates the Secrets, and installs the chart with `ci/k3s-values.yaml`. The
   HTTPRoute attaches to `traefik-gateway`.
4. It runs `helm test`, waits until the Gateway accepts the HTTPRoute, then
   checks `/readyz`, the UI and a sign-in through Traefik (`curl --resolve`, so
   no DNS is needed), and that a worker leads.

The release stays up. Open `http://ipam.k3s.test` after adding the line the
script prints to `/etc/hosts` (`<Traefik IP> ipam.k3s.test`), and sign in as
`admin@cloud-ipam.local` / `k3s-admin-password-1`. Run it again after code
changes: it rebuilds the image, rolls the pods and, as an upgrade, dumps the
database to the S3 server first. `make k3s-down` removes the release and the
namespace; Traefik keeps its Gateway provider (`kubectl -n kube-system delete
helmchartconfig traefik` undoes it).

Set `K3S_HOST` for another hostname (for example `ipam.localhost`, which
browsers resolve to 127.0.0.1, while Rancher Desktop forwards port 80 to
localhost), `K3S_NAMESPACE`, `K3S_CONTEXT` or `K3S_ADMIN_PASSWORD` (it only
takes effect on the first run, on an empty database; `make k3s-down` resets it).
`K3S_GATEWAY=own make k3s-up` serves it through a Gateway of the chart's own
(`gateway.create`, HTTP on Traefik's `web` entrypoint, port 8000) instead of
attaching to `traefik-gateway`.
If Rancher Desktop's forwarding of `127.0.0.1:6443` is broken, the script talks
to the VM's address with a temporary copy of the kubeconfig and says so;
restarting Rancher Desktop fixes the forwarding.

## Test with kind

`make helm-lint` lints the chart and validates the rendered manifests with
kubeconform. `make test-helm` creates a kind cluster (`KIND_CLUSTER`, default
`cloud-ipam-helm`), builds and loads the image, starts PostgreSQL and an S3
server in it, installs External Secrets Operator (fake provider) and the Gateway
API CRDs, installs the chart with `ci/kind-values.yaml` under the `restricted`
Pod Security profile, and runs `helm test`. It then checks the Secrets, the
HTTPRoute and the managed settings, that exactly one worker leads and a standby
takes over when the leader is deleted, that the leader stored an evaluation and
serves no API, runs the backup and restore-check CronJobs, checks that `helm
upgrade` dumps first, and deletes the cluster (`KEEP_CLUSTER=1` keeps it). It
needs kind, kubectl, helm, Docker or nerdctl, and network access to GitHub and
charts.external-secrets.io.

## Next steps

- [Tests](testing.md)
- [Install on Kubernetes](../how-to/install-on-kubernetes.md)
