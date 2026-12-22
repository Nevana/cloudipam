# Verify a release

This guide checks the signature and the software bill of materials (SBOM) of a
release before you deploy it. It is for platform and security engineers.

## Prerequisites

- `cosign`, `helm` and `docker buildx`.

## Verify signatures and the SBOM

A `vMAJOR.MINOR.PATCH` tag runs `.github/workflows/release.yml`. It tests,
builds the image for amd64 and arm64, pushes it to
`ghcr.io/nevana/cloud-ipam:<version>` with an SBOM and provenance, packages the
chart with that version as `version` and `appVersion`, pushes it to
`oci://ghcr.io/nevana/charts/cloud-ipam`, and signs both with cosign (keyless,
through the workflow's GitHub identity). Verify before you deploy:

```sh
cosign verify ghcr.io/nevana/cloud-ipam:1.2.0 \
  --certificate-identity-regexp '^https://github.com/Nevana/cloudipam/.github/workflows/release.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
cosign verify ghcr.io/nevana/charts/cloud-ipam:1.2.0 \
  --certificate-identity-regexp '^https://github.com/Nevana/cloudipam/.github/workflows/release.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
helm install ipam oci://ghcr.io/nevana/charts/cloud-ipam --version 1.2.0 ...
```

An unsigned or tampered tag makes `cosign verify` exit non-zero; do not deploy it.

The image carries an SPDX SBOM for each platform. Read it, or scan it:

```sh
docker buildx imagetools inspect ghcr.io/nevana/cloud-ipam:1.2.0 --format '{{ json .SBOM }}' > sbom.json
grype sbom:sbom.json   # or: trivy sbom sbom.json
```

Set `image.digest` to the pushed digest in production. GHCR packages start
private: make them public, or give the cluster an `imagePullSecrets` entry.

## Next steps

- [Install on Kubernetes](install-on-kubernetes.md)
