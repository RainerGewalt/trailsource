#!/usr/bin/env bash
# Positive and negative controls for scripts/third_party_licenses.sh and for
# scripts/check_artifact_metadata.py.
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

# Owner, permissions and times of what a release ships
# (scripts/check_artifact_metadata.py), on two archives and on a root file
# system made here from the tree above. The last argument names the one
# thing that is wrong with them.
python="${PYTHON:-python3}"
fixture() { # fixture archives <dir> <flaw> | fixture rootfs - <flaw>
  "$python" - "$tmp/tree" "$@" <<'PY'
import io, os, sys, tarfile, zipfile

tree, kind, out, flaw = sys.argv[1:5]
names = sorted(os.path.relpath(os.path.join(d, f), tree).replace(os.sep, "/") for d, _, fs in os.walk(tree) for f in fs)


def data(name):
    with open(os.path.join(tree, name), "rb") as f:
        return f.read()


if kind == "archives":
    with tarfile.open(os.path.join(out, "trailsource_0.0.0_linux_amd64.tar.gz"), "w:gz") as t:
        for name in names + ["trailsource"]:
            body = b"program\n" if name == "trailsource" else data(name)
            i = tarfile.TarInfo(name)
            i.size, i.mode, i.mtime, i.uname, i.gname = len(body), 0o644, 1700000000, "root", "root"
            if name == "trailsource":
                i.mode = 0o700 if flaw == "tar-program" else 0o755
            elif name == "NOTICE" and flaw == "tar-mode":
                i.mode = 0o600
            elif name == "NOTICE" and flaw == "tar-owner":
                i.uid, i.gid, i.uname, i.gname = 1002, 1003, "dev", "dev"
            elif name == "NOTICE" and flaw == "tar-time":
                i.mtime += 60
            t.addfile(i, io.BytesIO(body))
    with zipfile.ZipFile(os.path.join(out, "trailsource_0.0.0_windows_amd64.zip"), "w") as z:
        for name in names + ["trailsource.exe"]:
            body = b"program\n" if name == "trailsource.exe" else data(name)
            i = zipfile.ZipInfo(name, (2023, 11, 14, 22, 14 if name == "NOTICE" and flaw == "zip-time" else 13, 20))
            mode = 0o755 if name == "trailsource.exe" else 0o600 if name == "NOTICE" and flaw == "zip-mode" else 0o644
            i.create_system, i.external_attr = 3, (0o100000 | mode) << 16
            z.writestr(i, body)
else:
    base = "usr/share/licenses/trailsource"
    dirs = {"/".join(n.split("/")[:k]) for n in names for k in range(1, n.count("/") + 1)}
    with tarfile.open(fileobj=sys.stdout.buffer, mode="w|") as t:

        def add(name, mode, body=None):
            i = tarfile.TarInfo(name)
            i.mode = mode
            if body is None:
                i.type = tarfile.DIRTYPE
                t.addfile(i)
            else:
                i.size = len(body)
                t.addfile(i, io.BytesIO(body))

        for d in ("usr", "usr/local", "usr/local/bin", "usr/share", "usr/share/licenses", base):
            add(d, 0o755)
        add("usr/local/bin/trailsource", 0o700 if flaw == "program" else 0o755, b"program\n")
        for d in sorted(dirs):
            add(base + "/" + d, 0o700 if flaw == "dir" and d == "third_party" else 0o755)
        for n in [] if flaw == "empty" else names:
            add(base + "/" + n, 0o600 if flaw == "file" and n == "NOTICE" else 0o644, data(n))
PY
}
archives() { tree; rm -rf "$tmp/dist"; mkdir "$tmp/dist"; fixture archives "$tmp/dist" "$1"; }
image() { tree; fixture rootfs - "$1" | "$python" scripts/check_artifact_metadata.py image; }
finds() { # finds <finding> <name> <command...>: the command fails and names the finding
  local finding=$1 name=$2; shift 2
  if "$@" >"$tmp/out" 2>&1; then echo "FAIL $name (exit 0, want 1)"; fail=1
  elif ! grep -qF -- "$finding" "$tmp/out"; then echo "FAIL $name (does not say: $finding)"; cat "$tmp/out"; fail=1
  else echo "ok   $name"; fi
}
dist=(scripts/check_release_artifacts.sh --dist "$tmp/dist")
archives none
expect 0 "artifacts: archives with the owner, permissions and time that are set pass" "${dist[@]}"
archives tar-mode
finds "amd64.tar.gz: NOTICE: permissions 0600, want 0644" "artifacts: a file that only its owner can read fails" "${dist[@]}"
archives tar-owner
finds "amd64.tar.gz: NOTICE: owner dev:dev, want root:root" "artifacts: a file owned by the user of the build host fails" "${dist[@]}"
archives tar-time
finds "amd64.tar.gz: 2 different times" "artifacts: a file with a time of its own fails" "${dist[@]}"
archives tar-program
finds "amd64.tar.gz: trailsource: permissions 0700, want 0755" "artifacts: a program that only its owner can run fails" "${dist[@]}"
archives zip-mode
finds "amd64.zip: NOTICE: permissions 0600, want 0644" "artifacts: a zip entry that only its owner can read fails" "${dist[@]}"
archives zip-time
finds "amd64.zip: 2 different times" "artifacts: a zip entry with a time of its own fails" "${dist[@]}"
licences=/usr/share/licenses/trailsource
expect 0 "artifacts: an image whose licence texts every user can read passes" image none
finds "$licences/NOTICE: permissions 0600, not every user can read it" "artifacts: a licence text in the image that only root can read fails" image file
finds "$licences/third_party/: permissions 0700, not every user can enter it" "artifacts: a licence directory in the image that only root can enter fails" image dir
finds "/usr/local/bin/trailsource: permissions 0700, not every user can run it" "artifacts: a program in the image that only root can run fails" image program
finds "no file below $licences" "artifacts: an image without licence texts fails" image empty

exit $fail
