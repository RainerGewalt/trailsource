# What changed in my OPC UA data source?

An OPC UA server that restarts after a firmware or project update can come
back with a different address space, and a client that simply reconnects
keeps no record of the difference. To answer the question later you need
three things written down at the time: a snapshot of the variables the
client saw, a comparison on every reconnect that ignores browse order and
namespace index, and the begin and end of every connection gap. Without
them, "nothing changed" and "two variables were added during a short
outage" look the same in the stored data.

Below is a run you can repeat in about half a minute. It needs no
hardware, no Docker and no account.

Every output on this page comes from one run on 30 November 2026 with
TrailSource 0.1.4 (tag `v0.1.4`) against the bundled simulator, on Linux
with Go 1.26.11, Mosquitto 1.6.9 and Python 3.11. The results hold for that
version and that setup. An earlier version of this page showed a run of
0.1.2 from 15 November; where the two runs differ, the page says so.

## Why a plain reconnect hides the change

- **A namespace index can change.** A server may give a namespace a
  different index after a restart; only the namespace URI is stable. The
  same variable can be `ns=2;s=Plant.Line01…` before the restart and
  `ns=3;s=Plant.Line01…` after it. A comparison of raw NodeIds reports that every node changed.
- **Browse order is not stable.** A server may return the same references
  in a different order. A comparison of browse results in sequence reports
  a change where there is none.
- **A new variable is silent.** A client that re-creates its old
  subscriptions gets its old values back. Nothing tells it that the server
  now offers two more variables, or that one changed its data type.

A useful comparison therefore works on the namespace URI and the path of
each variable, with its node class and data type, and treats a reorder or
a renumbered namespace as no change.

## Where TrailSource sits

TrailSource reads the server, seals every observation into a local
journal and publishes the same records over MQTT. The components, from
[ARCHITECTURE.md](ARCHITECTURE.md):

```
OPC UA server ──> trailsource (Go)            ──┐
Modbus TCP unit ─> adapters/modbus (preview)   ──┼──> MQTT broker ──> consumers
CIP controller ──> adapters/ethernetip (preview)─┘       (Mosquitto, TrailMQ, ...)
         │                 │
         └── state/        └── journal/*.jsonl ──> trailsource verify, trailsource report
```

This page uses only the OPC UA path. In the run below the OPC UA server is
the bundled simulator (`sim/opcua`), the MQTT broker is a Mosquitto that
the scenario starts on 127.0.0.1, and `state/` and `journal/` are under
`.demo/scenarios/server-restart/`. The Modbus TCP and EtherNet/IP adapters
are a preview outside the 0.1 gate.

TrailSource browses the address space when a session starts, which
includes every reconnect, and again every `rebrowse_interval_s` (default
30 s; sooner when a monitored node reports `BadNodeIdUnknown`). It compares
each browse with the snapshot saved after the previous one. In the run
below the change is found at the reconnect.

## Prerequisites

- Go 1.26.11 or newer; `make` builds `bin/trailsource` (an older `go` with
  the default `GOTOOLCHAIN=auto` downloads 1.26.11).
- `mosquitto` on `PATH`. Without it, start any MQTT broker on the
  scenario's port and set `SCENARIO_BROKER=external`.
- Python 3.9 or newer. `make sim-venv` installs the simulator's only
  requirement, asyncua 1.1.8, into `.demo/sim-venv`; that step downloads
  from PyPI once.
- Ports 18830 (MQTT) and 48400 (OPC UA) free on 127.0.0.1.

## The run

The scenario starts a simulated extruder with 28 variables, stops the
server after a few seconds and starts a changed one: references reversed,
the namespace moved from index 2 to 3, and a seventh barrel zone with two
new variables.

```sh
git clone --branch v0.1.4 https://github.com/RainerGewalt/trailsource && cd trailsource
make sim-venv                  # once: installs the simulator's asyncua into .demo/sim-venv
make scenario-server-restart
```

Both commands exited 0 in this run. The scenario's output:

```
== stopping the server
   seen: source.connection_lost

== starting a changed server: references reversed, namespace moved from index 2 to 3, a seventh barrel zone
   seen: source.connection_restored
   seen: source.node_added: only the new zone, nothing for the reorder or the new index

== bindings (scripts/check_bindings.py)
bindings: 30 entity_keys, 30 nodes, 28 read through more than one native NodeId (renumbered namespace)
last inventory change: {'added': 2, 'removed': 0, 'changed': 0}, reason_code source.node_added
```

## What the report says

The run ends with `trailsource report`, as text and as one self-contained
HTML file (`.demo/scenarios/server-restart/report.html`). The text report,
shortened to the parts this page discusses:

```
Report   trailsource 0.1.4, 2026-11-30T19:04:50.671Z
Verify   OK: 141 records in 1 stream(s), 0 error(s), 1 notice(s)
         All records in this journal pass hash verification, and every chain
         link holds from each stream's first record in this file onwards.

Stream plant-a-ext-01-extruder-01-opcua
  Producer  trailsource-opcua-extruder-01, version 0.1.4
  Records   141
    source.value.observed           134
    source.connection.changed         4
    source.inventory.changed          2
    source.bridge.restarted           1
  Values    30 nodes; quality good 134, uncertain 0, bad 0; without source timestamp 0

  Address space generations (2)
    gen 1   seq 2      2026-11-30T19:04:30.946Z  source.inventory_initial   28 nodes  sha256:f276db9dd6d9...
    gen 2   seq 69     2026-11-30T19:04:44.045Z  source.node_added          30 nodes  sha256:f7e48ebc0b07...
            added 2, removed 0, changed 0
            + Plant.Line01.Extruder01.BarrelZone07.TempActualC (float64)
            + Plant.Line01.Extruder01.BarrelZone07.TempSetpointC (float64)

  Gaps (1)
    connection 2026-11-30T19:04:35.976Z .. 2026-11-30T19:04:43.999Z  8.023s
               source.connection_lost opc connection state Closed
               last value before the gap: 2026-11-30T19:04:34.961Z
```

The HTML report of the same run:

![TrailSource HTML report of version 0.1.4. Verify OK: 141 records in 1 stream, 0 errors, 1 notice. Stream plant-a-ext-01-extruder-01-opcua with 134 value observations from 30 nodes, all of good quality. Address space generation 2 adds Plant.Line01.Extruder01.BarrelZone07.TempActualC and TempSetpointC. One connection gap of 8.023 seconds with the reason source.connection_lost and the last value before the gap.](screenshots/report-server-restart.png)

Three answers are in there:

- **What changed:** two variables were added. The reversed references and
  the new namespace index produced no entry, and the 28 existing variables
  kept their identity although each was now read through a different
  native NodeId.
- **Where data is missing:** one connection gap, 8.023 seconds in this
  run, with its reason and the time of the last value before it. The
  length differs from run to run, as the next section explains.
- **Which address space a value belongs to:** every value record carries
  the generation and fingerprint it was read against. In this run all 134
  do: 64 name generation 1, read before the restart, and 70 name
  generation 2, read after it.

### Why the gap differs from run to run

The scenario does not keep the server off for a fixed time. It stops the
simulator, waits until the journal holds `source.connection_lost`, waits
three more seconds and starts the changed simulator, which needs a few
seconds to build its address space before it accepts connections.
Meanwhile the adapter tries to reconnect every two seconds
(`session_backoff_s`, set from `SCENARIO_BACKOFF_S`, default 2), and the
first attempt that succeeds ends the gap.

The report measures the gap from the `source.connection_lost` record to
`source.connection_restored`. In this run the changed simulator was
listening 6.8 seconds after the loss record, and the adapter's next
attempt, 1.2 seconds later, connected: 8.023 seconds. The run of
15 November with 0.1.2 measured 6.02 seconds. The time between the last
value and the loss record (1.0 second in this run) is not part of the gap;
the report shows it as the last value before the gap.
`SCENARIO_GAP_S` does not change this scenario; it is used by the gap,
half-open and silent-subscription scenarios.

## Checking the journal with a second tool

The journal is a JSON Lines file in which every record carries the hash of
the one before it. `trailsource verify` checks it offline. The same file
verifies with the
[trail-evidence](https://github.com/RainerGewalt/trail-evidence) reference
verifier, a separate program that TrailSource does not import:

```sh
go install github.com/RainerGewalt/trail-evidence/go/cmd/trail-evidence@v0.2.3
trail-evidence verify .demo/scenarios/server-restart/journal/plant-a-ext-01-extruder-01-opcua.jsonl
```

```
VALID: 141 record(s) in 1 stream(s), hash chain intact, 1 restart(s)
  notice  restart           record #0 (line 1, stream "plant-a-ext-01-extruder-01-opcua", seq 0): chain restart at seq 0, anchor sha256:0000000000000000000000000000000000000000000000000000000000000000
```

The run of 30 November gave this result and exit code 0 with
trail-evidence v0.2.2 and with v0.2.3.

## Trust boundary

- **Read-only.** TrailSource never calls Write, Call, AddNodes,
  DeleteNodes or HistoryUpdate, and no setting makes it do so; the
  services it does call are listed in
  [Connect your server](CONNECT_YOUR_SERVER.md). On your own server, give
  it an account that can only read anyway.
- **Unsigned records, internal consistency only.** A verified journal is
  internally consistent: from each stream's first record in the file
  onwards, no record was edited, removed, inserted or reordered without
  re-sealing everything after it. The records are not signed. Whoever
  controls the file can rewrite and re-seal all of it. If a stream's first
  record in the file is a restart whose earlier segment is missing, records
  before it cannot be checked, and records cut off at the end of a stream,
  or a stream removed entirely, are not detectable without an anchor
  outside the file. The `context` fields of a record (site, line, device,
  host) are not covered by any hash.
- **The journal is the record, MQTT is transport.** With journaling on,
  as in the scenario, every record is appended to the journal before it
  is queued for MQTT. The queue is bounded and in memory, without replay;
  records dropped from it are counted in the retained health message and
  remain in the journal (README, "Known limits").
- **Lab settings.** The scenario connects without security
  (`security_policy: None`, anonymous). For a secured endpoint, see
  [Connect your server](CONNECT_YOUR_SERVER.md).

## What this does not show

- Nothing in a journal shows that the values the server delivered were
  true.
- TrailSource compares snapshots. A change that is made and undone
  between two browses leaves no record.
- The run uses a simulator with 30 variables. Servers with thousands of
  monitored items have not been tested.
- TrailSource reads OPC UA and nothing else, and it makes no statement
  about regulatory compliance.

## Cleanup

The scenario stops the broker, the simulator and the adapter it started
when it ends, also when it fails. Its files stay in
`.demo/scenarios/server-restart/` (journal, state, logs and `report.html`)
for inspection; the next run deletes and recreates that directory. To
remove everything the scenarios wrote, including the simulator's virtual
environment, delete `.demo/`, which is git-ignored. If you also ran the
container stack (`make demo`, docs/SCENARIOS.md), `make demo-down` stops
it.

## Troubleshooting

- `port 18830 is in use (set SCENARIO_MQTT_PORT)` or
  `port 48400 is in use (set SCENARIO_OPC_PORT)`: move the ports, for
  example `SCENARIO_MQTT_PORT=18930 SCENARIO_OPC_PORT=48430 make scenario-server-restart`.
- `sim-venv: no Python 3.9 or newer on PATH`: install one, or point
  `SIM_VENV_PYTHON` at it, for example
  `make sim-venv SIM_VENV_PYTHON=/usr/bin/python3.11`.
- `no Python with asyncua found`: run `make sim-venv`, or set `SIM_PYTHON`
  to an interpreter that can import asyncua.
- `mosquitto not found`: install Mosquitto, or run another MQTT broker on
  `SCENARIO_MQTT_PORT` and set `SCENARIO_BROKER=external`.
- `timed out after … waiting for …`: the logs of every process are in
  `.demo/scenarios/server-restart/logs/` (`adapter.log`, `sim.log`,
  `mosquitto.log`).

## When to use something else

- **Comparing two NodeSet files.** To diff two NodeSet2 XML files, for
  example two versions of an information model, without a running server,
  use a NodeSet diff such as CESMII.OpcUa.NodeSetDiff in the
  [CESMII NodeSet Utilities](https://github.com/cesmii/CESMII-NodeSet-Utilities).
  TrailSource does not read NodeSet files; it compares what it browses on
  a running server.
- **Being told the moment the model changes.** A server that emits OPC UA
  model change events (`GeneralModelChangeEventType`) tells a subscribed
  client about a change when it happens. TrailSource does not subscribe to
  model change events (docs/ARCHITECTURE.md, "Out of scope for v0.1"); it
  finds a change at the next connect, reconnect or re-browse, and records
  what it found.

## With your own server

[Connect your server](CONNECT_YOUR_SERVER.md) walks through endpoint,
security policy, trust list and browse roots. If the run above or your own
server gives a result you did not expect, an
[evaluation report](https://github.com/RainerGewalt/trailsource/issues/new/choose)
is the most useful thing you can send; it is public and voluntary.
