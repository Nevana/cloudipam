#!/usr/bin/env bash
# Print the release notes of a version: its section in CHANGELOG.md and a line of links.
# Fails when the version has no section. Usage: scripts/release-notes.sh 0.1.0
set -euo pipefail
version=$1
cd "$(dirname "$0")/.."

section=$(awk -v head="## [$version]" '
  /^## / || /^\[[^]]+\]: / { on = index($0, head) == 1; next }
  on && (started || NF) { started = 1; print }' CHANGELOG.md)
[[ -n $section ]] || { echo "CHANGELOG.md has no section for $version" >&2; exit 1; }
commits=$(awk -v ref="[$version]:" '$1 == ref { print $2 }' CHANGELOG.md)
[[ -n $commits ]] || { echo "CHANGELOG.md has no link for $version" >&2; exit 1; }

repo=https://github.com/Nevana/cloudipam/blob/$version
cat <<EOF
$section

---

[Install]($repo/README.md#quick-start) · [Upgrade]($repo/docs/how-to/upgrade.md) · [Verify signatures]($repo/docs/how-to/verify-a-release.md) · [All commits]($commits)
EOF
