# Changelog

All notable changes to this project are documented here. The format follows
Keep a Changelog; versions follow Semantic Versioning.

## Unreleased

### Added

- `trailsource diff <old> <new>` compares two snapshot files of a live
  server without a broker, as text or with `--json`. Another order of the
  nodes is no change. `--fail-on` chooses which
  kinds of change (`added`, `removed`, `id_changed`, `id_reused`,
  `unresolved`, `ns_index`, `changed`, `shape`, `read_lost`, `write_lost`,
  `access`; default all but `access`) make it exit 1; exit 2 when the files
  cannot be compared (truncated, another `max_depth` that a browse
  reached, different skipped nodes, other browse roots, other format
  versions, a fingerprint that does not match the items), with the cause
  named. `--allow-incomplete` accepts truncated files, different depths and
  different skipped lists. The server's diagnostics object
  (`Server.ServerDiagnostics`), which holds nodes per connected client, is
  not compared. A note names sessions that differ in login or security.
  Lost read or write access (`read_lost`, `write_lost`) fails by default when
  the server took it from the variable, or from an anonymous session. With a login by user name
  it is `undecided` whether another user is the reason, since no file records
  the name, and likewise when the server did not return the rights
  (`access_unread`, recorded per variable): exit 2 unless a certain change
  makes it 1. The same goes for an array form that could not be read
  (`shape_unread`). A new right to write is listed with a note. A namespace
  under another index changes no variable and is a kind of its own
  (`ns_index`, once per namespace, with a note and in `--json` under
  `namespaces.renumbered`): a client that stored the index reaches other
  nodes or none, so it fails by default. The last line names the exit code
  and its cause.
- `diff` pairs variables by their path when a server gave them other node ids,
  as controllers do that number their variables in order. It lists the new node
  id of each (`id_changed`), compares the fields of the pair, and names every
  node id that belongs to another variable now (`id_reused`), where a client
  that stored it reads a wrong value without an error. Where the path is not
  unique, or the same node id proves nothing because the server gave them out
  anew, the variables are listed as `unresolved`. A pair says that the names
  are the same, not that the same sensor is behind them.
  State files of `run` are accepted as input.
- `diff` no longer takes the restart of a server for a change when only the
  numeric node ids in the namespace `http://opcfoundation.org/UA/Diagnostics`
  below the Server object are new.
  A server built with the OPC UA .NET Standard stack may number variables of
  its own administration there anew at every start. They are paired by path, everything
  else about them is compared, and a note counts them. Everywhere else
  another node id stays `id_changed`.
- `diff` compares two snapshots whose `--root` differs in the namespace URI
  only, for a server that builds the URI from its host name or got another one
  with an update. A note names both URIs. The text output names the exchange
  once, not for every variable.
- `trailsource browse <opc.tcp://...> --snapshot-out <file>` takes a
  snapshot without a configuration file: an anonymous session without
  encryption, with `--root`, `--max-depth`, `--max-nodes` (default 10000)
  and `--timeout`. It takes no password; an address that holds one is
  refused. `--config` stays the way to a secured session or a login.
- `trailsource diff --example` compares two snapshots of a made-up machine
  that are part of the program, so the first try needs no server and no file.
  They are also in `examples/interface-diff`, in the repository and in the
  release archives. Guide: `docs/COMPARE_INTERFACES.md`.
- `browse --wait <d>` waits until the server answers, without a session, for
  a server that is still starting.
- `browse` lists the namespaces in use and the objects below the root with
  the node ids that `--root` takes. A `--root` that is no node id is refused
  with an example of the form; one that the server does not know leads to
  that list.
- `browse --json` names the access levels the server did not return
  (`access_unread`); the items hold 0 for them.
- `trailsource browse --snapshot-out <file>` writes that snapshot file
  (`snapshot_version: 1`, described in `docs/RECORD_MAPPING.md`). It adds
  the array form of every variable (`value_rank`, `array_dimensions`),
  read only for snapshots, so a change from scalar to array is reported as
  kind `shape`; the browse limits; whether the browse was truncated or
  reached `max_depth`; the paths that could not be read or browsed; and how the session
  was secured, without credentials. `--force` now replaces an existing
  snapshot file as well as an existing mapping file; a replaced
  snapshot file keeps its permissions, and a link or device is not replaced.
  A user name or password
  in `source.endpoint` is left out of the file, and of the file that
  `--mapping-out` writes. `run`, its records,
  its state files and the fingerprint are unchanged; its browse sends the
  same requests as before.
- `browse --config` needs the `source` section only; `site`, `line` and
  `device` are for `run`. `--root`, `--max-depth`, `--max-nodes` and
  `--timeout` go before what the file says. `configs/browse-login.yaml` and
  `configs/browse-secured.yaml` are two files to fill in, also in the release
  archives.
- After a failed connection `browse` prints one line with the next step: whose
  certificate was refused and where it is, a refused login, a server without
  open or anonymous sessions, an address that does not answer. Without a
  certificate of its own it names the `gen-cert` command before it connects.
- `browse` refuses arguments it does not know; it used to ignore them.
- `browse` shows the rights of the session as `rw`, `r-`, `-w`, `--`, or `??`
  when the server did not return them. Until now every variable without
  write access was shown as `r`, also one that cannot be read. Node ids are
  printed with the namespace URI, as `browse_roots` should have them.
- `--help` exits 0 for every command.

- Release archives carry the full licence texts of every module linked
  into the binary and of the Go standard library in
  `third_party/licenses/`; the container image carries `LICENSE`, `NOTICE`
  and the same directory under `/usr/share/licenses/trailsource/`, with the
  texts of the licences of its Alpine base packages in
  `third_party/licenses/alpine/`. Until 0.1.4 the archives had `LICENSE`
  and `NOTICE` only and the image had neither.
- `scripts/third_party_licenses.sh` writes and checks that directory
  against the modules the binary links (`make check-licenses`, with
  negative controls); GoReleaser runs the check before it builds.
- `make qualify` runs the CI and release-gate checks locally and writes a
  machine-readable result (`qualify.json`); `make check-release` checks
  built archives and an image for the licence files. Releases no longer
  depend on a hosted CI service.
- `docs/VERIFY_A_RELEASE.md` lists the fingerprints of the two release
  keys and shows how to build the programs of a release again and compare
  them. The programs in the six archives and in both images of 0.1.5,
  built again from the tag on another machine, are the published ones bit
  for bit.

### Changed

- Group commit: the values of one publish response are appended to the
  journal, synced once and only then handed to MQTT, and the chain state
  is saved once. Such a group is at most 128 values (a larger response
  is committed every 128), plus an inventory record that a re-browse
  seals beside them. 0.1.3 and 0.1.4 synced the journal and the chain
  state for every record. No record is published before the sync that
  covers it; a failed write, sync or state save stops recording and
  publishes nothing of that group. The crash window grows from one record
  to the records of one group, none of them published; the next start
  reconciles it as `state_behind_journal`. After a power loss the end of
  the journal can instead be damaged over up to one group (missing lines,
  a cut-off line or zero bytes), which stops the start until that end is
  cut off by hand; nothing in it was published. Decision and
  measurements: `docs/ARCHITECTURE.md`, "Decisions".
- The health message carries `recording_lag_ms`, and the adapter logs
  when recording is more than 10 s behind the source (at most once a
  minute). `seq` and `chain_hash` in health are the committed position.
- Releases are built, checked and published locally as described in
  `docs/RELEASING.md` and no longer by GitHub Actions, and from this
  version the container image is published on Docker Hub instead of the
  GitHub Container Registry; its location is announced with the release.
  The `ghcr.io/rainergewalt/trailsource` tags up to `0.1.4` stay where
  they are.

### Fixed

- `source.password_file` works on Windows. TrailSource refused every file
  there, because Windows has no file mode and Go reports each file as readable
  by all. It now reads the file and logs that it cannot check who may read it.
  On Linux and macOS a file that group or others can read is still refused.
- `--timeout 30` says that the unit is missing instead of "parse error".
- The release archives hold every document that their documents link to.
- Every user can read the files of a release. Those of 0.1.5 have the
  permissions of the machine that built them: the user the container image
  runs as cannot read the licence texts under
  `/usr/share/licenses/trailsource/` (`Permission denied`), and the files of
  an unpacked archive can be read by the user who unpacked it only. Owner,
  permissions and time of every archive entry are now set in
  `.goreleaser.yaml`, the image sets the permissions of the licence texts
  itself, and `make check-release` fails on both. The archives no longer
  depend on the user, the umask and the file times of the checkout they are
  built from.
- Recording no longer falls behind the source on a slow disk. With three
  disk steps per value, 0.1.4 recorded about 3 values per second on a
  7200 rpm disk against 9.2 per second from the bundled simulator; the
  journal was up to 120 s behind, and `make scenario-broker-outage` failed
  with "no value read after the broker restart was journaled within 90 s"
  although the broker played no part.
- A stop (SIGTERM) is answered after the record in progress. Until 0.1.4
  the adapter first recorded every value of the publish response it was
  working on, and could pass over the stop for further responses while it
  was behind. Every record waited for the disk (the journal and the chain
  state were synced per record), so on a slow or busy disk the stop took
  longer than the 10 s that `scripts/scenario.sh` and container runtimes
  allow before SIGKILL, and the journal then ended without
  `source.connection_closed`: `make scenario-restart` failed with "timed
  out after 5 s waiting for source.connection_closed". Values that the
  server had delivered and that were not recorded are now named in that
  record as `unrecorded: {from, values}` instead of being dropped
  silently.

### Security

- Binaries, the container image and the checks are built with Go 1.26.12
  (the `go` line of `go.mod`, the Dockerfile build stage), and
  `golang.org/x/net` moves from v0.62.0 to v0.64.0. Together they fix
  GO-2026-7052 (excessive CPU usage in `ReverseProxy` when forwarding many
  trailers in `net/http/httputil`) and GO-2026-7051 (excessive CPU
  consumption in IDNA processing in `net/http`), both in `net/http` of
  go1.26.11 and in `golang.org/x/net` v0.62.0. `govulncheck` reports both
  as reachable, the first through the report writer and the second through
  the MQTT client's connect, so the release gate stopped the first
  qualification of 0.1.5.

## 0.1.4 - 2026-11-24

The first published release after 0.1.2. It contains everything listed
under 0.1.3 and one dependency update.

### Security

- `github.com/gorilla/websocket` moves from v1.5.3 to the upstream commit
  that fixes GO-2026-6278 (GHSA-w67g-5rqw-f597, a weak random source for
  the WebSocket mask key). The module is an indirect dependency of the MQTT
  client and is used only for `ws://` and `wss://` broker addresses.
  `govulncheck` reports it as reachable, so the release gate stopped 0.1.3.

## 0.1.3 - 2026-11-23 (tagged, not published)

The tag `v0.1.3` exists, but the release workflow stopped at `govulncheck`
before any archive or image was built. Use 0.1.4.

A correction release: no new features, connectors or configuration. It
closes two findings of the quality audit of 8 November 2026 that 0.1.2 had
left open, and one statement in the report that said more than the
verifier checks.

### Fixed

- **The journal is written before the chain state.** Through 0.1.2 the
  adapter saved the chain state first and appended the record afterwards,
  so a failed or short write left a state that had already counted a
  record the journal did not hold. A record is now appended and synced
  before the state is saved. A write error, a short write, a sync error or
  a failed state commit stops recording and the adapter.
- **Start-up reconciles state and journal.** An existing journal is checked
  at start. If the state is behind it, ahead of it or missing, the stream
  continues with a declared restart anchored at the end of the journal;
  the earlier state, the journal position and the observed difference are
  part of the hashed payload, and the text and HTML reports show the
  boundary. Sequence numbers that may already have been published are not
  reused. An invalid journal, a line with more than one JSON value, or a
  different hash for the same sequence number stops the start; existing
  journal bytes are never repaired or re-sealed.
- **Recording no longer waits for MQTT.** Through 0.1.2 a broker outage
  held up the recording loop, and journal records fell behind the time they
  were read. Delivery now runs from a bounded in-memory queue of 256
  records; the local journal continues independently. Records dropped on
  overflow, without a connection or at stop are counted as dropped; failed
  or timed-out attempts are counted separately as unconfirmed, because a
  timeout does not prove a loss. Health reports both counters, successful
  attempts and the queue depth. There is no durable outbox and no replay.
- **The scope statement of every report says what verification checked.**
  It said that each record links to the one before it. Links are checked
  from each stream's first record in the file onwards. A journal that
  begins with a restart whose earlier segment is not in the file verifies
  with a notice, so records before it cannot be checked; records cut off
  at the end of a stream, and a stream removed entirely, are not
  detectable without an anchor outside the file. The statement, the
  README and the help page now say so. The hash checks themselves are
  unchanged.

### Changed

- The README screenshot is retaken with the current verdict; its alt text
  names what it shows.

## 0.1.2 - 2026-11-15

A correction release: no new features. It addresses the quality audit of
8 November 2026.

### Security

- Binaries, the container image and CI are built with Go 1.26.11 (the `go`
  line of `go.mod`), `golang.org/x/net` v0.62.0, and the image runs on
  Alpine 3.24. 0.1.1 was built with Go 1.24, which no longer receives
  security fixes; `govulncheck` reported 42 reachable vulnerabilities of
  its standard library, among them in `crypto/x509`, which the trust-list
  check uses. `govulncheck` now runs in CI and in the release workflow and
  fails on any reachable vulnerability; `scripts/check_toolchain.sh` keeps
  `go.mod`, the Dockerfile and the toolchain in use at the same version.
- `security_policy`, `security_mode` and `auth` are compared exactly with
  the OPC UA names. 0.1.1 accepted an unknown `security_mode` (for example
  `signandencrypt`), connected without message security and recorded the
  configured string as the session's mode. Unknown values, a secured mode
  with policy `None` and a policy with mode `None` now stop the
  configuration before any connection, with the accepted values in the
  message.

### Fixed

- A broker that stops answering or goes away is no longer recorded as a
  `source.subscription_stalled` and `common.gap` of the OPC UA source, and
  the publish responses that wait meanwhile are no longer dropped. Values
  keep the time they reached the adapter as `read_at`. New scenario
  `make scenario-broker-outage`; what an outage does to the journal and to
  MQTT subscribers is in `docs/ARCHITECTURE.md`, "Broker outage".
- The report no longer ends with "unchanged since sealing": every report
  states what verification covers and what it does not. It shows the
  endpoint from the hashed records instead of the unhashed `context`, the
  producer version, the trailsource version and time that made it, and
  the journal's file name instead of its path. With `FAIL` the findings
  come first. Below 560 px its tables become stacked entries.
- A journal without records is `EMPTY`, not `OK`: `trailsource verify`
  exits 1 for it, and the report shows its own state.
- The first record of a new stream is reported as the start of the
  stream, not as a restart after a segment missing from the journal.
- `${VAR}` placeholders are replaced inside the parsed values: a secret
  with quotes, backslashes, `#` or a line break arrives unchanged.
  `config_version` of existing configurations is unchanged.
- Unset variables are named also when a configuration does not load.
- `mqtt.qos` outside 0 to 2 is an error instead of a silent 1.
- `trailsource` names an unknown command; the help lists the flags of
  `endpoints`; `browse --mapping-out` does not replace an existing file
  without `--force`; the MQTT connect timeout names the broker.
- The release workflow runs the trail-evidence conformance tests (L3);
  in CI they fail instead of skipping when the checkout is missing.

### Documentation

- README starts with the product question, describes what TrailSource
  records without statements about other tools, gives the measured browse
  size instead of "a few thousand nodes take seconds", lists the known
  limits of 0.1, and uses a placeholder host in the Docker example.
- `docs/ARCHITECTURE.md`: broker outage, journal size (about 2.3 KB per
  value record) and how to rotate a journal by hand.
- Versions agree: trail-evidence v0.2.1 everywhere, Python 3.9 or newer in
  the release text, Go 1.26.11, and `dev` for builds without a version.
- `docs/TESTING.md`: L3 in the release workflow, the new negative
  controls; `CONTRIBUTING.md`: how releases are tagged.

## 0.1.1 - 2026-11-07

### Fixed

- `make demo` on Linux: the adapters (uid 10001) could not write
  `.demo/state` and `.demo/journal`, created by the host user or by Docker,
  and restarted in a loop with `permission denied`. A demo-only one-shot
  service `demo-init` makes both directories writable before the adapters
  start, independent of the host uid.
- The version no longer carries the tag's leading `v`: `go install` builds,
  the container image and `make build` now report and record `0.1.0` like
  the release archives, instead of `v0.1.0`.
- `make sim-venv` uses only Python 3.9 or newer (asyncua 1.1.8 needs it)
  and stops with a clear message if none is found, instead of failing in
  pip with `No matching distribution found for asyncua==1.1.8`.

### Added

- `trailsource --version` as an alias of `trailsource version`.
- `make first-use` (`scripts/first-use.sh`): walks through the README and
  `docs/CONNECT_YOUR_SERVER.md` from a fresh clone, or with `RELEASE=x.y.z`
  against the published tag, `go install`, release archive and image, and
  stops at the first step that does not behave as documented. Testing
  levels in `docs/TESTING.md`.
- Conformance with the trail-evidence reference vectors
  (`TestReferenceVectors`): every valid vector within the producer role is
  reproduced byte for byte, a legacy integer `seq` verifies as written, and
  every invalid vector fails the verifier. CI checks out trail-evidence for
  it, so the reason-code catalog test now runs there too instead of being
  skipped. That showed that `source.subscription_stalled`, which TrailSource
  0.1 emits, is in the trail-evidence catalog only after v0.2.0;
  trail-evidence v0.2.1 lists it, and CI checks against that tag. Journals
  with the code verify with v0.2.0 unchanged.
- `scripts/check_demo_init.py`, run by `make ci` and in CI: the demo-only
  `chmod 0777` of `demo-init` may reach `.demo/state` and `.demo/journal`
  only (no other mount, no recursive chmod, no other path, no network).

### Documentation

- An evaluation report issue form, a "Feedback and support" section in the
  README (support is best effort, without a response-time promise), and
  `SECURITY.md` with GitHub private vulnerability reporting as the one path
  for vulnerabilities (#6).

- README: what a verified journal shows is stated exactly (no edit, removal
  or reordering without re-sealing everything after it; records cut off at
  the end are not detectable without an outside anchor), and a section
  "Using it with TrailMQ": topics need a topic rule and publish rights
  before the first run, TrailMQ does not read the journal. The comments in
  `docker-compose.yaml` and `configs/opcua-extruder.yaml` no longer suggest
  more than that.
- `docs/RECORD_MAPPING.md`: `context.host` is the operating-system host name
  of the adapter's machine and travels in every record and MQTT message.
- `docs/CONNECT_YOUR_SERVER.md`, step 2: names the security policies and
  logins that the interoperability runs of 3 November covered, instead of
  only the first two.
- README "Install": create `pki`, `state` and `journal` before the first
  `docker run` (Docker creates a missing bind-mount directory as root),
  mount the mapping directory, and state the Go 1.24 requirement for
  building from a clone.
- `docs/CONNECT_YOUR_SERVER.md`, step 5: the fields a local run has to
  change in the copied example (`state_dir`, `journal.path`,
  `mapping_file`, `mqtt.broker`); the README short form matches it.
- Links to trail-evidence v0.2.0 with both install lines (Go binary
  `trail-evidence`, `pip install trail-evidence` for `trail-evidence-py`);
  statements that it is still unpublished removed.
- Current address-space fingerprints in the README and
  `docs/SCENARIOS.md` samples; `make help` lists seven scenarios;
  `version` in the command list and `internal/trust` in the repository
  layout.

## 0.1.0 - 2026-11-03

First release: a read-only OPC UA source adapter that seals every
observation as a Trail Evidence Record (`trail.evidence/1`), publishes it
over MQTT and appends it to a local journal that verifies with the
trail-evidence reference verifier v0.2.0.

### Added

- OPC UA adapter (`trailsource run`): sessions with None, Sign or
  SignAndEncrypt (Basic256Sha256, Aes128_Sha256_RsaOaep,
  Aes256_Sha256_RsaPss), anonymous or username login (password from the
  environment or a 0600 file); server certificates only from an OPC UA
  trust list (`pki_dir`: `trusted/`, `issuers/`, `rejected/`), optional pin.
- Address space: batched depth-first browse with order-independent
  bindings (`entity_key` survives reordered references, renumbered
  namespaces and restarts), fingerprint over normalized path, NodeId,
  NodeClass and DataType, and `source.inventory.changed` records with a
  diff; a deleted monitored node triggers a re-browse.
- Values: `source.value.observed` with source, server and read timestamps,
  StatusCode and quality, the address-space fingerprint, a semantic role
  from a mapping file; every builtin type, arrays and structures encoded
  for RFC 8785.
- Lifecycle as records with reason codes from the trail-evidence catalog:
  start (`source.bridge.restarted`), connection established, lost, failed,
  restored and closed, certificate rejected, subscription stalled with the
  missed interval declared as `common.gap`; liveness read for half-open
  connections; keep-alive supervision of the subscription. Retained health
  with `last_event`, `last_seen` and an MQTT Last Will (`docs/STATUS.md`).
- Hash chain per source with `seq` as a decimal string, `chain_restart`
  and anchor on every start; `config_version` with secrets masked.
- `trailsource verify` (finding classes of the trail-evidence
  specification), `trailsource report` (text, self-contained HTML, JSON),
  `endpoints`, `browse --mapping-out`, `gen-cert --pki`, `config-version`.
- Seven local scenarios (`make scenarios`, `docs/SCENARIOS.md`): inventory
  change, gap, restart, tamper, server restart, half-open connection,
  silent subscription. `docs/CONNECT_YOUR_SERVER.md` for a server of your
  own.

### Interoperability

Tested against the Eclipse Milo demo server and the umati Sample-Server
(open62541): every offered combination of the three policies, Sign and
SignAndEncrypt, anonymous and (Milo) username login; all journals `valid`
with trail-evidence v0.2.0 (`docs/INTEROP.md`).

### Limits

- OPC UA only, and read-only: no Write or Call in any configuration.
- Not tested: certificate and issued-token logins, a server that refuses
  an untrusted client certificate, CA-signed server certificates with CRLs
  outside unit tests. One Milo session period refused username logins for
  about ten minutes for reasons not determined (`docs/INTEROP.md`).
- Keep-alive supervision relies on a monitored `ServerStatus.CurrentTime`;
  it is off for a server that rejects that item.
- Enumeration names are not resolved; no host-name check in server
  certificates; no automatic CRL download; no record signatures.

### Preview

- Modbus TCP and EtherNet/IP adapters (Python, `adapters/`) publish the
  same record format but are not part of this release: no reason codes,
  no `last_event`/`last_seen`, not in the container image.
