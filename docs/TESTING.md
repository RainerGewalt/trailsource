# Testing

How TrailSource is tested: which levels exist, what each one proves, and how
to run it. The `Makefile` is the entry point; this page explains what its
targets mean. The levels follow the testing concept of the Trail projects.

## Levels

**L1 Unit.** Logic decided from one function: the address-space
fingerprint, bindings and diff (`internal/inventory`), the mapping file and
its skeleton (`internal/mapping`), reason codes and the state model
(`internal/status`), configuration and `config_version`
(`internal/config`), JCS, sealing and verification rules
(`internal/evidence`), OPC UA value encoding and browse batching
(`internal/opcua`), certificate generation (`internal/certgen`). Go
`*_test.go` beside the code, plus the stdlib-only Python tests of the
preview evidence library (`adapters/pylib/tests`). `make test`; needs
nothing.

**L2 Component.** A unit with its real collaborators, in process: the trust
list against generated certificate chains with and without revocation lists
(`internal/trust`), the persistent chain position on temporary files
(`internal/chain`), the report against a fixture journal
(`internal/report`, `testdata/report`), the command line (`cmd/trailsource`),
the comparison of snapshot files against `testdata/diff` and the example the
README shows, whose printed output is compared with the program's
(`TestInterfaceDiffExample`).
`make test`; needs nothing.

Group commit (0.1.5, `docs/ARCHITECTURE.md`, "Decisions") is checked in
the same gate without any wall-clock threshold: the journal file, the
chain state store and the publisher of the tests write what they are
asked to do into one log. The tests assert the order for one publish
response (every write, one sync, one state save, then the publishes), a
failed write in the middle of a response, a failed sync and a failed
state save after the sync (nothing published, recording stopped, the next
start reconciles with `state_behind_journal`), a stop in the middle
of a response, a record sealed beside a response (also with real
goroutines under `-race`), a record that cannot be sealed in the middle
of a group, a failed state save with journaling disabled and per-node
topics on, and a line cut off in the middle (the start is refused until
the line is removed) (`internal/opcua/group_commit_test.go`,
`internal/chain`, `internal/journal`).

The OPC UA hardening of 0.1.3 adds deterministic failures in the
existing L1/L2 gate: journal write, short write and sync failures; a state
save failing after a durable append; state ahead of/behind the journal
and missing state; conflicting hashes, malformed/truncated journals,
foreign streams and reordered records; normal restart and manual rotation.
Every recovery fixture checks the unchanged prefix, final verification and
visible recovery limits in text and HTML reports. Its negative control
uses the unreconciled state and fails verification. A state ahead of the
journal never causes reuse of a possibly published sequence number.

`internal/mqttpub` uses a controllable transport to test a frozen broker,
bounded overflow, disconnect/reconnect without replay, timeouts, write
errors, copied message bodies, ordering, counter accuracy, concurrent
enqueue/close and shutdown. These tests also run under `go test -race ./...`.
They do not require a broker; `make scenario-broker-outage` covers the real
Paho/Mosquitto path, including journal rate and retained health counters.

**L3 Conformance.** TrailSource writes Trail Evidence Records and has to
agree with the reference:

- its own canonicalisation vectors (`testdata/vectors.json`), reproduced by
  the Go implementation and by the Python library;
- the reference vectors of trail-evidence (`TestReferenceVectors`): every
  valid vector within the producer role reproduces payload JCS,
  `content_hash`, core JCS and `chain_hash` byte for byte, a record with a
  legacy integer `seq` verifies as written, and every invalid vector fails
  TrailSource's verifier. Vectors that carry `profile` or `signature`, which
  TrailSource does not produce, are named in the test log;
- every reason code is in the trail-evidence catalog
  (`TestCodesAreInTheTrailEvidenceCatalog`);
- journals of real runs are checked with the reference verifier
  `trail-evidence verify` inside `make first-use`, which installs the
  pinned version for the run; that step cannot be skipped.

The first three read a trail-evidence checkout from `TRAIL_EVIDENCE_DIR`,
or from a checkout next to this repository; without one they are skipped
locally. In CI (`CI=true`, which GitHub Actions sets in every job) and
whenever `TRAIL_EVIDENCE_DIR` is set, a missing checkout fails them instead.
`ci.yml` and the release qualification (`make qualify`) both check out
trail-evidence v0.2.1, the first tag whose catalog lists
`source.subscription_stalled`, and set the variable.

**L4 Scenario.** Product behaviour against a running OPC UA server:
`make scenarios` runs the eight scenarios of `docs/SCENARIOS.md` with the
bundled simulator, a local Mosquitto and the adapter as plain processes, and
each one checks its own outcome (records, verification, bindings).
`docs/INTEROP.md` records the runs against servers of other
implementations; those are manual.

**L5 First use.** `make first-use` (`scripts/first-use.sh`) walks through the
README and `docs/CONNECT_YOUR_SERVER.md` as a new user would and stops at the
first step that does not behave as documented: install, the comparison of
two snapshots with and without a server, `make sim-venv`, the eight scenarios, the report, the guide for your own server (played by the
bundled simulator, including the documented failure of an unchanged example
configuration and a tampered copy of the journal), the Docker demo stack, and
the reference verifier.

- `make first-use` checks the committed `HEAD` from a fresh clone, so files
  that exist only in a working copy cannot help. This is the check before a
  tag.
- `make first-use RELEASE=0.1.1` checks what was published: the tag from
  GitHub, `go install …@v0.1.1`, the release archive against
  `checksums.txt`, and the GHCR image, each of which must report `0.1.1`;
  the demo stack then runs the published image. From 0.1.5 the image is
  on Docker Hub: `FIRST_USE_IMAGE=<repository>` names it
  (`docs/RELEASING.md`).

It needs what the README asks of a user (git, Go 1.26.12 or newer, Mosquitto,
Python 3.9 or newer, Docker with Compose v2) and the free ports it lists at
the top. It removes its processes, containers and working directory
afterwards (`FIRST_USE_KEEP=1` keeps the directory).

No tag without a passing `make first-use` on the release commit; if the
check after the tag fails, a patch release follows.

## Demo-only permissions

The demo service `demo-init` runs as root and makes `.demo/state` and
`.demo/journal` writable for everyone, so that the adapters (uid 10001) can
write on any host. `scripts/check_demo_init.py`, run by `make ci` and in CI
on `docker compose config --format json`, fails when that service could
reach anything else: a mount outside `.demo/`, a recursive or optioned
chmod, a path that is not one of its mounts, or a network.

## Determinism

A test proves a property with a signal that is ordered with it, never by
waiting. The scenarios and `make first-use` wait for the record, port or
message they need (a `source.node_added` record, the retained health message
with `last_event`, the simulator's port); the time bounds only stop a hang
and are never the assertion.

## Every fix ships with a negative control

A test for a fix has to be shown to fail without it: remove or mutate the
code under test, run the test, record that it fails, restore the file and
check that it is identical.

Recorded controls:

- `scripts/check_demo_init.py`: an extra mount `./configs:/demo/configs`, a
  recursive `chmod -R`, an additional path `/etc` and the repository root as
  mount source each make it fail; the unchanged compose file passes.
- `TestReferenceVectors`: with `anchor_hash` left out of the core, the
  vector `chain-restart` fails on core JCS and `chain_hash`; restored, it
  passes.
- `make first-use`, step "Independent verifier trail-evidence (L3)": the
  step installs the pinned trail-evidence (`TRAIL_EVIDENCE_VERSION`,
  default v0.2.1) into the run's own `bin/`, checks the reported version
  and verifies every journal with it; a verifier already on PATH is not
  used. Control: `TRAIL_EVIDENCE_VERSION=v0.0.0-missing make first-use`
  fails at that step with `go install trail-evidence@v0.0.0-missing
  failed … cannot be skipped` (exit 1); with the default it passes. Before
  this change the step printed `skipped` and the run ended green.

- `TestReferenceVectors`, `TestCodesAreInTheTrailEvidenceCatalog`
  without a checkout and with `CI=true`: both fail with `the trail-evidence
  checkout is required`. Control: with the `CI` condition removed from
  `trailEvidenceDir`, `TestReferenceVectors` is skipped and the run ends
  green, which is what the release workflow did before 0.1.2.
- `govulncheck` step and `scripts/check_toolchain.sh`: with the `go` line of
  `go.mod` set to 1.26.9, `govulncheck ./...` exits 3 with GO-2026-6809 and
  GO-2026-6859, and the toolchain check fails because the Dockerfile names
  1.26.11; with 1.26.11 both pass.

- `make scenario-broker-outage` (`scripts/check_broker_outage.py`):
  against 0.1.1 it failed in all three runs of 11 November. Once on
  `read_at`, which lagged up to 74 s behind the source timestamp; twice
  with a sealed `source.subscription_stalled` and a `common.gap` of about
  75 s while the server kept publishing, and the rebuilt subscription
  dropped the responses that were waiting, so about 100 instead of about
  700 value records reached the journal. Which of the two happens depends
  on which `select` case runs first after a blocked publish. Control: with `read_at` taken when the adapter
  handles the value instead of when it arrived, the scenario fails the
  same way; restored, it passes. `TestQueuedResponseIsNotAStall` fails
  when `stalled` ignores waiting responses, and
  `TestForwarderStampsArrivalWhileTheAdapterIsBusy` fails when the
  forwarder does not stamp the arrival.

- False alarms of `diff`: against an unchanged simulator, a snapshot with
  `max_depth` 16 and one with 3 used to give `19 removed` and exit 1. With
  `depthsDiffer` returning false, `TestDiffRefusesIncomparableFiles` fails on
  `browse_depth`; with a missing `depth_limited` taken for a complete browse,
  it fails on `depth-16-unknown.json`; with the limit not recorded in the
  walk, `TestDepthLimitIsNamed` fails. With the skipped list limited to
  "access denied" again, `TestFailedReadsAreMarkedOnTheSnapshotPath` fails
  for a failed node read and for a failed data type. With the server's
  diagnostics compared, in the items or in the skipped list,
  `TestDiffFixtures/client_sessions` fails. With an address that holds a
  password accepted, `TestForBrowseRefusesCredentialsAndOtherAddresses`
  fails. Each file was restored and compared afterwards.
- Write access in `diff`: with a lost CurrentWrite counted as `access`,
  `TestDiffFixtures` and `TestKindOfAccessChanges` fail; with an unread
  level taken as read, `TestDiffLeavesUserRightsUndecided` fails on
  `access_unread`, and with it not named by the browse,
  `TestUnreadAccessLevelsAreNamed` fails; with two logins by user name taken
  for the same user, or another kind of login accepted, it fails on
  `user_context`; with the undecided loss counted as certain, or exit 2
  given before a certain change, `TestDiffFixtures` or
  `TestDiffLeavesUserRightsUndecided` fails.
- From the server to the file: `cmd/trailsource/browse_server_test.go` runs
  the command line against an OPC UA server in the test process. With
  `truncated`, `skipped`, `max_depth` or the array form not carried from the
  browse into the file, `TestBrowseWritesWhatItSaw` fails; with the
  credentials of the endpoint kept,
  `TestBrowseLeavesOutCredentialsOfTheEndpoint`; with an unread array form
  passed as no change, `TestFailedReadsAreNeitherChangeNorAllClear`,
  `TestFailedReadOfAnArraySize` and `TestDiffLeavesUnreadShapeUndecided`; with an unreadable root variable not
  listed, `TestUnreadableRootVariableIsNamed`; with the order of nested roots
  ignored, `TestNestedRootsInAnotherOrderAreRefused`; with doubts about any
  right ignored under `--fail-on access`,
  `TestDiffLeavesEveryRightUndecidedOnRequest`; with server text printed
  unquoted, `TestBrowseQuotesServerText` or `TestDiffQuotesEveryServerText`;
  with the permissions of a replaced file reset or a link replaced,
  `TestForceKeepsPermissionsAndRefusesLinks`.
- Read access: a client that reads or subscribes to a variable without
  CurrentRead gets `BadNotReadable`, or `BadUserAccessDenied` when only its
  session lost the right (checked with an asyncua 3.0.0 server and client;
  the older asyncua 1.1.8 states the rights and does not enforce them).
  `diff` used to list this as `access` and exit 0. With the loss counted as
  `access` again, or `read_lost` taken out of the default,
  `TestLostRightsOfARunningServer`, `TestDiffFixtures` and four more fail;
  with a level that lost both rights given one kind only, `TestDiffFixtures`;
  with the loss of a named user taken as certain, or no doubt raised by an
  unread level or another kind of login, `TestDiffLeavesUserRightsUndecided`.
- Namespace index: a client that stored node ids with the index reaches
  other nodes or none once the namespace has another one, and its own test
  may be the only one to fail. `diff` used to say so in a note and exit 0.
  With `ns_index` taken out of the default or not counted,
  `TestDiffFixtures`, `TestLostRightsOfARunningServer` and four more fail,
  with the new index not found `TestMovedNamespaceIsCountedOnce` as well;
  still failing when `--fail-on` leaves it out, `TestDiffFixtures` and
  `TestDiffTextOutput`; with its line not printed, a moved index alone
  printed as "no change" or the note missing, at least `TestDiffTextOutput`,
  `TestDiffCountsEveryMovedNamespace` and `TestLostRightsOfARunningServer`;
  with the URI printed as the file has it, `TestDiffQuotesEveryServerText`;
  counted per variable, or with a new namespace or every namespace taken as
  moved, `TestDiffCountsEveryMovedNamespace` among others.
- Node ids given out anew: `TestMatch` holds the cases, and
  `TestMatchLosesNoVariable` checks on 5000 generated pairs of servers that
  every variable is in the result once, in any order of the nodes and in both
  directions. Without the pairing by path, with a path
  that several variables share taken for unique, with the same node id always
  or never taken for the same variable, with reuse not reported, or with
  shared paths listed as added and removed, `TestMatch` fails, and
  `TestDiffFixtures` or `TestDiffNamesWhatIsUnresolved` with it.
- Another namespace URI in the browse root: with such roots refused, or
  compared without the note, `TestDiffFollowsAnExchangedNamespaceURI` and
  `TestAnotherNamespaceURIIsCompared` fail; with the identifiers not compared,
  a namespace that both files use accepted, or two files without a variable
  accepted, `TestExchangedRoots` fails; with node ids that look the same on
  both sides, or a line per variable for the path,
  `TestDiffFollowsAnExchangedNamespaceURI`; with a path that changed in more
  than the namespace left out, `TestOnlyNamespace`.
- Logins and encryption: `TestNextStep` holds one case per refusal. It fails
  when a server that refuses TrailSource's own certificate or an anonymous
  session gets the line of another refusal, or an address that does not answer
  a hint at `endpoints`; `TestBrowseConfigurations` when the missing own
  certificate is not named before connecting;
  `TestLoadForBrowseNeedsTheSourceOnly` when `run` accepts a file without
  `site`; `TestLoadForBrowseTakesTheCommandLineFirst` when a file hides
  `--root` or a limit. The whole
  way (missing certificate, server certificate refused, own certificate
  refused by the trust list of the server, snapshot) was run once, on
  2026-12-24, against an asyncua 3.0.0 server that accepts only encrypted
  sessions with a login, and the login without encryption and the refusals
  against two more. These servers are not part of the test suite.
- Windows: the binaries for Windows are cross-compiled and vetted here, not
  run. `TestSecretFileByOperatingSystem` covers the rule for the password file
  on Linux by passing the name of the system; it fails when Windows refuses
  the file, or when any other system accepts one that others can read.
- What `browse` prints: with `r` as the default for every variable, an unread
  right shown as `--`, unread rights known only with `--snapshot-out`, or node
  ids with the index, `TestBrowseShowsRights` fails; with the objects below
  the root not listed, a `--root` that is no node id accepted, or an unknown
  one without a hint, `TestBrowseLeadsToTheRoot`; with `--wait` ignored or
  given up at the first refusal, `TestBrowseWaitsForTheServer`; with help
  taken for an error, `TestHelpIsNoError`.
- Release files that only the machine of the build could read: 0.1.5 took
  owner, permissions and times of its files from the checkout. The user of
  its image (uid 10001) can read none of the licence texts, and an unpacked
  archive can be read by one user only. `make check-release` now runs
  `scripts/check_artifact_metadata.py`. It fails on the published archives
  of 0.1.5 (24 of 25 entries with mode 0600, owner `dev`, two times) and on
  its image (22 files and 17 directories for root only), and
  `scripts/test_third_party_licenses.sh` holds a control per kind of
  finding. With an entry of `files` in `.goreleaser.yaml` given as a plain
  path or without `info`, with another mode or time, or without
  `builds_info`, `TestArchiveEntriesDoNotComeFromTheBuildHost` fails. Run
  once, on 2026-12-25: from a checkout that only its owner can read, the
  old Dockerfile gives an image whose user reads 0 of 22 licence files and
  on which the check fails, the new one an image whose user reads all 22
  and which passes. Two checkouts of one commit, one of them with another
  owner, permissions for the owner only, file times of 2021, another time
  zone and one CPU, give the same `checksums.txt` with GoReleaser 2.20.6.
  GoReleaser 2.12.5 compresses differently; the tar streams and the
  unpacked files are the same.
- Rebuild of a release (`docs/VERIFY_A_RELEASE.md`), run on 2026-12-25 for
  0.1.5 on a machine that had no part in the release: the six programs of
  the archives and the two of the image, built again from the tag, have the
  published SHA-256. With another version string, or without `-trimpath`,
  the program has another one. The five signatures verify with the two
  keys listed there, with Python `cryptography` and with OpenSSL alone;
  with one byte added to a file, or the text of another role, they do not.

## Commands

- `make test`: Go tests and the Python unit tests (L1, L2, L3 when a
  trail-evidence checkout is available).
- `make ci`: gofmt, vet, tests, Python compile, Compose configuration and
  the demo-init check.
- `make scenarios`: L4. `SCENARIO_MQTT_PORT` and `SCENARIO_OPC_PORT` move
  its ports; `make first-use` passes them on, and the Compose variables
  `MQTT_PORT`, `OPCUA_PORT`, `MODBUS_PORT` and `ENIP_SHIM_PORT` move the
  host ports of its demo stack.
- `make first-use`, `make first-use RELEASE=x.y.z`: L3 to L5.

## CI

`.github/workflows/ci.yml` runs the toolchain check
(`scripts/check_toolchain.sh`: the `go` in use and the Dockerfile's build
stage are the version of `go.mod`), gofmt, build, vet, the Go tests with
trail-evidence v0.2.1 checked out, `govulncheck` (fails on any reachable
vulnerability), the Python compile and unit tests, and the Compose
configuration with the demo-init check, on every push and pull request.
The release qualification (`make qualify`, `docs/RELEASING.md`) runs the
same checks locally, L3 and `govulncheck` included, before GoReleaser and
the image are built; GoReleaser runs the
toolchain check again before it builds the archives. The scenarios and `make first-use` are not part of CI: they need a
local Mosquitto, the simulator and Docker on fixed ports. They run by hand
before and after every tag.
