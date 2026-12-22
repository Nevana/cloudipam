# Versioning and support

This page explains how versions are numbered, which upgrade paths work, how long
a version gets fixes and how breaking changes are announced.

How to move between cloud-ipam versions, how long a version gets fixes and how
breaking changes are announced.

## Versioning

Versions follow [SemVer](https://semver.org/): `MAJOR.MINOR.PATCH`, tagged
`vMAJOR.MINOR.PATCH`.

- **MAJOR**: breaking API, configuration or migration changes.
- **MINOR**: compatible features.
- **PATCH**: compatible fixes.

## Upgrade paths

- Any version upgrades to any later version of the same MAJOR in one step.
- A MAJOR upgrade must start from the latest MINOR of the previous MAJOR.
  Skipping a MAJOR is not supported.
- Downgrading the schema is not supported (see [Rolling back](../how-to/upgrade.md#rolling-back)).

## Support window

> The window below is a proposal and awaits the maintainer's approval.

- The latest MINOR gets fixes.
- Security fixes also go to the previous MINOR for 3 months after a new MINOR
  is released.

## Breaking changes

- They are announced as deprecations in the release notes of the previous
  MINOR.
- Commits that break compatibility carry `!` or a `BREAKING CHANGE:` footer
  ([Conventional Commits](https://www.conventionalcommits.org/)).
- The release notes of a MAJOR list them in a "Breaking changes" section with
  the upgrade steps.

## API compatibility

`/v1` stays compatible within a MAJOR. Deprecated fields and endpoints keep
working for at least one MINOR and are marked `deprecated: true` in
[`api/openapi.yaml`](../../api/openapi.yaml).

## Configuration and Helm values

A renamed setting or Helm value keeps its old name working for one MINOR and
logs a warning. See [Configuration](configuration.md) for the variables.

## Next steps

- [Upgrade and roll back](../how-to/upgrade.md)
