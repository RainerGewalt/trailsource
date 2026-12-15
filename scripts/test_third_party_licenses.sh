#!/usr/bin/env bash
# Positive and negative controls for scripts/third_party_licenses.sh.
# Runs on a copy of the repository; the working tree is not changed.
set -euo pipefail
cd "$(dirname "$0")/.."
root="$PWD"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
fail=0
expect() { # expect <0|1> <name> <command...>
  local want=$1 name=$2; shift 2
  if "$@" >"$tmp/out" 2>&1; then got=0; else got=1; fi
  if [[ $got == "$want" ]]; then echo "ok   $name"; else echo "FAIL $name (exit $got, want $want)"; cat "$tmp/out"; fail=1; fi
}
copy() { rm -rf "$tmp/repo"; mkdir "$tmp/repo"; tar -C "$root" --exclude=.git --exclude=bin --exclude=dist --exclude=.demo -cf - . | tar -C "$tmp/repo" -xf -; }

copy
expect 0 "check: committed tree matches" "$tmp/repo/scripts/third_party_licenses.sh" --check
rm "$tmp/repo/third_party/licenses/github.com/gopcua/opcua@v0.9.1/LICENSE"
expect 1 "check: a missing module licence fails" "$tmp/repo/scripts/third_party_licenses.sh" --check
copy
mkdir -p "$tmp/repo/third_party/licenses/example.com/gone@v1.0.0"; echo x >"$tmp/repo/third_party/licenses/example.com/gone@v1.0.0/LICENSE"
expect 1 "check: a licence of a module no longer linked fails" "$tmp/repo/scripts/third_party_licenses.sh" --check
copy
rm -rf "$tmp/repo/third_party"
expect 1 "check: no third_party/licenses fails" "$tmp/repo/scripts/third_party_licenses.sh" --check

# --check-tree on a tree laid out like an unpacked archive or the image's
# /usr/share/licenses/trailsource.
tree() { rm -rf "$tmp/tree"; mkdir -p "$tmp/tree/third_party"; cp LICENSE NOTICE "$tmp/tree/"; cp -R third_party/licenses "$tmp/tree/third_party/"; }
tree
expect 0 "tree: complete tree passes" scripts/third_party_licenses.sh --check-tree "$tmp/tree"
rm "$tmp/tree/third_party/licenses/alpine/GPL-2.0-only.txt"
expect 1 "tree: a missing image licence text fails" scripts/third_party_licenses.sh --check-tree "$tmp/tree"
tree; printf 'x' >>"$tmp/tree/third_party/licenses/go/LICENSE"
expect 1 "tree: a changed licence text fails" scripts/third_party_licenses.sh --check-tree "$tmp/tree"
tree; rm "$tmp/tree/NOTICE"
expect 1 "tree: a missing NOTICE fails" scripts/third_party_licenses.sh --check-tree "$tmp/tree"

exit $fail
