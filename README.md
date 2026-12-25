<p align="center">
  <img src="docs/brand/trailsource-mark.svg" width="96"
       alt="TrailSource logo: a source point with signals read from it." />
</p>

<h1 align="center">TrailSource</h1>

**Is the OPC UA interface still the one we agreed on?** After a controller
or firmware update, a variable can be gone, have another data type, be an
array instead of a single value, or no longer be readable or writable. The
server does not announce it, and the client that depends on it fails later.

TrailSource takes a read-only snapshot of a server's variables and compares
it with a later one. Another order is no change. A server that hands out its
node ids anew is one: `diff` pairs the variables by path and names every
node id that reaches another variable now. A namespace under another index
is one as well, for every client that stored the index. Use it

- before and after a controller or firmware update,
- during commissioning, against the agreed state,
- between FAT and SAT,
- in an automated regression test: the exit code says whether something
  changed.

The comparison needs one binary: no configuration file, no MQTT broker, no
database.

## Try it without a server

The program carries two snapshots of a made-up extruder, before and after a
controller update:

```sh
trailsource diff --example
```

```
old  example: before.json  (taken 2026-06-15T08:00:00.000Z, 8 variables)
new  example: after.json  (taken 2026-12-14T08:00:00.000Z, 8 variables)
note the namespace urn:example:extruder moved from index 2 to 3: a client that stored node ids with ns=2 now reaches other nodes or none; with the namespace URI (nsu=...) they still fit

- Plant.Extruder.OrderId                                       string nsu=urn:example:extruder;s=Plant.Extruder.OrderId
+ Plant.Extruder.BarrelZone02.TempActualC                      float64 nsu=urn:example:extruder;s=Plant.Extruder.BarrelZone02.TempActualC
~ Plant.Extruder.MachineState                                  user_access_level: 1 r- -> 0 -- (read_lost) nsu=urn:example:extruder;s=Plant.Extruder.MachineState
~ Plant.Extruder.MeltPressureBar                               array_dimensions: "[]" -> "[4]" (shape) nsu=urn:example:extruder;s=Plant.Extruder.MeltPressureBar
~ Plant.Extruder.MeltPressureBar                               value_rank: "-1" -> "1" (shape) nsu=urn:example:extruder;s=Plant.Extruder.MeltPressureBar
~ Plant.Extruder.MeltTempC                                     data_type: "float64" -> "float32" (changed) nsu=urn:example:extruder;s=Plant.Extruder.MeltTempC
~ Plant.Extruder.RecipeId                                      access_level: 3 rw -> 1 r- (write_lost) nsu=urn:example:extruder;s=Plant.Extruder.RecipeId
~ Plant.Extruder.RecipeId                                      user_access_level: 3 rw -> 1 r- (write_lost) nsu=urn:example:extruder;s=Plant.Extruder.RecipeId
~ namespace urn:example:extruder                               index: 2 -> 3 (ns_index)

1 added, 1 removed, 1 ns_index, 1 changed, 1 shape, 1 read_lost, 1 write_lost
exit 1: added, changed, ns_index, read_lost, removed, shape, write_lost
```

`-` is gone, `+` is new, `~` has changed. A `!` line would name a node id that
belongs to another variable now, a `?` line what cannot be told. `value_rank` from `-1` to `1` is a
single value that became an array. `MachineState` can no longer be read by
this session (`read_lost`), `RecipeId` no longer be written by anyone
(`write_lost`). The namespace has another index (`ns_index`): no variable
changed, but a client that stored `ns=2;...` reaches other nodes or none.
That the server lists its nodes in another order is not mentioned at all.
The exit code is 1; `--fail-on` chooses what counts, and a client that uses
the namespace URI can leave out `ns_index`. The two files are also in
`examples/interface-diff`.

From release 0.2.0 on, one line is enough, with Go or with Docker:

```sh
go run github.com/RainerGewalt/trailsource/cmd/trailsource@v0.2.0 diff --example
docker run --rm docker.io/rainergewalt/trailsource:0.2.0 diff --example
```

On Windows unpack the zip file of the release, open a terminal in that folder
and run `.\trailsource.exe diff --example`.

Before that release, build it from a clone: `make build` writes
`bin/trailsource`.

## Compare your own server

```sh
trailsource browse opc.tcp://<your-server>:4840 --snapshot-out before.json
# ... update the controller ...
trailsource browse opc.tcp://<your-server>:4840 --snapshot-out after.json
trailsource diff before.json after.json
```

`browse` only reads. It also lists the server's namespaces and objects;
`--root` with one of the node ids it shows limits the comparison to that
part, usually the plant without the server's own nodes. This short form opens
an anonymous session without encryption. For encryption or a login fill in
`configs/browse-secured.yaml` or `configs/browse-login.yaml` and use
`browse --config <file>`. `diff` works offline and exits 0 for no change, 1
for a change and 2, with the reason, when the files do not allow an answer.
[Compare two states of an OPC UA interface](docs/COMPARE_INTERFACES.md)
covers renumbered node ids, secured servers, Windows, FAT and SAT, a test in
CI, and what a comparison cannot see.

`diff` and `browse` with a server address are new in 0.2.0.

## Record continuously

Two snapshots show that something changed between two days, not when.
`trailsource run` stays connected. It is for integrators who need to know,
months later, which address space a value belonged to, what changed on the
server, and where data is missing and why. It seals every observation as a
Trail Evidence Record into a local journal that `trailsource verify` checks
offline, and publishes the records over MQTT.

Status: v0.1, OPC UA only, read-only. The Modbus TCP and EtherNet/IP
adapters in this repository are a preview and not part of the 0.1 gate
(see "Preview adapters" below).

![TrailSource HTML report of version 0.1.4. Verify OK: 141 records in 1 stream, 0 errors, 1 notice; all records in this journal pass hash verification, and every chain link holds from each stream's first record in this file onwards. Stream plant-a-ext-01-extruder-01-opcua with 134 value observations from 30 nodes, all of good quality. Address space generation 2 adds Plant.Line01.Extruder01.BarrelZone07.TempActualC and TempSetpointC. One connection gap of 8.023 seconds with the reason source.connection_lost and the last value before the gap.](docs/screenshots/report-server-restart.png)

*`trailsource report --html` for the journal of `make
scenario-server-restart`, a local run of v0.1.4 against the bundled
simulator on 30 November 2026: the server comes back after a gap of
8.023 seconds in this run (the length varies from run to run) with two
new variables, and the report names both the gap and the new
address-space generation.*

A walk-through of one run, with its full output and what it does not
show: [What changed in my OPC UA data source?](docs/what-changed-in-my-opc-ua-data-source.md)

## Three questions the recording answers

Each answer is one command, runs locally in about half a minute against the
bundled simulator, and needs neither Grafana nor hardware nor Docker. Go
1.26.12 or newer, Mosquitto and Python 3.9 or newer for the simulator are
enough: `make sim-venv` installs `asyncua` into `.demo/sim-venv` (see
`docs/SCENARIOS.md`).

**Which address space was valid?**

```sh
make scenario-inventory-change
```

The simulator adds two nodes at runtime. Every value record names the
fingerprint and generation of the address space it was read against; the
change itself is one `source.inventory.changed` record with
`reason_code: source.node_added` and the diff: which nodes, with which
NodeId, data type and access level.

**What has changed since it was recorded?**

```sh
make scenario-tamper
```

One value in a copy of the journal is edited. Verification reports
`hash_mismatch` on that line. If the edited record is also re-sealed, the
line passes and the next one reports `chain_break`.

**Where was the gap?**

```sh
make scenario-gap
```

The simulator stops for a few seconds. The adapter records
`source.connection_lost` with the reason about a second after the last
value, reconnects, records `source.connection_restored`, and the chain
continues. The report shows the gap with begin, end and duration.

`make scenario-restart` adds the fourth case: an adapter restart is a
`source.bridge.restarted` record with `common.restart`, anchored to the
last hash before the stop, and verification reports it as a notice, not as
an error. `make scenario-server-restart` brings the server back with
reversed references, a renumbered namespace and two new variables: the
diff is the two variables, and every other `entity_key` stays. `make
scenario-half-open` keeps the connection open but silent: the loss is a
record seven seconds later, with its reason. `make
scenario-silent-subscription` keeps the session answering but drops every
publish response: the stall is a record after the keep-alive window, the
subscription is rebuilt, and the missed interval is declared as a gap.
`make scenario-broker-outage` freezes and then kills the MQTT broker while
the server runs on: nothing in the journal blames the source, and every
value keeps the time it arrived as `read_at` (docs/ARCHITECTURE.md,
"Broker outage", for what an outage does to the journal and to MQTT
subscribers).

## Report

`trailsource report` turns a journal into something a person reads: per
stream the period, records per event type, value quality, address-space
generations with their diff, gaps with begin, end, duration and reason,
restarts, the state at the end, and the verification result.

```sh
./bin/trailsource report journal/plant-a-ext-01-extruder-01-opcua.jsonl
./bin/trailsource report journal/plant-a-ext-01-extruder-01-opcua.jsonl --html report.html
```

```
Verify   OK: 141 records in 1 stream(s), 0 error(s), 1 notice(s)
         All records in this journal pass hash verification, and every chain
         link holds from each stream's first record in this file onwards.

Stream plant-a-ext-01-extruder-01-opcua
  Period    2026-11-03T17:23:39.721Z .. 2026-11-03T17:23:59.958Z (20.237s)
  At end    source.connection_closed, last seen 2026-11-03T17:23:59.784Z
  Records   141
    source.value.observed           135
    source.connection.changed         4
    source.bridge.restarted           1
    source.inventory.changed          1
  Values    28 nodes; quality good 135, uncertain 0, bad 0; without source timestamp 0

  Address space generations (1)
    gen 1   seq 2      2026-11-03T17:23:39.746Z  source.inventory_initial   28 nodes  sha256:f276db9dd6d9...

  Gaps (1)
    connection 2026-11-03T17:23:45.752Z .. 2026-11-03T17:23:55.763Z  10.011s
               source.connection_lost opc connection state Closed
               last value before the gap: 2026-11-03T17:23:44.749Z
```

`--html` writes one self-contained file without scripts or external
resources, in light and dark; below 560 px the gap, restart and finding
tables become stacked entries, so a phone shows duration, reason and
finding without sideways scrolling. `--json` prints the same content for
other tools. The report reads the journal and never changes it;
`trailsource verify` is the command whose exit code says whether the chain
holds.

The report shows only what the hashes cover: the producer and its version,
and the endpoint from the payload of the connection and inventory records.
The `context` member of a record (site, line, device, host) is not hashed
and not shown. Every report ends with what verification covers and what it
does not. With `FAIL` the findings come right after the verdict; a journal
without records is `EMPTY`, never `OK`, and `trailsource verify` exits 1
for it. The report names the journal by its file name only, and says which
trailsource version made it and when.

## Where this fits

TrailSource is not a protocol gateway: it reads OPC UA and nothing else,
and it does not move data into databases. What it records with every
value is the address space, session and configuration the value was
observed under; address-space changes and connection gaps are records of
their own; and a hash chain shows later edits. Because it only reads, it
can run next to a gateway you already use, against the same server. If
that provenance is not needed, TrailSource adds nothing.

## Using it with TrailMQ

TrailSource is a standard MQTT client and needs no particular broker.
[TrailMQ](https://github.com/RainerGewalt/TrailMQ) is a policy-controlled
MQTT broker: every publish has to pass the role permission of the
adapter's account and a topic rule for its topics, and topics in a
namespace that no rule governs are denied until one does. Before the first
run, give the adapter's role publish rights on
`trailsource/<site>/<line>/<device>/#`. A refused publish is recorded in
TrailMQ with identity, topic and a reason code that names the check that
refused it. TrailMQ does not read or verify the TrailSource journal; that
stays with `trailsource verify` and the trail-evidence verifiers.

## What it does

- Connects to an OPC UA server (None, Sign or SignAndEncrypt; anonymous or
  username). A secured session uses only a server certificate from the
  OPC UA trust list in `pki_dir` (plus an optional pin); a refused one is
  kept in `rejected/` and recorded. It browses the address space below
  configured roots and computes a fingerprint over the sorted normalized
  paths, NodeIds, node classes and data types of every Variable node, so a
  reorder or a renumbered namespace is no change and a rename or move is.
  Each variable's `entity_key` is derived from its browse path: it survives
  another order, another node id and a restart, and changes with a rename or
  a move. The browse
  is batched per group of siblings; against a public demo server over the
  internet it visited 3,213 nodes in 38 s (`docs/INTEROP.md`). Servers
  with thousands of monitored items have not been tested.
- Persists that snapshot and diffs it on every connect and re-browse, and
  when the server deletes a monitored node. A different fingerprint
  produces one `source.inventory.changed` record with the added, removed
  and changed nodes, the access levels the session saw, and the session
  identity.
- Subscribes to all Variable nodes and emits one `source.value.observed`
  record per data change with three timestamps (source, server, read), the
  StatusCode, the native NodeId, a stable `entity_key`, a `semantic_role`
  from a versioned mapping file, and the inventory fingerprint as the
  record's `addressspace` policy. Every OPC UA builtin type, arrays,
  ExtensionObjects and decoded structures are encoded so that they hash
  identically in every RFC 8785 implementation.
- Records every session start, loss, failed attempt and orderly stop as
  `source.connection.changed` with a reason code from the shared
  [trail-evidence](https://github.com/RainerGewalt/trail-evidence) catalog
  (`docs/STATUS.md`). The
  retained health topic carries the state of the source as `last_event`
  and `last_seen`, and an MQTT Last Will.
- Seals every record into a per-source hash chain (`seq`, `prev_hash`,
  `content_hash`, `chain_hash`). Sequence numbers survive restarts; the
  first record after a start, `source.bridge.restarted` with
  `reason_code: common.restart`, carries `chain_restart` and anchors to the
  last persisted hash.
- Hashes its own configuration into `config_version` with secret keys
  masked, and appends every record to a local JSON Lines journal that
  `trailsource verify` checks offline with the finding classes of the
  Trail Evidence Record specification.

The record format is the Trail Evidence Record v1 (see
`docs/RECORD_MAPPING.md`). Canonicalisation uses `github.com/gowebpki/jcs`;
journals written by TrailSource verify with the
[trail-evidence](https://github.com/RainerGewalt/trail-evidence) v0.2.1
reference verifier with the same findings. It comes as a Go binary,
`trail-evidence`, and as a Python package whose command is
`trail-evidence-py`:

```sh
go install github.com/RainerGewalt/trail-evidence/go/cmd/trail-evidence@v0.2.1
trail-evidence verify journal/<source-id>.jsonl

pip install trail-evidence==0.2.1
trail-evidence-py verify journal/<source-id>.jsonl
```

## What it does not do

- It does not write. No OPC UA Write or Call, in any configuration.
- It does not sign records, notarise anything, or make any statement about
  regulatory compliance. A verified journal shows that it is internally
  consistent: from each stream's first record in the file onwards, no record
  was edited, removed, inserted or reordered without re-sealing everything
  after it. If a stream's first record in the file is a restart whose
  earlier segment is missing, records before it cannot be checked. Records
  cut off at the end of a stream, and a stream removed entirely, are not
  detectable without an anchor outside the file, and whoever controls the
  file can rewrite and re-seal all of it.
- It is not a broker, historian, dashboard or rules engine.

Known limits (as of 0.1.5; versions through 0.1.2 wait for MQTT in the
recording loop and save chain state before the journal):

- MQTT delivery uses a bounded in-memory queue of 256 records. Overflow
  and disconnected sends are dropped from transport; failed or timed-out
  attempts are counted as unconfirmed. There is no durable outbox or
  application replay. The local journal continues independently; disk
  stalls and source-side losses remain possible. Health reports transport
  counters once the broker is reachable (`docs/ARCHITECTURE.md`, "Broker outage").
- With journaling enabled, the values of one publish response are
  appended, synced together and only then published; the chain state is
  saved once per response (group commit from 0.1.5; 0.1.3 and 0.1.4 synced
  every record on its own). A response with more than 128 values is
  committed every 128; an inventory record sealed beside the values joins
  their group. A crash can leave up to one such group of records in the
  journal that the saved state does not know, none of them published.
  After a power loss the unsynced end of the journal, up to about one
  group, can be missing, cut off in the middle of a line or filled with
  zero bytes. A cut-off or zero-filled end stops the start ("Invalid
  journals are preserved"); those lines were never published, so cutting
  the journal back to its last complete, verifying line loses nothing
  that left the adapter (`docs/ARCHITECTURE.md`, "Decisions"). A disk that is slower than the source still delays recording;
  `recording_lag_ms` in the health message shows it. A write/sync/state
  error stops the adapter. On
  restart a verified journal supplies the anchor, and a disagreement with
  saved state is recorded explicitly. This cannot establish whether a
  crash or changed files caused the disagreement, or restore missing
  records. Invalid journals are preserved and startup fails.
- One journal file per source, about 2.3 KB per value record, no built-in
  rotation; `verify` and `report` read the whole file into memory. How to
  rotate by hand: `docs/ARCHITECTURE.md`, "Journal size and rotation".

## Install

Binaries for Linux, macOS and Windows (amd64, arm64) are attached to every
[release](https://github.com/RainerGewalt/trailsource/releases), with
`checksums.txt`. Each archive holds `trailsource`, `LICENSE`, `NOTICE`,
this README, `docs/COMPARE_INTERFACES.md`, `docs/CONNECT_YOUR_SERVER.md` and
the two example snapshots: enough for a server of your own. The scenarios and the simulator behind the three questions above
need a clone of the repository.

With Go 1.26.12 or newer:

```sh
go install github.com/RainerGewalt/trailsource/cmd/trailsource@latest
```

Building from a clone (`make build`, which the scenarios run first) needs
the same Go 1.26.12 or newer. The `go` line of `go.mod` names that
toolchain, and the release archives, the container image and CI are built
with exactly it; CI and the release qualification (`docs/RELEASING.md`)
run `govulncheck` and fail on any vulnerability the code can reach. An older `go` with the default
`GOTOOLCHAIN=auto` downloads 1.26.12 on first use; with
`GOTOOLCHAIN=local` it stops with an error.

Container image (linux/amd64, linux/arm64, runs as uid 10001, contains the
OPC UA adapter only). The commands below use the image of 0.1.4 on the
GitHub Container Registry, where the tags up to 0.1.4 stay. From 0.1.5 the
image is published on Docker Hub; its location is announced with the
release, in the release notes. Use that reference in place of
`ghcr.io/rainergewalt/trailsource` (`docs/RELEASING.md`, "GHCR to Docker
Hub"):

```sh
docker pull ghcr.io/rainergewalt/trailsource:0.1.4
docker run --rm ghcr.io/rainergewalt/trailsource:0.1.4 endpoints opc.tcp://<your-server>:4840
```

Replace `<your-server>` with the host of your OPC UA server; the container
needs a network route to it.

Against a server of your own: write the configuration as described in
`docs/CONNECT_YOUR_SERVER.md` with container paths (`pki_dir: /pki`,
`state_dir: /state`, `journal.path: /journal/<source-id>.jsonl`,
`mapping_file: /config/mapping/<file>.yaml` or no `mapping_file` at all)
and an MQTT broker the container can reach. Create the directories before
the first run: Docker creates a missing bind-mount directory as root, and
the container's user then cannot write to it (`permission denied`).

```sh
mkdir -p pki state journal configs/mapping
docker run --rm --read-only --user "$(id -u):$(id -g)" \
  -v "$PWD/my-server.yaml:/config/trailsource.yaml:ro" \
  -v "$PWD/configs/mapping:/config/mapping:ro" \
  -v "$PWD/pki:/pki" -v "$PWD/state:/state" -v "$PWD/journal:/journal" \
  -e TRAILSOURCE_OPCUA_USERNAME -e TRAILSOURCE_OPCUA_PASSWORD \
  ghcr.io/rainergewalt/trailsource:0.1.4 run --config /config/trailsource.yaml
```

TrailSource only reads from the server; `--read-only` also keeps the
container's own filesystem read-only, so the three writable mounts are
the only places it writes (trust list decisions in `pki/rejected`, chain
and inventory state, journal). The mapping directory is mounted read-only
and is only read when the configuration sets `mapping_file`; without one,
every node gets a role derived from its name. Run `browse` instead of `run`
with the same mounts for a first look without MQTT.

## Quick start

```sh
make scenarios                # all eight scenarios (docs/SCENARIOS.md), local processes
```

Your own server, step by step (endpoints, security, certificate, first
browse, mapping file, run): `docs/CONNECT_YOUR_SERVER.md`. The short form,
with a configuration that uses local paths (`state_dir: state`,
`journal.path: journal/<source-id>.jsonl`, a reachable `mqtt.broker`; step
5 of that guide lists every field to change):

```sh
make build
./bin/trailsource endpoints opc.tcp://<your-server>:4840
./bin/trailsource browse --config my-server.yaml --mapping-out configs/mapping/my-server.yaml
./bin/trailsource run --config my-server.yaml            # with mapping_file: configs/mapping/my-server.yaml
./bin/trailsource verify journal/*.jsonl
./bin/trailsource report journal/<source-id>.jsonl --html report.html
```

With Docker, the demo stack (simulators, Mosquitto, adapters):

```sh
make demo
mosquitto_sub -h localhost -t 'trailsource/#' -v
make verify
make demo-down
```

## Commands

```
trailsource run --config <file>                  run the OPC UA adapter
trailsource endpoints <opc.tcp://...>            security policies, modes, token types, server certificate
trailsource browse <opc.tcp://...> --snapshot-out <file>
                                                 write a snapshot file for diff, without a configuration
trailsource browse --config <file>               one read-only browse, optional --snapshot-out, --mapping-out [--force]
trailsource diff <old.json> <new.json>           compare two snapshot files; exit 0 same, 1 changed, 2 not comparable
trailsource gen-cert --uri <urn>                 client certificate for Sign and SignAndEncrypt
trailsource verify [--json] <journal>...         verify journals
trailsource report <journal> [--html <file>]     readable report, text, HTML or --json
trailsource config-version --config <file>       the config_version every record carries
trailsource version                              the version every record carries (also --version)
```

## Topics

```
trailsource/<site>/<line>/<device>/values      source.value.observed
trailsource/<site>/<line>/<device>/inventory   source.inventory.changed
trailsource/<site>/<line>/<device>/status      source.connection.changed
trailsource/<site>/<line>/<device>/health      retained state, with Last Will
trailsource/<site>/<line>/<device>/nodes/<p>   optional per-node copy of values
```

Retain is used for health only. Records are events and are never retained.

## Configuration

One YAML file per source (`configs/opcua-extruder.yaml` is the commented
example), `${VAR}` placeholders for secrets, and a mapping file for
semantic roles, units and scaling (`configs/mapping/extruder.yaml`).
`trailsource config-version` prints the hash that every record of that
adapter carries.

A placeholder is replaced inside the parsed value, so a secret with quotes,
backslashes or `#` arrives as it is; every unset variable is named when the
command starts, also when the file does not load. `security_policy`,
`security_mode` and `auth` are compared exactly with the names OPC UA uses
(`SignAndEncrypt`, not `signandencrypt`): any other value, a secured mode
with policy `None`, a policy other than `None` with mode `None`, or an
`mqtt.qos` outside 0 to 2 stops the command before it connects, with the
accepted values in the message.

## Preview adapters

`adapters/modbus` (Modbus TCP) and `adapters/ethernetip` (EtherNet/IP
through a simulator shim, no CIP stack) are Python adapters that publish
the same record format from a configured point or tag list. They are a
preview: not part of the 0.1 gate, not covered by the scenarios or the
interoperability runs, and without reason codes, `last_event` and
`last_seen`. They stay in the repository and in the container demo stack.

## Repository layout

```
cmd/trailsource        CLI
internal/opcua         OPC UA adapter: session, batched browse, values, endpoints
internal/inventory     address-space items, fingerprint, snapshot, diff
internal/evidence      Trail Evidence Record v1 (JCS, seal, verify)
internal/chain         persistent per-stream sequence and chain position
internal/status        reason codes and the last_event/last_seen state model
internal/report        journal report (text, HTML, JSON)
internal/trust         OPC UA trust list: server certificate checks, rejected copies
internal/mapping       semantic role mapping file and skeleton generator
internal/certgen       client certificate generation
internal/config        YAML config and config_version
internal/journal       JSON Lines append
internal/mqttpub       MQTT publisher with retained health and Last Will
sim/                   simulators: extrusion line (OPC UA); energy meter, robot cell (preview)
adapters/              Python evidence library and the preview adapters
configs/               example, scenario and interop configurations, mapping
scripts/               scenario runner, tamper helper, TCP relay for reconnect tests
docs/                  see below
testdata/              canonicalisation vectors, report fixture
```

## Documentation

- `docs/SCENARIOS.md`: the eight scenarios, locally and in the container stack.
- `docs/CONNECT_YOUR_SERVER.md`: from endpoint to verified journal on your server.
- `docs/STATUS.md`: reason codes and the state of a source.
- `docs/INTEROP.md`: runs against servers of other implementations, what worked and what did not.
- `docs/ARCHITECTURE.md`: components, data flow, state files.
- `docs/RECORD_MAPPING.md`: OPC UA fields to record fields.
- `docs/CLEAN_ROOM.md`: where the code comes from.

## Feedback and support

Tried it? An
[evaluation report](https://github.com/RainerGewalt/trailsource/issues/new?template=evaluation-report.yml)
helps more than anything else: what you ran, whether it worked, and what got
in the way. A first run that failed is as useful as one that worked. Bugs can
also go into a plain issue. Vulnerabilities go to [SECURITY.md](SECURITY.md),
not to a public issue.

Support is best effort: issues are read and answered, but there is no
guaranteed response time, no support contract, no SLA and no paid support.

## Licence

Apache License 2.0. Copyright 2026 Florian Przybylak.
