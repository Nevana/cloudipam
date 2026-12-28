# Manage cloudipam as code

This guide manages the address hierarchy, the catalogs and IAM objects from
OpenTofu, or from Kubernetes with Crossplane, instead of the web
UI. It is for platform engineers who keep infrastructure in Git.

Both providers cover the same objects: orgs, blocks, stages, subnetworks,
secondary ranges, hyperscalers, stage and subnet types, custom roles, role
bindings, users, groups, service accounts and their tokens, identity providers
and the global settings. The OpenTofu provider also manages webhooks. Both let the server pick a free range when you give a prefix length. Both
are alphas: anything may still change before 0.1.0.

| | OpenTofu | Crossplane |
| --- | --- | --- |
| Repository | [terraform-provider-cloudipam](https://github.com/Nevana/terraform-provider-cloudipam) | [provider-cloudipam](https://github.com/Nevana/provider-cloudipam) |
| Install | OCI package `ghcr.io/nevana/terraform-provider-cloudipam` (OpenTofu 1.10 or newer) | Package `ghcr.io/nevana/provider-cloudipam` |
| Runs | When you run `tofu apply` | Continuously in the cluster; corrects drift |
| Reads existing objects | Data sources | Management policy `Observe` |
| Token secrets | In the state, or ephemeral with OpenTofu 1.11 | In a Kubernetes Secret |

## Prerequisites

- A running cloudipam, version 0.1.0-alpha.1 or later. Inviting local users needs
  0.1.0-alpha.6 or later.
- A service account with a token and the roles for what you manage
  ([Automate with API tokens](automate-with-tokens.md#service-accounts)): for
  example `roles/ipam.allocator` on a stage to allocate subnetworks. Catalogs and
  settings need an admin, IAM objects a super admin.

## Use OpenTofu

1. Tell OpenTofu where to find the provider, in the CLI configuration
   (`~/.tofurc`, on Windows `%APPDATA%\tofu.rc`):

   ```hcl
   provider_installation {
     oci_mirror {
       repository_template = "ghcr.io/nevana/terraform-provider-cloudipam"
       include             = ["registry.opentofu.org/nevana/cloudipam"]
     }
     direct {
       exclude = ["registry.opentofu.org/nevana/cloudipam"]
     }
   }
   ```

2. Configure the provider. OpenTofu only installs a pre-release when `version`
   names it exactly. `url` and `token` can also come from
   `CLOUDIPAM_URL` and `CLOUDIPAM_TOKEN`:

   ```hcl
   terraform {
     required_providers {
       cloudipam = { source = "nevana/cloudipam", version = "0.1.0-alpha.2" }
     }
   }

   provider "cloudipam" {
     url   = "https://ipam.example.com"
     token = var.ipam_token
   }
   ```

3. Allocate a subnetwork from an existing stage:

   ```hcl
   data "cloudipam_stage" "prod" {
     block_id = var.block_id
     name     = "prod"
   }

   resource "cloudipam_subnetwork" "app" {
     stage_id      = data.cloudipam_stage.prod.id
     name          = "app"
     subnet_type   = "internal"
     prefix_length = 24
   }

   output "app_cidr" {
     value = cloudipam_subnetwork.app.cidr
   }
   ```

4. Run `tofu init` and `tofu apply`.

The [provider documentation](https://github.com/Nevana/terraform-provider-cloudipam/blob/main/docs/index.md)
lists every resource and data source, and covers importing an existing hierarchy
and serving the provider from your own registry.

## Use Crossplane

The provider needs Crossplane v2. Its resources are namespaced; their API groups
end in `cloudipam.dev`.

1. Install the provider:

   ```yaml
   apiVersion: pkg.crossplane.io/v1
   kind: Provider
   metadata:
     name: provider-cloudipam
   spec:
     package: ghcr.io/nevana/provider-cloudipam:0.1.0-alpha.3
   ```

2. Store the token and point the provider at the server:

   ```sh
   kubectl -n crossplane-system create secret generic cloudipam-token \
     --from-literal=token=ipam_t_...
   ```

   ```yaml
   apiVersion: cloudipam.dev/v1alpha1
   kind: ClusterProviderConfig
   metadata:
     name: default
   spec:
     url: https://ipam.example.com
     credentials:
       source: Secret
       secretRef:
         namespace: crossplane-system
         name: cloudipam-token
         key: token
   ```

   To give one team its own token, use a namespaced `ProviderConfig` in the
   team's namespace instead. It can only read Secrets from that namespace.

3. Allocate a subnetwork. `stageIdRef` names a `Stage` in the same namespace; to
   use a stage that Crossplane does not manage, set `stageId` to its ID:

   ```yaml
   apiVersion: ipam.cloudipam.dev/v1alpha1
   kind: Subnetwork
   metadata:
     name: app
     namespace: team-a
   spec:
     forProvider:
       stageIdRef:
         name: prod
       name: app
       subnetType: internal
       prefixLength: 24
   ```

4. Wait until it is ready and read the allocated range:

   ```sh
   kubectl -n team-a wait subnetwork/app --for=condition=Ready
   kubectl -n team-a get subnetwork app -o jsonpath='{.status.atProvider.cidr}'
   ```

To read an object without managing it, set
`spec.managementPolicies: ["Observe"]` and its ID in the annotation
`crossplane.io/external-name`. A `ServiceAccountToken` writes its token to the
Secret named in `spec.writeConnectionSecretToRef`. The
[provider documentation](https://github.com/Nevana/provider-cloudipam/blob/main/docs/README.md)
describes every resource, the references between them and a composition that
offers teams a self-service subnet API.

## Next steps

- [Concepts and rules](../explanation/concepts.md): the hierarchy and how
  allocation works
- [Permissions and roles](../reference/permissions-and-roles.md): what the
  service account needs
- [API reference](../reference/api.md): the endpoints both providers use
