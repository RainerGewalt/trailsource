# Architecture

## Purpose

TrailSource sits between a machine's protocol endpoint and an MQTT broker.
It reads, never writes, and makes three things reviewable later: which
address space a value belonged to, what changed on the server, and under
which identity and configuration the adapter observed it.

```
Raw value first.
Context second.
Evidence always.
Projection elsewhere.
```

Projections (dashboards, databases, rules) are not part of this project.

## Components

```
OPC UA server ──> trailsource (Go)            ──┐
Modbus TCP unit ─> adapters/modbus (preview)   ──┼──> MQTT broker ──> consumers
CIP controller ──> adapters/ethernetip (preview)─┘       (Mosquitto, TrailMQ, ...)
         │                 │
         └── state/        └── journal/*.jsonl ──> trailsource verify, trailsource report
```

The 0.1 gate covers the OPC UA adapter only. The Python adapters are a
preview with the same record format and fewer guarantees (no reason codes,
no `last_event`/`last_seen`, not part of the scenarios or interop runs).

| Component | Responsibility |
|---|---|
| `internal/opcua` | session loop: connect, batched browse, reconcile snapshot, subscribe, re-browse; one-shot inspection and endpoint listing for the CLI |
| `internal/inventory` | address-space items, fingerprint, snapshot file, diff |
| `internal/mapping` | semantic role, unit, scaling and context flag per browse path |
| `internal/chain` | per-stream `seq` and last `chain_hash`, persisted atomically |
| `internal/evidence` | record types, JCS, sealing, verification with the specification's finding classes |
| `internal/status` | reason codes and the `last_event`/`last_seen` state model (`docs/STATUS.md`) |
| `internal/report` | journal report: generations, gaps, restarts, verification; text, HTML, JSON |
| `internal/certgen` | self-signed client certificate with the ApplicationURI as SAN |
| `internal/journal` | JSON Lines append |
| `internal/mqttpub` | Paho client, retained health with Last Will |
| `adapters/pylib` | the same evidence rules in Python plus the polling runtime of the preview adapters |
| `sim/` | simulators for the demo domain |

## OPC UA session state machine

```
connect ──> browse ──> reconcile ──> subscribe ──(rebrowse timer)──> browse ...
   │                                     │
   └──(error, backoff)<──────────────────┘
```

- `connect`: endpoint discovery, security policy and mode from config,
  anonymous or username token. For a secured endpoint the server
  certificate must pass the trust list in `pki_dir` (`internal/trust`:
  validity, ApplicationURI, direct trust or a chain to a trusted CA with
  current CRLs) and an optional pin; a refused certificate goes to
  `rejected/` and is recorded as `source.certificate_rejected`. The
  session identity, including the accepted server certificate thumbprint,
  is recorded in inventory and connection records. Every session opens
  with `source.connection.changed` (`established` or `restored`).
- `browse`: depth-first along HasComponent, Organizes and HasProperty from
  each configured root, collecting Variable nodes with NodeClass,
  BrowseName, Description, AccessLevel, UserAccessLevel and DataType. The
  children of all siblings are fetched in one Browse call and the
  attributes of all sibling variables in one Read call. An unreadable root,
  any transport or session error, or a client that is no longer connected
  afterwards discards the browse; it never yields a partial inventory.
  Nodes deleted between Browse and Read are skipped.
- `reconcile`: fingerprint the items, load the persisted snapshot, diff,
  emit `source.inventory.changed` when different, save the new snapshot with
  an incremented generation.
- `subscribe`: one subscription per session, monitored items in batches,
  both timestamps requested, sampling interval from `sampling_interval_ms`
  (default: the publishing interval). Each data change becomes a sealed
  record. The initial value of every monitored item arrives through the
  same path, so there is no separate initial read.
- `rebrowse`: after the configured interval, or at most 5 s after a
  monitored node reports `BadNodeIdUnknown`, the address space is browsed
  again in the background and reconciled while notifications keep being
  processed. Then the monitored items are adjusted: items of nodes that
  are gone are deleted, new nodes are added, the others keep their item and
  get the current path, `entity_key` and mapping. A changed address space
  therefore shows up within one interval even without a reconnect, and
  unchanged nodes are not sent again. (Up to this change each re-browse
  replaced the subscription; against the simulator a replacement
  subscription sometimes stayed silent for seconds, and every node's value
  was sent again.)
- `stall`: every subscription also monitors `ServerStatus.CurrentTime`
  (never recorded), so each publishing interval carries data; gopcua does
  not pass keep-alive responses on. No publish response within the
  revised MaxKeepAliveCount times the revised publishing interval, times
  1.5, means the publish cycle stalled although the session answers. The
  window is measured from the arrival of the last publish response, which
  is stamped when it reaches the adapter, and a response that still waits
  to be handled always counts as alive: time the adapter spends waiting
  for the MQTT broker is never a stall of the source. Then: a
  `source.subscription.changed` record (`source.subscription_stalled`), a
  new subscription created before the old one is deleted (so gopcua never
  pauses its publish loop), all monitored items re-added, and a
  `source.data.gap` record (`common.gap`) with the interval once data flows
  again.
- `loss`: the client state is polled once per second. The stack's own
  reconnect is switched off: a lost session ends with
  `source.connection_lost` and its reason, and the next session starts
  from `connect` after `session_backoff_s`. Failed attempts are recorded
  once per outage (`source.connection_failed`), not per retry. On shutdown
  the session ends with `source.connection_closed`. A stop (SIGTERM) is
  answered after the record in progress, not after the publish response
  in progress: a response can carry a value for every monitored node. The
  records staged so far are committed first ("Emit order"). Values the server had delivered and the
  adapter did not record are counted in that record (`unrecorded`,
  `docs/RECORD_MAPPING.md`).

## Emit order

The following order applies from 0.1.5 on. 0.1.3 and 0.1.4 synced the
journal and saved the chain state for every single record; versions
through 0.1.2 save chain state before appending and publish synchronously.

With journaling enabled, records are committed in groups (group commit,
"Decisions" below). The values of one publish response form a group; a
lifecycle record (start, connection, inventory, stall, gap) is a group of
its own. For a group: seal every record (assign `seq`, `prev_hash` and
hashes) and append its JSON line, then sync the journal once, then save
the chain state of the last record once, and only then enqueue the same
bytes for MQTT, in the order they were sealed. The state file is synced
before its temporary file is renamed. A response with more than 128 values
is committed every 128 values. A record that is sealed beside a response
(a re-browse writes its inventory record while values are staged) joins
the group and commits it: a group is at most 128 values and one such
record.

No record reaches MQTT before the journal sync that covers it has
returned. An append, short write, sync or state-save error latches
recording closed, cancels the adapter and returns an error; none of the
records of that group is published and no later record is sealed or
published in that process. The same holds for a record that cannot be
sealed in the middle of a group, and with journaling disabled. A failure, or a crash, can leave the journal
ahead of the saved state by up to the records of one group. Startup
reconciles that position as described below (`state_behind_journal`).

On a stop (SIGTERM) the adapter finishes the record in progress, commits
the records staged so far with one sync and one state save, and then
writes `source.connection_closed`, which names the values it left
unrecorded.

Group commit does not prove power-loss durability on every filesystem or
device: directory entries are not synced, and storage may not honour
flushes. One process must own a journal and state pair; concurrent writers
are unsupported. With journaling disabled, only chain state is saved, once
per group, and journal recovery is unavailable. The preview Python adapters
retain their previous behaviour.

## Broker outage

The source and the transport are kept apart: a broker that stops
answering or goes away is never recorded as a gap, a stall or a lost
connection of the OPC UA source (`make scenario-broker-outage`, docs/SCENARIOS.md).

- Source notifications retain their arrival timestamp as `read_at`. The
  adapter records them without waiting for MQTT acknowledgements.
- One MQTT worker serves a queue of 256 records and one coalesced latest
  health snapshot. Queue overflow drops the new transport record. Records
  dequeued while disconnected are dropped before being handed to Paho.
  A queued record may be sent if the broker returns before it is dequeued;
  there is no journal replay, durable outbox or application retry. Paho's
  protocol-level QoS retransmission can still deliver a timed-out attempt.
- The retained health message adds process-local counters:
  `mqtt_records_dropped` (no send attempt: overflow, disconnected or shutdown),
  `mqtt_records_unconfirmed` (send attempted, but error, timeout or shutdown
  before confirmation), and `mqtt_records_published` (Paho reports success).
  A success is not proof of consumer processing. It also includes
  `mqtt_queue_depth` and `mqtt_queue_capacity`. Counters reset on process
  start and health is not a durable evidence record. While the broker is
  unavailable, it cannot carry fresh health; counters become observable
  after reconnection, with the next health update.
- The worker waits at most 15 s for an acknowledgement. Shutdown cancels
  that wait, counts queued records as dropped and attempts a final health
  update. Paho's `Publish` call itself retains its 20 s write timeout;
  disconnect and the final health update are best effort.
- A slow or failed disk can still delay or stop local recording. The
  bounded OPC UA notification queues and server sampling/queue limits
  remain; this change does not promise complete source capture. The cost
  of the disk is two syncs per publish response, not per value. The
  retained health message carries `recording_lag_ms`: how long ago the
  publish response that is being recorded, or the oldest one that waits,
  reached the adapter; 0 when nothing waits. Above 10 s the adapter also
  logs it, at most once a minute.
- The adapter starts only with a reachable broker: `run` waits up to 25 s
  for the first MQTT connection and then ends with an error that names the
  broker. No record is sealed before; the journal file may already exist,
  empty.

## Decisions

### Group commit per publish response (0.1.5, 15 December 2026)

**Context.** From 0.1.3 on every record was synced on its own: append,
sync the journal, write and sync the chain state, rename it. Three disk
steps per value. On a 7200 rpm disk that other processes also write to
(ext4, 33 ms per sync when quiet, 150 to 770 ms under load) one record
took 0.135 s at the median. The bundled simulator delivers about 9.2
value changes per second from 28 nodes; the adapter recorded about 3 per
second. The journal fell behind from the first second of a run, by 6 to 9
s after 10 s and by up to 120 s after three minutes, in 0.1.4 (58187b7)
exactly as in the 0.1.5 candidate (f264660). `make scenario-broker-outage`
failed in 6 of 6 runs on that disk ("no value read after the broker
restart was journaled within 90 s") and passed in 3 of 3 runs with the
same code and the scenario directory on a memory filesystem; the broker
played no part. The same cost made a stop exceed 10 s (fixed separately:
a stop is answered after the record in progress). `read_at` stayed
correct throughout, because it is the arrival time; `recorded_at` showed
the delay; nothing else did.

**Decision.** Commit records in groups. The values of one publish
response are sealed and appended without a sync; then the journal is
synced once and the chain state saved once; then the records are handed
to MQTT. A lifecycle record is a group of one. A response with more than
128 values is committed every 128 values, so that one commit hands about
half of the MQTT queue (256) to the transport at once. A record sealed
beside a response, such as the inventory record of a re-browse, joins the
group and commits it, so a group is at most 128 values and one such
record. The cost of
the disk is then two syncs per publishing interval instead of three steps
per value, and no longer grows with the number of values.

**What stays guaranteed.** Nothing reaches MQTT before the sync that
covers it has returned. A failed write, sync or state save stops
recording and publishes nothing of the group. Sequence numbers and hashes
are assigned exactly as before; a journal written with group commit is
indistinguishable from one written record by record.

**What changes.** The crash window grows from one record to the records
of one group: after a crash or a failed commit, the journal can hold up
to one group of records (at most 128 values and one record sealed beside
them) that the saved chain state does not know. None of them was
published. The next start verifies the journal, takes its tail as the
anchor and records the disagreement in its start record
(`state_behind_journal`), as it already did for one record. The position
that health reports (`seq`, `chain_hash`) is the committed one.

**Power loss.** What was written and not yet synced when the power fails
is up to about one group at the end of the journal. Afterwards those
lines can be missing, the last one can be cut off in the middle, or the
filesystem can have left zero bytes in their place. Missing lines need
nothing. A cut-off line or zero bytes stop the start, which never changes
a journal: someone has to look. None of those lines was published,
because publishing waits for the sync. Cutting the journal back to its
last complete line that verifies therefore loses nothing that left the
adapter; the start then reconciles the rest. With one record per sync the
same could happen to one line.

**Stop.** A stop is answered between two records: the record in progress
is finished, the staged records are committed with one sync and one state
save, and `source.connection_closed` names the rest as `unrecorded`. The
wait is one record and one commit, not the response.

**Visibility.** `recording_lag_ms` in the health message and a log line
above 10 s (at most once a minute) show when the disk is still slower
than the source.

**Alternatives rejected.**
- *Keep the journal sync per record and stop syncing the chain state.*
  The journal tail already is the authority at a start. One sync per
  record is about 33 ms on the quiet disk, so 30 records per second at
  best and 1 to 7 per second under load: it would pass only while nothing
  else writes.
- *Run the scenarios on fast storage and document a storage requirement.*
  It moves the check off the disk that showed the defect and leaves the
  cost per value in the product.

**Open.** A response with far more values than the MQTT queue holds is
handed to the queue in bursts of 128; whether the worker drains a burst
before the next one depends on the broker. Records the queue does not
take are counted as dropped from transport and stay in the journal, as
before.

## Journal size and rotation

One journal file per source; TrailSource appends to it and never rotates
it. A value record is about 2.3 KB (2,336 bytes on average over 715 value
records of the broker-outage scenario on 11 November; an inventory record
with 28 nodes about 21 KB). A source with one value change per second
writes about 200 MB a day, the simulator with about ten changes per
second about 2 GB (computed, not measured over a day). `verify` and
`report` read the whole file into memory.

To rotate by hand:

1. Stop the adapter (SIGTERM). Its last record is
   `source.connection_closed`.
2. Move the journal file, for example to `journal/<source-id>.2026-11.jsonl`.
   Leave `state_dir` as it is: the chain position lives there.
3. Start the adapter. The new file begins with `source.bridge.restarted`
   (`common.restart`), anchored at the last `chain_hash` of the moved file.

Verified on its own, the new file reports that restart as a notice whose
previous segment is not in this journal; the files concatenated in order
(`cat old.jsonl new.jsonl | trailsource verify -`) verify as one chain
(run of 11 November against the simulator). If chain state is missing but
the active journal is valid and nonempty, startup recovers its position and
records `common.state_lost`. If only an inventory snapshot remains, startup
still anchors at genesis with that code.

## State files

```
state/<source_id>.chain.json       seq and chain_hash of the last sealed record
state/<source_id>.inventory.json   last browse snapshot with generation
journal/<source_id>.jsonl          every record, one per line
```

State and inventory use temporary files and rename; the journal is appended,
never replaced. Before writing, startup verifies the complete existing
journal and requires one stream in increasing sequence order. An empty or
moved journal supplies no new anchor, preserving the manual rotation workflow.
A partial last line, invalid chain, foreign stream, reordered records or a
conflicting hash at the same saved sequence stops startup without changing
existing journal bytes. Startup verification currently reads the full
journal into memory, like `verify` and `report`.

When a valid nonempty journal and saved state disagree, the next
`source.bridge.restarted` record anchors at the journal tail. Its hashed
payload contains `chain_state: recovered` and `recovery` with the observed
previous state, journal position and reason (`state_ahead_of_journal`,
`state_behind_journal`, or `state_missing`). When saved state is ahead, the
restart sequence advances beyond that saved sequence, while its anchor
points to the journal tail; possibly published sequence numbers are not
reused. The explicit restart permits this sequence jump. It uses `common.restart`, or
`common.state_lost` for missing state. Text and HTML reports show the recovery
detail. Matched positions keep the normal `resumed` restart, new streams
start at genesis with `new`.

The reconciled state is not saved until that restart record has been
appended and synced, so another interruption during startup cannot silently
erase the mismatch. Recovery never repairs or re-seals old journal lines.
An interrupted write and changed/truncated local files can look alike:
the notice reports the discrepancy, not a proven cause, recovered missing
data or proof of completeness.

## Identity and configuration

- `producer.id` identifies the adapter instance; `stream_id` identifies the
  source. One adapter process serves one source in v0.1.
- `config_version` is `sha256` over the canonical configuration with secret
  keys masked. It appears in `context` of every record and as the `config`
  policy of inventory and connection records.
- The mapping file has its own hash, carried in `context.mapping`.
- Health is a retained message on `<prefix>/health` with a Last Will so an
  unexpected disconnect leaves a retained `down` state.

## Demo domain

An extrusion line (`Plant/Line01/Extruder01`): barrel zone temperatures,
melt pressure, screw speed and torque, haul-off speed, piece counter, alarm
words, recipe, order and batch; a line energy meter over Modbus TCP; a
robot cell over EtherNet/IP. The simulators are generic and carry no
company, site or customer references.

## Out of scope for v0.1

Writes of any kind, CIP explicit messaging, record signatures, multiple
sources per process, configuration hot reload, event subscriptions
(Euromap cycle events, model change events), alarm word decoding,
resolution of enumeration names, certificate checks beyond the trust list
(host names in the certificate, key usage), automatic CRL download.
