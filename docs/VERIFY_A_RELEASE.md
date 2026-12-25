# Verify a release

What anyone can check about a published TrailSource release without the
machine that built it. Every release from 0.1.5 also carries
`RELEASE-VERIFY.md`, with the commands that check its signatures and the
digests of its image.

## Release keys

Releases from 0.1.5 are signed with two Ed25519 keys. `release` signs the
in-toto statement, `checksums.txt`, `qualification.json` and `images.json`;
`accept` signs the statement.

| Key | SHA-256 of the raw 32-byte public key | Public key (base64) |
|---|---|---|
| `release` | `8d47683c453c209aae2a702713ad85b4d3b3d95a572e73e8445949759304cdda` | `8Kb8AAl/E/1WfkB2e6wIdG45v3Ij8FHPSJI/nVXSZMo=` |
| `accept` | `0352e67e1059b0ce35e62664757714e3ccdcbaaed52410baf52028bb7474867a` | `smfzqlzb0qv9bVZ/CFIg1L18/v3nEB7zkNlqhCpQ9gU=` |

A release names its keys itself, in `trailsource-<version>.sigs.json`
(`key` is `release`, `review_key` is `accept`). That alone proves nothing:
whoever can replace the files of a release can replace the keys next to
them. Compare them with the table:

```sh
python3 -c 'import base64, hashlib, json, sys
s = json.load(open(sys.argv[1]))
for k in ("key", "review_key"): print(k, hashlib.sha256(base64.b64decode(s[k])).hexdigest())' trailsource-<version>.sigs.json
```

The keys of a release are the ones this file lists at the tag of that
release. A new key is entered here before the tag of the first release it
signs. 0.1.5 was tagged before this file existed; it is signed with the two
keys above.

This file is part of the source, and the source of a tagged version cannot
be exchanged unnoticed. The Go checksum database (`sum.golang.org`, run by
Google and not by this project) keeps the hash of the source of a version
from the first time it is asked for, and the go command refuses source with
another hash:

```sh
GOFLAGS=-modcacherw GOMODCACHE=$(mktemp -d) GOPROXY=direct \
  go mod download -json github.com/RainerGewalt/trailsource@v<version>
```

This fetches the tag from GitHub, computes the hash of its source (`Sum`)
and fails unless the database holds the same hash for the version.

## Rebuild and compare

The programs of a release can be built again on another machine, bit for
bit. It takes git and Go; the go command fetches the Go version that
`go.mod` names.

```sh
git clone --branch v<version> https://github.com/RainerGewalt/trailsource.git
cd trailsource
export CGO_ENABLED=0 GOTOOLCHAIN=go$(sed -n 's/^go //p' go.mod)
GOOS=linux GOARCH=amd64 go build -trimpath \
  -ldflags "-s -w -X main.version=<version>" -o rebuilt ./cmd/trailsource
sha256sum rebuilt
```

`rebuilt` has the SHA-256 of the `trailsource` in
`trailsource_<version>_linux_amd64.tar.gz`, and with another `GOOS`
(`darwin`, `windows`) and `GOARCH` (`arm64`) that of the program in the
other archives. Build in the clone as it is: the program records the tag,
the commit and whether a file was changed.

The image is built without the `.git` directory, so its program records
none of the three. Add `-buildvcs=false` and compare with the program taken
out of the image; the image is not run for that. For the other platform,
put `arm64` in both places.

```sh
GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath \
  -ldflags "-s -w -X main.version=<version>" -o rebuilt-image ./cmd/trailsource
id=$(docker create --platform linux/amd64 docker.io/rainergewalt/trailsource:<version>)
docker cp "$id":/usr/local/bin/trailsource from-image && docker rm "$id"
sha256sum rebuilt-image from-image
```

The archives as a whole can be compared when `.goreleaser.yaml` at the tag
sets `info` for every entry of `files`. Owner, permissions and time of
every entry then come from that file and not from the checkout, and
`goreleaser release --clean --skip=publish` on the tag writes the published
archives again: the same bytes with the same GoReleaser version. Another
version may compress differently (2.12.5 and 2.20.6 do). The files of a zip
are the same then after unpacking, and so is the tar stream inside a
`tar.gz`:

```sh
gzip -dc trailsource_<version>_linux_amd64.tar.gz | sha256sum
```

Older archives, those of 0.1.5 among them, hold the user, the permissions
and the times of the machine that built them. Only their contents can be
compared, after unpacking.

## What this shows, and what it does not

A matching rebuild shows that the published program is what this source and
this Go version give on any machine; the machine of the release need not be
trusted for it. A signature shows that the holder of the key signed these
files. `qualification.json` is a signed statement that the checks passed;
those of `scripts/qualify.sh` among them run again from the tag with
`make qualify OUT=<dir>`.

None of it shows that the source is free of errors.

`docs/TESTING.md` records when a release was last checked this way.
