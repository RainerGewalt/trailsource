#!/usr/bin/env bash
# Checks built release artifacts for LICENSE, NOTICE and the full
# third-party licence texts (scripts/third_party_licenses.sh --check-tree),
# and that every user can read what they ship
# (scripts/check_artifact_metadata.py).
#
#   scripts/check_release_artifacts.sh [--dist DIR] [--image REF]
#
# --dist: every trailsource_*.tar.gz and trailsource_*.zip in DIR (GoReleaser
#         output); fails when there is none. Owner, permissions and time of
#         every entry are the ones .goreleaser.yaml sets.
# --image: the image's /usr/share/licenses/trailsource, copied out with
#         docker create and docker cp, and the permissions of the program
#         and of the licence texts, read from docker export (the image is
#         not run).
# Needs python3 (PYTHON names another one), tar, unzip and, for --image,
# docker.
set -euo pipefail
cd "$(dirname "$0")/.."
dist="" image=""
while (($#)); do
  case $1 in
    --dist) dist="$2"; shift 2 ;;
    --image) image="$2"; shift 2 ;;
    *) echo "usage: $0 [--dist DIR] [--image REF]" >&2; exit 2 ;;
  esac
done
[[ -n $dist || -n $image ]] || { echo "usage: $0 [--dist DIR] [--image REF]" >&2; exit 2; }
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
fail=0
python="${PYTHON:-python3}"

if [[ -n $dist ]]; then
  shopt -s nullglob
  archives=("$dist"/trailsource_*.tar.gz "$dist"/trailsource_*.zip)
  (( ${#archives[@]} )) || { echo "check_release_artifacts: no trailsource_* archives in $dist" >&2; exit 1; }
  for a in "${archives[@]}"; do
    d="$tmp/$(basename "$a")"; mkdir -p "$d"
    case $a in
      *.tar.gz) tar -C "$d" -xzf "$a" ;;
      *.zip) unzip -q "$(cd "$(dirname "$a")" && pwd)/$(basename "$a")" -d "$d" ;;
    esac
    scripts/third_party_licenses.sh --check-tree "$d" || { echo "check_release_artifacts: $a FAILED" >&2; fail=1; }
    "$python" scripts/check_artifact_metadata.py archive "$a" || { echo "check_release_artifacts: $a FAILED" >&2; fail=1; }
  done
fi

if [[ -n $image ]]; then
  cid="$(docker create "$image")"
  d="$tmp/image"; mkdir -p "$d"
  docker cp "$cid:/usr/share/licenses/trailsource/." "$d/" >/dev/null || fail=1
  docker export "$cid" | "$python" scripts/check_artifact_metadata.py image || { echo "check_release_artifacts: image $image FAILED" >&2; fail=1; }
  docker rm "$cid" >/dev/null
  scripts/third_party_licenses.sh --check-tree "$d" || { echo "check_release_artifacts: image $image FAILED" >&2; fail=1; }
fi
exit $fail
