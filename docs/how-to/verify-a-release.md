# Verify a release

This guide checks the signature and the software bill of materials (SBOM) of a
release before you deploy it. It is for platform and security engineers.

## Prerequisites

- `cosign`, `helm` and `docker buildx`.

## Verify signatures and the SBOM

A version tag such as `0.1.0` runs `.github/workflows/release.yml`. It tests,
builds the image for amd64 and arm64, pushes it to
`ghcr.io/nevana/cloudipam:<version>` with an SBOM and provenance, packages the
chart with that version as `version` and `appVersion`, pushes it to
`oci://ghcr.io/nevana/charts/cloudipam`, and signs both with cosign (keyless,
through the workflow's GitHub identity). Verify before you deploy:

```sh
cosign verify ghcr.io/nevana/cloudipam:0.1.0-alpha.6 \
  --certificate-identity-regexp '^https://github.com/Nevana/cloudipam/.github/workflows/release.yml@refs/tags/[0-9]' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
cosign verify ghcr.io/nevana/charts/cloudipam:0.1.0-alpha.6 \
  --certificate-identity-regexp '^https://github.com/Nevana/cloudipam/.github/workflows/release.yml@refs/tags/[0-9]' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
helm install ipam oci://ghcr.io/nevana/charts/cloudipam --version 0.1.0-alpha.6 ...
```

An unsigned or tampered tag makes `cosign verify` exit non-zero; do not deploy it.

The image carries an SPDX SBOM for each platform. Releases after 0.1.0-alpha.6
also have it as a file on the
[GitHub release](https://github.com/Nevana/cloudipam/releases), named
`cloudipam_<version>_linux_amd64.spdx.json` and `..._linux_arm64.spdx.json`;
`SHA256SUMS` lists the checksums. For 0.1.0-alpha.6 and older, read it from the
image:

```sh
docker buildx imagetools inspect ghcr.io/nevana/cloudipam:0.1.0-alpha.6 \
  --format '{{ json (index .SBOM "linux/amd64").SPDX }}' > sbom.spdx.json
```

Scan the file for known vulnerabilities:

```sh
grype sbom:sbom.spdx.json   # or: trivy sbom sbom.spdx.json
```

Set `image.digest` to the pushed digest in production. If you copy the image to
a private registry, give the cluster an `imagePullSecrets` entry.

## Next steps

- [Install on Kubernetes](install-on-kubernetes.md)
