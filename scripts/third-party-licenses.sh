#!/bin/sh
# Print the license and notice texts of Go and of every module that is compiled
# into the given packages. MIT, BSD, Apache-2.0 and MPL-2.0 ask for them next to
# the binaries. Fails when a module has no license file.
#
# Usage: third-party-licenses.sh ./cmd/<name>... >THIRD_PARTY_LICENSES
# PLATFORMS="linux/amd64 windows/amd64" covers several targets; the default is
# the current GOOS and GOARCH.
set -eu
export LC_ALL=C CGO_ENABLED=0

tab=$(printf '\t')
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

license_files() { # <directory>
  find "$1" -maxdepth 1 -type f ! -name '*.go' \( -iname 'licen[cs]e*' -o -iname 'copying*' \
    -o -iname 'copyright*' -o -iname 'notice*' -o -iname 'patents*' \)
}

section() { # <title> <source> <file with one path per line>
  printf '\n%s\n%s\n%s\n' "================================================================================" "$1" "$2"
  while IFS= read -r f; do
    printf '\n----- %s -----\n\n' "$(basename "$f")"
    cat "$f"
    echo
  done <"$3"
}

for p in ${PLATFORMS:-$(go env GOOS)/$(go env GOARCH)}; do
  GOOS=${p%/*} GOARCH=${p#*/} go list -deps \
    -f '{{with .Module}}{{if not .Main}}{{.Path}}{{"\t"}}{{.Version}}{{"\t"}}{{.Dir}}{{"\t"}}{{$.Dir}}{{end}}{{end}}' "$@" >>"$tmp/list"
done
sort -u "$tmp/list" >"$tmp/packages"
cut -f1-3 "$tmp/packages" | sort -u >"$tmp/modules"

echo "This program contains the third-party software listed below, under these licenses."
license_files "$(go env GOROOT)" | sort >"$tmp/files"
[ -s "$tmp/files" ] || { echo "no license file for Go in $(go env GOROOT)" >&2; exit 1; }
section "Go standard library $(go env GOVERSION)" "https://go.dev" "$tmp/files"

while IFS="$tab" read -r path version root; do
  # A package can carry its own license, so look from each one up to the module root.
  grep -F "$path$tab$version$tab$root$tab" "$tmp/packages" | cut -f4 | while IFS= read -r dir; do
    while :; do
      license_files "$dir"
      [ "$dir" != "$root" ] || break
      dir=$(dirname "$dir")
    done
  done | sort -u >"$tmp/files"
  [ -s "$tmp/files" ] || { echo "no license file for $path $version" >&2; exit 1; }
  section "$path $version" "https://pkg.go.dev/$path@$version" "$tmp/files"
done <"$tmp/modules"
