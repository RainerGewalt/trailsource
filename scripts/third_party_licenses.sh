#!/usr/bin/env bash
# Full licence texts of everything a TrailSource release distributes, in
# third_party/licenses/. The release archives and the container image carry
# that directory next to LICENSE and NOTICE (.goreleaser.yaml, Dockerfile).
#
#   scripts/third_party_licenses.sh            write third_party/licenses
#   scripts/third_party_licenses.sh --check    fail if it differs from what
#                                              go.mod and the toolchain give
#   scripts/third_party_licenses.sh --check-tree DIR
#                                              fail if DIR (an unpacked archive
#                                              or image path) lacks any file
#
# Go modules: every module linked into ./cmd/trailsource (go list -deps), the
# licence, notice and patents files at the top of its module directory.
# Go standard library: LICENSE and PATENTS of the toolchain that go.mod
# names. Container image: the texts of the licences that the Alpine package
# database of the base image records (NOTICE lists the packages); the Apache
# 2.0, MIT and BSD texts of the Go modules cover the rest only for those
# modules, so the image texts are kept apart under alpine/.
set -euo pipefail
cd "$(dirname "$0")/.."

dest=third_party/licenses
mode=write
case "${1:-}" in
  '') ;;
  --check) mode=check ;;
  --check-tree) mode=tree; tree="${2:?--check-tree needs a directory}" ;;
  *) echo "usage: $0 [--check | --check-tree DIR]" >&2; exit 2 ;;
esac

# Files a module directory must contribute: at least one licence file.
pattern='^(LICEN[CS]E|COPYING|NOTICE|PATENTS|edl-v10|epl-v20)([._-].*)?$'

generate() {
  local out="$1" n=0
  mkdir -p "$out/go" "$out/alpine"
  while IFS='|' read -r path version dir; do
    [[ -n $version ]] || continue # the main module
    local target="$out/$path@$version" found=0
    mkdir -p "$target"
    for f in "$dir"/*; do
      local base="${f##*/}"
      [[ -f $f && $base =~ $pattern ]] || continue
      cp "$f" "$target/$base"
      found=1
    done
    if (( ! found )); then
      echo "third_party_licenses: no licence file in $path@$version ($dir)" >&2
      return 1
    fi
    n=$((n + 1))
  done < <(go list -deps -f '{{with .Module}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}' ./cmd/trailsource | sort -u)
  (( n > 0 )) || { echo "third_party_licenses: go list found no modules" >&2; return 1; }

  local goroot
  goroot="$(go env GOROOT)"
  cp "$goroot/LICENSE" "$out/go/LICENSE"
  [[ ! -f $goroot/PATENTS ]] || cp "$goroot/PATENTS" "$out/go/PATENTS"

  # Image licences that the Go modules do not already cover in full. Texts
  # are kept in the repository (scripts/licenses), not fetched at build time.
  cp scripts/licenses/GPL-2.0-only.txt scripts/licenses/MPL-2.0.txt \
     scripts/licenses/Zlib.txt scripts/licenses/Apache-2.0.txt \
     scripts/licenses/README-alpine.txt "$out/alpine/"
  mv "$out/alpine/README-alpine.txt" "$out/alpine/README.txt"
  # The module cache is read-only; the copies are ordinary files.
  chmod -R u+rwX,go+rX,go-w "$out"
}

case $mode in
  write)
    scripts/check_toolchain.sh >/dev/null
    tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
    generate "$tmp/licenses"
    rm -rf "$dest"; mkdir -p "$(dirname "$dest")"
    cp -R "$tmp/licenses" "$dest"
    echo "third_party_licenses: wrote $(find "$dest" -type f | wc -l) files to $dest"
    ;;
  check)
    scripts/check_toolchain.sh >/dev/null
    tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
    generate "$tmp/licenses"
    [[ -d $dest ]] || { echo "third_party_licenses: $dest missing; run scripts/third_party_licenses.sh" >&2; exit 1; }
    if ! diff -r "$tmp/licenses" "$dest" >&2; then
      echo "third_party_licenses: $dest is stale; run scripts/third_party_licenses.sh" >&2
      exit 1
    fi
    echo "third_party_licenses: $dest matches go.mod and the toolchain ($(find "$dest" -type f | wc -l) files)"
    ;;
  tree)
    missing=0
    for f in LICENSE NOTICE; do
      [[ -s $tree/$f ]] || { echo "third_party_licenses: $tree lacks $f" >&2; missing=1; }
    done
    while IFS= read -r -d '' f; do
      rel="${f#"$dest"/}"
      if ! cmp -s "$f" "$tree/$dest/$rel"; then
        echo "third_party_licenses: $tree lacks or changed $dest/$rel" >&2
        missing=1
      fi
    done < <(find "$dest" -type f -print0)
    (( ! missing )) || exit 1
    echo "third_party_licenses: $tree carries LICENSE, NOTICE and all $(find "$dest" -type f | wc -l) files of $dest"
    ;;
esac
