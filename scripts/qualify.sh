#!/usr/bin/env bash
# Local release qualification of TrailSource, without any CI service. Runs the
# checks of .github/workflows/ci.yml and the release gate, plus the licence
# checks, and writes one machine-readable result per run.
#
#   scripts/qualify.sh OUTDIR
#
# Needs: the go that go.mod names (or GOTOOLCHAIN=go1.x.y), python3, and the
# trail-evidence conformance vectors at the tag pinned below, either in
# TRAIL_EVIDENCE_DIR or cloned into OUTDIR/trail-evidence. govulncheck is run
# at the version CI uses (go run ...@v1.9.0, needs the module proxy).
#
# OUTDIR/qualify.json: {"commit", "dirty", "started_at", "finished_at",
# "steps": [{"name", "exit", "log"}], "result": "pass"|"fail"}. A step that
# did not run has no exit value; result is "pass" only when every step ran
# and exited 0.
set -uo pipefail
cd "$(dirname "$0")/.."
out="${1:?usage: scripts/qualify.sh OUTDIR}"
mkdir -p "$out"
out="$(cd "$out" && pwd)"

TRAIL_EVIDENCE_TAG=v0.2.1
TRAIL_EVIDENCE_COMMIT=721794a40930c90d1dc91ebfcfec4b116046aaa7
GOVULNCHECK=golang.org/x/vuln/cmd/govulncheck@v1.9.0
PYTHON="${PYTHON:-python3}"

commit="$(git rev-parse HEAD)"
dirty=false; [[ -z $(git status --porcelain) ]] || dirty=true
started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
steps=()

step() { # step <name> <command...>
  local name=$1; shift
  local log="$out/$name.log" rc
  echo "== $name"
  "$@" >"$log" 2>&1; rc=$?
  echo "   exit $rc ($log)"
  steps+=("$name|$rc|$log")
}

evidence_dir() {
  if [[ -n ${TRAIL_EVIDENCE_DIR:-} ]]; then echo "$TRAIL_EVIDENCE_DIR"; return; fi
  local d="$out/trail-evidence"
  [[ -d $d/.git ]] || git clone -q --branch "$TRAIL_EVIDENCE_TAG" https://github.com/RainerGewalt/trail-evidence.git "$d" >&2
  echo "$d"
}
check_evidence() {
  local got; got="$(git -C "$1" rev-parse HEAD)" || return 1
  [[ $got == "$TRAIL_EVIDENCE_COMMIT" ]] || { echo "trail-evidence at $got, want $TRAIL_EVIDENCE_TAG ($TRAIL_EVIDENCE_COMMIT)"; return 1; }
  [[ -z $(git -C "$1" status --porcelain) ]] || { echo "trail-evidence checkout has local changes"; return 1; }
  echo "trail-evidence $TRAIL_EVIDENCE_TAG at $got"
}

ev="$(evidence_dir)"
step trail-evidence-pin check_evidence "$ev"
step toolchain scripts/check_toolchain.sh
step gofmt make --no-print-directory fmt
step build go build ./...
step vet go vet ./...
step go-test env TRAIL_EVIDENCE_DIR="$ev" CI=true go test -count=1 ./...
step govulncheck go run "$GOVULNCHECK" ./...
step py-compile make --no-print-directory py-compile PYTHON="$PYTHON"
step py-test make --no-print-directory py-test PYTHON="$PYTHON"
step compose-config make --no-print-directory compose-config PYTHON="$PYTHON"
step licenses scripts/third_party_licenses.sh --check
step licenses-controls scripts/test_third_party_licenses.sh

finished="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
result=pass
json_steps=""
for s in "${steps[@]}"; do
  IFS='|' read -r name rc log <<<"$s"
  [[ $rc == 0 ]] || result=fail
  json_steps+="${json_steps:+,}{\"name\":\"$name\",\"exit\":$rc,\"log\":\"$log\"}"
done
printf '{"product":"trailsource","commit":"%s","dirty":%s,"started_at":"%s","finished_at":"%s","steps":[%s],"result":"%s"}\n' \
  "$commit" "$dirty" "$started" "$finished" "$json_steps" "$result" >"$out/qualify.json"
echo "result: $result ($out/qualify.json)"
[[ $result == pass ]]
