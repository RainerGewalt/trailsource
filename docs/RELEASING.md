# Releasing

How a TrailSource release is built, checked and published. From 0.1.5 the
whole path runs on a maintainer's machine: no step depends on GitHub
Actions. `.github/workflows/release.yml` is kept in the repository but is
no longer the release path.

The order is fixed: qualify the commit, build the archives and the image,
check them, sign, publish, then verify from outside what users will get.
A step that fails stops the release; nothing after it runs.

What anyone can check about a published release, with the fingerprints of
the release keys, is in `docs/VERIFY_A_RELEASE.md`.

## What you need

- git, and the Go that the `go` line of `go.mod` names
  (`scripts/check_toolchain.sh` fails on any other version;
  `GOTOOLCHAIN=go1.x.y` selects it when the installed `go` is newer).
- Python 3.9 or newer, for the adapter tests and the scenarios.
- GoReleaser v2.
- Docker with buildx. The image is built for linux/amd64 and linux/arm64.
  The build stage cross-compiles on the build platform, but the final
  stage runs `adduser` on the target platform, so building the image of
  the other architecture needs QEMU user emulation registered in
  `binfmt_misc`.
- Network access to the Go module proxy (`govulncheck` is run with
  `go run …@v1.9.0`) and to GitHub (the pinned `trail-evidence` vectors).

## 1. Qualify the commit

```sh
make qualify OUT=<dir>
```

`scripts/qualify.sh` runs what the CI workflow and the old release gate
ran, plus the licence checks: the `trail-evidence` pin, the toolchain
check, gofmt, build, vet, the Go tests with the conformance vectors
(`CI=true`, so a missing checkout fails instead of skipping),
`govulncheck`, the Python checks, the Compose configuration, and
`third_party/licenses` with its negative controls. Each step writes
`<dir>/<step>.log`.

The result is `<dir>/qualify.json`:

```json
{"product": "trailsource", "commit": "<sha>", "dirty": false,
 "started_at": "…", "finished_at": "…",
 "steps": [{"name": "toolchain", "exit": 0, "log": "<dir>/toolchain.log"}],
 "result": "pass"}
```

A commit is qualified when `result` is `pass`, `dirty` is `false` and
`commit` is the commit that gets the tag. `result` is `pass` only when
every step ran and exited 0. A `qualify.json` of another commit, or of a
tree with local changes, qualifies nothing.

`make first-use` (docs/TESTING.md, L5) checks the same commit from a fresh
clone, the way a new user meets it. Run it before the tag.

## 2. Build the archives

Rehearsal, on any commit, without a tag and without publishing:

```sh
goreleaser check
goreleaser release --snapshot --clean
```

For the release, on the tagged commit:

```sh
goreleaser release --clean --skip=publish
```

Both write the archives for Linux, macOS and Windows (amd64, arm64) and
`checksums.txt` (SHA-256) to `dist/`. GoReleaser first runs
`scripts/check_toolchain.sh` and `scripts/third_party_licenses.sh --check`
and stops if either fails. `--skip=publish` keeps the archives local until
they have passed step 4.

Owner, permissions and time of every entry come from `.goreleaser.yaml`
(`builds_info`, and `info` for each entry of `files`) and not from the
checkout: root, 0644, 0755 for the program, and the time of the commit. The
archives of a commit therefore do not depend on the user, the umask or the
file times of the machine that builds them. A new entry of `files` needs
`info` too; `TestArchiveEntriesDoNotComeFromTheBuildHost` fails without it.

## 3. Build the image

One platform at a time into the local image store, so that the image can
be checked before anything is pushed:

```sh
docker buildx build --platform linux/amd64 --build-arg VERSION=<version> \
  --load -t trailsource:<version>-amd64 .
docker buildx build --platform linux/arm64 --build-arg VERSION=<version> \
  --load -t trailsource:<version>-arm64 .
```

`<version>` is the tag without its leading `v` (`v0.1.5` gives `0.1.5`),
as GoReleaser names the archives; `trailsource version` in the image must
print exactly that.

## 4. Check what was built

```sh
make check-release DIST=dist IMAGE=trailsource:<version>-amd64
make check-release IMAGE=trailsource:<version>-arm64
```

`scripts/check_release_artifacts.sh` unpacks every archive in `dist/` and
copies `/usr/share/licenses/trailsource` out of the image (the image is
not run), and fails when `LICENSE`, `NOTICE` or any file of
`third_party/licenses/` is missing or differs from the repository. It
also fails (`scripts/check_artifact_metadata.py`, needs python3) when an
archive entry has not the owner and the permissions that step 2 names, or a
time of its own, and when the user of the image cannot read a licence text
or run the program.

The `NOTICE` section "Container image" lists the Alpine packages of the
base image. Compare it with `/lib/apk/db/installed` of both images; when
the base image has moved, update `NOTICE` and
`third_party/licenses/alpine/`, commit, and start again at step 1.

## 5. Checksums, SBOM and signature

These are produced by the release orchestration with the project's own
release identity, not by this repository. The orchestration holds the
signing key; no key, token or password is stored in the repository, in
`dist/` or in a log.

What this repository hands over:

- `dist/checksums.txt` and the archives it names;
- the two checked images and the version;
- `qualify.json` of the tagged commit.

What comes back and is published next to the archives:

- a signature over `checksums.txt`;
- an SBOM for the archives and for the image;
- a signature bound to the image digest;
- the public part of the release identity and the command that verifies
  each of the above, for the release notes.

A release is not published without them. The file names, the signature
format and the verification commands are defined by the orchestration and
are recorded here once the first release has used them.

## 6. Publish

Publishing needs the maintainer's explicit approval: the tag, the GitHub
release and the image push are public and cannot be taken back.

- The GitHub release for the tag gets the archives, `checksums.txt` and
  the files of step 5. The release text is the `release.header` of
  `.goreleaser.yaml` plus the image location and the verification
  commands.
- The image is pushed as one multi-platform manifest:

  ```sh
  docker buildx build --platform linux/amd64,linux/arm64 \
    --build-arg VERSION=<version> \
    --label org.opencontainers.image.title=trailsource \
    --label org.opencontainers.image.licenses=Apache-2.0 \
    --label org.opencontainers.image.version=<version> \
    --label org.opencontainers.image.revision=<commit> \
    -t docker.io/<dockerhub-namespace>/trailsource:<version> \
    -t docker.io/<dockerhub-namespace>/trailsource:latest \
    --push .
  ```

  `<dockerhub-namespace>` is a placeholder: the Docker Hub account does not
  exist yet. Do not push to any namespace until it is set here.

## 7. Verify from outside

After publishing, on a machine or in a directory that has none of the
build's files:

- download the archives and `checksums.txt` from the GitHub release;
  `sha256sum -c checksums.txt` passes; the signature over `checksums.txt`
  verifies with the published release identity;
- `make check-release DIST=<download dir>` passes on the downloaded
  archives;
- pull the image by tag for both platforms; the digest is the signed one;
  `make check-release IMAGE=<ref>` passes; `docker run --rm <ref> version`
  prints the version;
- `go install github.com/RainerGewalt/trailsource/cmd/trailsource@v<version>`
  builds, and the binary prints the version;
- `make first-use RELEASE=<version> FIRST_USE_IMAGE=<image repository>`
  walks through the README against the published tag, archive and image.

Any failure here is a defect of the release and is fixed by a new patch
release, not by replacing published files.

## GHCR to Docker Hub

Up to 0.1.4 the image was published by the release workflow to the GitHub
Container Registry. From 0.1.5 it is published to Docker Hub.

- The existing tags of `ghcr.io/rainergewalt/trailsource`, up to and
  including `0.1.4`, stay where they are and are not changed or removed.
  A deployment pinned to one of them keeps working.
- `ghcr.io/rainergewalt/trailsource` gets no tags after `0.1.4`. Its
  `latest` stays at 0.1.4 and is therefore no longer the latest release.
- From 0.1.5 the image is on Docker Hub. Its location is announced with
  the release, in the release notes and in the README.

To switch, replace the image reference and pin the version:

```sh
# up to 0.1.4
docker pull ghcr.io/rainergewalt/trailsource:0.1.4
# from 0.1.5: the reference given in the release notes
docker pull <image reference from the release notes>:0.1.5
```

Nothing else changes: the same entrypoint, the same user (uid 10001), the
same paths (`/state`, `/journal`, `/pki`), the same platforms. See
`CHANGELOG.md` for what changed in the adapter itself.
