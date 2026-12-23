# Verify a release

This guide checks the signature and the software bill of materials (SBOM) of a
release before you deploy it. It is for platform and security engineers.

## Prerequisites

- `cosign`, `helm` and `docker buildx`.

## Verify signatures and the SBOM

A release runs `.github/workflows/release.yml`, either from a version tag such
as `0.1.0` or from a manual run of the workflow on `main`. It tests,
builds the image for amd64 and arm64, pushes it to
`ghcr.io/nevana/cloudipam:<version>` with an SBOM and provenance, packages the
chart with that version as `version` and `appVersion`, pushes it to
`oci://ghcr.io/nevana/charts/cloudipam`, and signs both with cosign (keyless,
through the workflow's GitHub identity). A tag release signs as
`release.yml@refs/tags/<version>`, a manual run as `release.yml@refs/heads/main`;
the regexp below accepts either. Verify before you deploy:

```sh
cosign verify ghcr.io/nevana/cloudipam:0.1.0-alpha.1 \
  --certificate-identity-regexp '^https://github.com/Nevana/cloudipam/.github/workflows/release.yml@refs/(tags/[0-9]|heads/main$)' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
cosign verify ghcr.io/nevana/charts/cloudipam:0.1.0-alpha.1 \
  --certificate-identity-regexp '^https://github.com/Nevana/cloudipam/.github/workflows/release.yml@refs/(tags/[0-9]|heads/main$)' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
helm install ipam oci://ghcr.io/nevana/charts/cloudipam --version 0.1.0-alpha.1 ...
```

An unsigned or tampered tag makes `cosign verify` exit non-zero; do not deploy it.

The image carries an SPDX SBOM for each platform. Read it, or scan it:

```sh
docker buildx imagetools inspect ghcr.io/nevana/cloudipam:0.1.0-alpha.1 --format '{{ json .SBOM }}' > sbom.json
grype sbom:sbom.json   # or: trivy sbom sbom.json
```

Set `image.digest` to the pushed digest in production. If you copy the image to
a private registry, give the cluster an `imagePullSecrets` entry.

## Next steps

- [Install on Kubernetes](install-on-kubernetes.md)
