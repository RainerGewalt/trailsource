# Record mapping

TrailSource emits Trail Evidence Records v1. This document maps protocol
fields to record fields. The record format itself is specified outside this
repository; the parts that matter for a reader of a TrailSource journal are
repeated here.

## Record envelope

Every record is one JSON object (one line in a journal file):

| Field | Content in TrailSource |
|---|---|
| `schema` | `trail.evidence/1` |
| `producer` | `{kind: "source-bridge", id: <producer.id>, version: <build version>}` |
| `stream_id` | the source id; one hash chain per source |
| `seq` | persistent, strictly increasing by 1; survives restarts. Written as a canonical decimal string (`"0"`, `"1"`, ... no sign, no leading zeros, uint64 range) so that no JSON implementation rounds it. Journals written before this rule carry a JSON integer; `trailsource verify` accepts them with the notice `legacy_integer_seq` |
| `prev_hash` | `chain_hash` of the previous record; genesis is `sha256:` + 64 zeros |
| `chain_restart`, `anchor_hash` | present on the first record after a process start; `anchor_hash` is the last persisted `chain_hash` (or genesis) and equals `prev_hash` |
| `event_type` | `source.value.observed`, `source.inventory.changed`, `source.connection.changed`, `source.bridge.restarted`, `source.subscription.changed`, `source.data.gap` |
| `time.recorded_at` | moment of sealing, RFC 3339 UTC, milliseconds |
| `time.occurred_at` | OPC UA SourceTimestamp (microseconds) when present; absent for Modbus and CIP |
| `time.read_at` | when the adapter received the value |
| `time.source` | `system` (the adapter's clock; NTP status is not asserted) |
| `actor` | `{auth: "self-declared", id: <producer.id>, roles: ["collector"]}`. The adapter speaks for itself; a broker that authenticates the client can replace this downstream |
| `policy` | value records: `{kind: "addressspace", id: "<source_id>/addressspace", version: <snapshot generation>, hash: <inventory fingerprint>}`. Inventory and connection records: `{kind: "config", id: "config:<file>", version: <revision>, hash: <config_version>}` |
| `payload` | protocol-specific, see below; hashed into `content_hash` |
| `content_hash` | `sha256:` + hex over JCS(payload) |
| `chain_hash` | `sha256:` + hex over JCS of the core members |
| `context` | informational, not hashed: site, line, device, protocol, endpoint, `config_version`, mapping file name/version/hash, and `host`, the operating-system host name of the machine the adapter runs on (it travels in every record and MQTT message) |

Start, inventory and connection records, and values of bad or uncertain
quality, carry `payload.reason_code` from the trail-evidence catalog; the
codes TrailSource uses are listed in `docs/STATUS.md`. Event types are not
reason codes.

Hashes use SHA-256 over RFC 8785 (JCS) bytes. The Go side uses
`github.com/gowebpki/jcs`, the Python side a stdlib port of the same rules;
both reproduce `testdata/vectors.json` byte for byte.

### Numbers

RFC 8785 inherits ES6 number semantics: every JSON number is an IEEE-754
double and is rendered like `Number.prototype.toString` (`1.0` becomes `1`,
`1e21` becomes `1e+21`). Two consequences for producers:

- Integers outside +/-2^53 would be rounded by canonicalisation
  (`9007199254740993` hashes as `9007199254740992`). TrailSource therefore
  encodes OPC UA `Int64` and `UInt64` values as decimal strings. `SByte` to
  `UInt32` stay JSON integers.
- Floating point values whose exact decimal rendering matters travel as
  strings. This applies to `engineering_value` (scaled integers with a
  configured number of decimals) and to anything derived with exact decimal
  arithmetic. Raw `Float` and `Double` readings are JSON numbers: `Double` as
  read; `Float` widened through its shortest 32-bit round-trip decimal, so a
  `Float` 0.1 hashes as `0.1`, not as `0.10000000149011612`. The Modbus
  `float32` and CIP `REAL` adapters widen through 7 significant digits in
  the same spirit. NaN and infinities become `null`.

`value_type` always names the native type so the original representation can
be restored. Consumers comparing values must not assume more precision than
the native type offers.

## OPC UA: `source.value.observed`

| OPC UA | Payload field | Notes |
|---|---|---|
| NodeId (string form) | `native_node_id` | e.g. `ns=2;s=Plant.Line01.Extruder01.MeltPressureBar` |
| NamespaceArray[ns] | `namespace_uri` | resolved at browse time |
| BrowseName chain below root | `browse_path` | dot-joined, namespace prefixes stripped |
| BrowseName | `browse_name` | |
| derived from source id + browse path | `entity_key` | the binding of the variable, see "Bindings and fingerprint" below |
| mapping file rule | `semantic_role`, `semantic_role_source` | `mapping` when a rule matched, `derived` (snake_case of the BrowseName) otherwise |
| DataType attribute | `data_type` | builtin types as short names (`float64`, `int16`, ...), others as NodeId |
| Value | `value`, `value_type` | see "Value encoding" below |
| mapping `scale_decimals` | `scale_decimals`, `engineering_value` | for PLC-style scaled integers: raw `2135` with 1 decimal gives `"213.5"` |
| mapping `unit` | `unit` | UN/CEFACT Rec. 20 code where available |
| StatusCode | `status_code` (hex), `status_name`, `quality` | `quality` is `good`, `uncertain` or `bad` from the top bits |
| SourceTimestamp | `source_timestamp` and `time.occurred_at` | `null` when the server sent none |
| ServerTimestamp | `server_timestamp` | `null` when the server sent none |
| receive time | `time.read_at` | |
| inventory fingerprint | `inventory_hash`, `inventory_generation` | same values as `policy.hash` / `policy.version` |
| AccessLevel, UserAccessLevel | `access.access_level`, `access.user_access_level`, `access.writable`, `access.user_writable` | what the server allows in general and what it allowed this session |
| mapping rules with `context: true` | `context_values` | latest values of recipe, order, batch, machine state repeated in every record |
| | `publish_reason` | `subscription` |
| `quality` bad or uncertain | `reason_code` | `source.quality_bad` or `source.quality_uncertain`; absent for good values |

### Value encoding

| OPC UA type | `value` | `value_type` |
|---|---|---|
| Boolean, SByte to UInt32 | JSON boolean or integer | `bool`, `int8` ... `uint32` |
| Int64, UInt64 | decimal string (see Numbers) | `int64`, `uint64` |
| Float, Double | JSON number, NaN and infinities as `null` | `float32`, `float64` |
| String, XmlElement | string | `string`, `xmlelement` |
| DateTime | RFC 3339 UTC string | `datetime` |
| ByteString | base64 | `bytestring` |
| Guid | `72962B91-FA75-...` | `guid` |
| NodeId, ExpandedNodeId | string form; ExpandedNodeId with `nsu=` and `svr=` when present | `nodeid`, `expandednodeid` |
| StatusCode | `0x` + 8 hex digits | `statuscode` |
| QualifiedName | `name`, or `ns:name` when the namespace index is not 0 | `qualifiedname` |
| LocalizedText | the text (locale dropped) | `localizedtext` |
| Variant (BaseDataType) | the inner value | the inner type, `variant<...>` inside arrays |
| DataValue | `{value, value_type, status_code, source_timestamp, server_timestamp}` | `datavalue` |
| ExtensionObject | `{type_id, body}` with the decoded structure walked field by field under these same rules, or `{type_id, body_base64}` when the stack cannot decode it. `type_id` is the encoding NodeId as transmitted. | `extensionobject` |
| Enumeration | the integer; names are not resolved | `int32` (`data_type` names the enumeration's NodeId) |
| Arrays, matrices | JSON arrays, nested for matrices | `array<...>` |

`data_type` uses short names for all builtin types (`guid`,
`structure`, `variant`, `integer`, ...) and the NodeId for every other
type.

## OPC UA: `source.inventory.changed`

Emitted on the first browse of a source (no persisted snapshot,
`change_kind: "initial"`), whenever the fingerprint differs from the
persisted snapshot (`change_kind: "changed"`), and once after an upgrade
that changed the fingerprint definition (`change_kind: "rebaseline"`,
`reason_code: source.inventory_initial`: the old and new hashes are not
comparable; the diff still lists what changed by node).

| Payload field | Content |
|---|---|
| `reason_code` | `source.inventory_initial`, `source.node_removed`, `source.node_changed` or `source.node_added` (the first that applies; see `docs/STATUS.md`) |
| `fingerprint`, `fingerprint_version`, `previous_fingerprint`, `generation` | see "Bindings and fingerprint"; `fingerprint_version` is 2; generation increments per change |
| `truncated`, `browse_limits` | `truncated` is true when `max_nodes` stopped the browse: the inventory is the first `max_nodes` variables in depth-first order, not the whole address space |
| `node_count`, `nodes` | the full list of Variable nodes with NodeId, namespace URI, browse path, `normalized_path`, `entity_key`, node class, data type, access levels |
| `diff.added`, `diff.removed`, `diff.changed` | keyed by the NodeId in namespace-URI form, so a renumbered namespace is not a change; `changed` lists field, old and new value for browse name, node class, data type, browse path (or `normalized_path` when only a namespace on the way changed) and access levels, and names the NodeId as the server uses it now |
| `namespaces` | the server's NamespaceArray at browse time |
| `session` | `auth`, `security_policy`, `security_mode`, `server_uri` and, for secured sessions, `server_certificate_thumbprint` (SHA-1) of the session that saw this address space |
| `endpoint`, `browse_roots` | |

### Bindings and fingerprint

Two properties are kept apart.

**Binding stability.** `entity_key` is the identity of a variable for
everyone downstream. It is `<source_id>/<browse path>`, lowercased, every
run of characters other than `a-z0-9` collapsed to `-`. The browse path is
the chain of BrowseNames from the browse root down to the variable. It does
not depend on the order in which the server returns references: the walk
sorts the children of every node by BrowseName (qualified with its
namespace URI) and then by NodeId (in URI form) before descending. So the
path a node with several parents keeps, and the set of variables a
`max_nodes`-truncated browse contains, are the same however the server
orders its references, and the same across restarts of the adapter or the
server. NodeIds and namespace indexes are not part of the key. When two
variables would get the same key (sibling BrowseNames that differ only in
namespace, or only in characters the key drops), every variable of that
group gets `~` plus eight hex characters of SHA-256 over its NodeId in URI
form, so no key is shared and the suffix does not depend on which one was
found first. The key changes when the path changes: a rename or a move is a
new binding, and the inventory record says which old path became which new
one.

**Inventory fingerprint.** `fingerprint` must change when the address space
changes in a way that matters, and only then. It is `sha256` over the
sorted lines

```
<normalized_path>|<NodeId in URI form>|<NodeClass>|<DataType>
```

one per variable, each terminated by `\n`. The parts:

- `normalized_path`: the browse root's NodeId in URI form, then one
  `/{<namespace URI>}<BrowseName>` segment per level below it, for example
  `nsu=urn:trailsource:sim:opcua;s=Plant/{http://opcfoundation.org/UA/}Line01/.../{http://opcfoundation.org/UA/}MeltPressureBar`.
- NodeId in URI form: `ns=3;s=X` becomes `nsu=<URI of namespace 3>;s=X`;
  namespace 0 stays `i=2258`.
- NodeClass: `NodeClassVariable` for every inventory entry today.
- DataType: the short name for builtin types (`float64`, `guid`, ...), the
  type's NodeId in URI form otherwise.

Consequences, each covered by a test in `internal/opcua/browse_test.go`:

| Server-side change | Fingerprint | Diff | `entity_key` |
|---|---|---|---|
| References returned in another order | same | none | same |
| Namespace registered under another index, same URI | same | none | same (native NodeIds in value records change) |
| Node renamed, NodeIds reused (the umati job case in `docs/INTEROP.md`) | changes | `browse_path` changed for every variable below | new keys for those variables |
| Variable moved to another parent | changes | `browse_path` changed for that variable | new key |
| Variable added or removed | changes | added or removed | new key / key no longer used |
| Description or access level changed | same | access levels in `diff.changed` when another change triggers a record | same |

Descriptions and access levels stay outside the fingerprint so that
cosmetic edits do not create a new generation. The scenario
`make scenario-server-restart` checks the first two rows and the added
variables end to end against the simulator.

## Snapshot files (`browse --snapshot-out`, `diff`)

`trailsource browse --snapshot-out <file>`, with a server address or
`--config`, writes one browse of a live server to a JSON file; `trailsource
diff <old> <new>` compares two such files offline, without a broker
([COMPARE_INTERFACES.md](COMPARE_INTERFACES.md) is the guide). The file is a public interface,
versioned by `snapshot_version`. It is not a record and does not change
records, state files or the fingerprint: `run` neither reads nor writes it.

```json
{
  "snapshot_version": 1,
  "source_id": "plant-a-ext-01-extruder-01-opcua",
  "endpoint": "opc.tcp://opcua-sim:4840/trailsource",
  "browse_roots": ["nsu=urn:trailsource:sim:opcua;s=Plant"],
  "fingerprint_version": 2,
  "taken_at": "2026-12-19T17:54:27.512Z",
  "fingerprint": "sha256:f276db9d...",
  "truncated": false,
  "depth_limited": false,
  "browse_limits": {"max_depth": 8, "max_nodes": 5000},
  "session": {"auth": "anonymous", "security_policy": "None", "security_mode": "None"},
  "skipped": [],
  "items": [
    {"node_id": "ns=2;s=Plant.Line01.Extruder01.MeltTempC", "browse_path": "...", "...": "...",
     "value_rank": -1, "array_dimensions": []}
  ]
}
```

| Member | Meaning |
|---|---|
| `snapshot_version` | `1`. A reader refuses other versions. Members may be added within version 1; readers ignore members they do not know. |
| `source_id`, `endpoint`, `browse_roots`, `fingerprint_version`, `taken_at`, `fingerprint` | As in the state file of `run`, but `endpoint` without a user name or password; `fingerprint` is computed exactly as for inventory records, so a snapshot and an inventory record of the same server carry the same value. |
| `truncated` | The browse stopped at `max_nodes`; the file does not hold the whole address space below the roots. |
| `depth_limited` | The browse entered a node at `max_depth`, whose children it does not ask for; deeper nodes may be missing. Set as soon as that depth was reached, also when nothing lies below. A missing member means "not known". |
| `browse_limits` | `max_depth` and `max_nodes` of the browse. |
| `session` | How the session was secured: auth kind, policy, mode. Never a user name, password, certificate, key or path, and nothing about the machine that ran the browse. |
| `skipped` | Sorted browse paths of nodes this browse could not fully see: variables the session was not allowed to read, or some of whose attributes it was not allowed to read (`BadUserAccessDenied`, `BadNotReadable`, `BadSecurityModeInsufficient`; such a variable is still in `items`, as `run` records it), variables whose read or whose data type failed with another error, and nodes whose references could not be browsed, whatever the reason, so their subtree is missing. A browse root is listed by its NodeId in URI form. Nodes that disappeared during the browse are not listed. |
| `items` | The inventory items (as in `payload.nodes`), each with `value_rank` (`-1` scalar, `0` one or more dimensions, `n` exactly n dimensions) and `array_dimensions`. A missing member means "not read"; `0`, `-1` and `[]` are values and are always written. `access_unread` lists the access members the server did not return; they hold `0`, which says nothing about the rights. `shape_unread` lists the array members the server failed to return or returned with an implausible value; an `array_dimensions` that is missing and not listed there is an attribute the server does not have. |

A state file of `run` (`state/<source_id>.inventory.json`) is accepted as
input as well. It has no array form, so `value_rank` and `array_dimensions`
are not compared against it; it lists no skipped nodes and records neither
its `max_depth` nor whether its browse was truncated (a truncated `run` only
logs it), so check the configuration and the adapter log before comparing
one.

Browse roots are compared as configured. Configure them with the namespace
URI (`nsu=...;s=Plant`), not the index (`ns=2;s=Plant`): an index-form
root names another node after the server renumbers its namespaces, and the
same root written in both forms counts as different roots. Roots that differ
in the namespace URI only (the same identifiers in the same order, one new URI
for each old one) are compared as the same place and named in a note, unless
one of the files uses the URI of the other one as well or neither holds a
variable.

**Comparison.** Variables are paired in this order:

1. the same NodeId in URI form and the same path (`browse_path`, or
   `normalized_path`);
2. the same path, `normalized_path` before `browse_path`, if exactly one
   variable has it in each file (`id_changed`);
3. the same NodeId, if neither of its two paths found a partner in (2): the
   variable was renamed or moved. In a namespace in which (2) replaced a
   numeric NodeId, or in which a NodeId names another path than before, this
   proves nothing and the two are `unresolved` (`same_node_id`).

Variables that share one path and have no partner after (2) on either side
are `unresolved` (`same_path`). So another order is no change, another
namespace index changes no variable, and the fields of a variable are
compared with those of the variable at the same path. A pair is a statement
about names, not about the sensor or signal behind them.

For numeric NodeIds below the Server object in the namespace
`http://opcfoundation.org/UA/Diagnostics` neither (2) gives an `id_changed` nor
a NodeId with another path an `id_reused`, and (3) does not apply once (2)
replaced one: the OPC UA .NET
Standard stack creates variables of the server's administration there and may
number them anew at every start. The other fields of such a pair are compared,
`added` and `removed` are listed, and a note counts the pairs. Both sides must
be such variables; several with one path stay `unresolved` (`same_path`).

Every change has a kind (an access level that lost both rights has two), and
`--fail-on` (default all but `access`; an empty list is a usage error) names
the kinds that make `diff` exit 1:

| Kind | Reported when |
|---|---|
| `added` / `removed` | the variable has no partner in the other file and is not `unresolved` |
| `id_changed` | a pair has another NodeId in URI form |
| `id_reused` | a NodeId names another path than before and (3) does not pair them |
| `unresolved` | see above |
| `ns_index` | a namespace URI that variables of both files use has another index; counted per namespace, not per variable |
| `changed` | `browse_name`, `browse_path`, `normalized_path`, `node_class` or `data_type` of a pair differ |
| `shape` | `value_rank` or `array_dimensions` differ (both files must have read them, see Undecided) |
| `read_lost` | `access_level` or `user_access_level` held CurrentRead (bit 0) and no longer does |
| `write_lost` | `access_level` or `user_access_level` held CurrentWrite (bit 1) and no longer does |
| `access` | any other difference of `access_level` or `user_access_level`; `--fail-on access` includes `read_lost` and `write_lost` |
| `description` | the description differs; listed, never fails |

`run` still compares by NodeId alone: its records and `payload.diff` are
unchanged.

`--json` prints both fingerprints, `diff`, `reason_code` (the inventory reason
codes, removed before changed before added; `source.node_changed` also for a
diff of access levels or descriptions only, for which `run` writes no record
because the fingerprint is the same; none when only a namespace index
differs), `namespaces` (`added`/`removed`: URIs
used by the items of only one file; `renumbered`: URIs used by both under
another index, each with `uri`, `old_index` and `new_index`; these are the
kind `ns_index`), `counts` (variables by kind, for `id_reused` NodeIds, for
`unresolved` entries and for `ns_index` namespaces; every kind is listed),
`fail_on`, `failed`,
`undecided`, `problems` and `notes`. The members of `diff` are lists, sorted
by path: `added` and `removed` hold items; `changed` holds one entry per field
as in `payload.diff.changed`, with `node_id_uri`, `browse_path` and `kinds`;
`id_changed` holds `browse_path`, `old_node_id`, `new_node_id` and both with
`_uri`; `id_reused` holds `node_id` as the new file has it, `node_id_uri`,
`old_browse_path` and `new_browse_path`, sorted by NodeId; `unresolved` holds
`reason`, `old` and `new`, the latter two lists of `node_id`, `node_id_uri`
and `browse_path`. The fingerprints do not cover access levels, array forms
and descriptions, so they can be equal although `diff` lists changes.

**Comparability.** `diff` exits 2 and names the cause when the files
cannot be compared: another `snapshot_version` or `fingerprint_version`,
other browse roots (except for the namespace URI, see above), or the same ones in another order when a node lies below
more than one of them, a truncated file, another `max_depth` when at least one
browse reached its limit (`browse_depth`), different `skipped` lists, a
`fingerprint` that does not match the file's items, or a node listed twice.
The fingerprint check is a consistency check over the fingerprinted fields
(path, NodeId, node class, data type), not tamper protection: edits to
other members pass it, and anyone who can edit the file can recompute it.
Keep baselines under version control. Equal `skipped` lists are comparable and
are named in a note, and so are a reached `max_depth` and two sessions with
another kind of login or security. `--allow-incomplete` lifts only
`truncated`, `browse_depth`, different `skipped` lists and the causes
below; the lifted causes stay in the notes.

**Undecided.** `access_level` is a statement about the server,
`user_access_level` one about the user of the session, whose name no file
records. While `read_lost` or `write_lost` is in `--fail-on`, `diff` therefore
leaves it open whether a user lost that right when

- the sessions used another kind of login and the old one had the right for a
  variable of both files, or only the session lost the right and the two
  sessions are not both anonymous (`user_context`);
- the server did not return an access level that may have held the right
  (`access_unread`).

With `access` in `--fail-on` the same holds for every right: any unread level,
and any change that only the session's level shows, leave `access` open. While
`shape` is in `--fail-on`, these leave `shape` open (`shape_unread`): a missing
`value_rank`; a failed read of `array_dimensions`, unless the variable is a
single value in both files; a size that only one of the files states.
`ArrayDimensions` is an optional attribute: a server that does not have it
gives no reason to doubt. A state file of `run` has no array form at all
and says so in a note instead.

An `unresolved` pair may hide any of the other kinds. While `unresolved` is not
in `--fail-on`, every kind that is there stays open (`unresolved`).

The files are still compared (`comparable` is true): `problems` names the
cause and `undecided` the kinds. A change that is certain makes the exit code
1, a lost `access_level` among them; without one it is 2. Usage
errors and unreadable files are exit 2 too; `verify` exits 1 for those.

**Server diagnostics.** Everything below `Server.ServerDiagnostics` is in
the file and in the fingerprint, but `diff` leaves it out, in `items` and in
`skipped`. A server adds an object per connected client there, with a name
and NodeIds of its own choosing, and the browse is such a client: two
snapshots of an unchanged server would differ. When only these nodes differ,
the fingerprints differ, `diff` reports no change and a note says why.

**What is a breaking change?** `diff` reports differences and makes no
judgement. Typical effects on consumers:

| Difference | Usual effect |
|---|---|
| `removed` | a consumer bound to the node gets no more values |
| `id_changed` | bindings by NodeId get an error (`BadNodeIdUnknown`); bindings by path survive |
| `id_reused` | bindings by NodeId get the value of another variable, without an error |
| `changed` `data_type` | typed consumers fail to decode or convert silently |
| `shape`, scalar to array (`value_rank` -1 to 1) | typed consumers expect one value and get a list |
| `changed` `browse_path` (rename or move) | bindings by path or name break; bindings by NodeId may survive |
| `read_lost` | a reader gets an error (`BadNotReadable`, `BadUserAccessDenied`) instead of a value; so does a subscription |
| `write_lost` | a writer fails; readers are unaffected |
| `ns_index` | a client that stored `ns=<index>` reaches other nodes or none; bindings by URI survive |
| `added` | usually harmless; a new value nobody records yet |
| `description` | none for machines |

## OPC UA: `source.bridge.restarted`

The first record of every process start, with `chain_restart` and
`anchor_hash`. Payload: `reason_code` (`common.restart`, or
`common.state_lost` when the chain state is missing although the journal
or the inventory snapshot already holds records), `chain_state`
(`resumed`, `new` or `lost`), `producer_version`, `config_version`,
`mapping_hash`, `endpoint`. Policy is the configuration, as on connection
records.

## OPC UA: `source.subscription.changed` and `source.data.gap`

`source.subscription.changed`: `{state: "stalled", reason_code:
"source.subscription_stalled", subscription_id, last_publish_at,
detected_at, keepalive_window_ms, revised_publishing_interval_ms,
revised_max_keepalive_count}`, once per stall.

`source.data.gap`: `{reason_code: "common.gap", from, to, duration_ms,
cause: "source.subscription_stalled", subscription_id}`, written when data
flows again; `from` is the last publish response before the stall, `to`
the first after it. Both on the `status` topic, policy as on connection
records. `trailsource report` lists the interval as a gap of kind
`subscription`.

## OPC UA: `source.connection.changed`

`{state: "connected" | "disconnected", reason_code, endpoint, session, reason?}`
on the `status` topic, plus `down_ms` on a restored session. `reason_code`
is `source.connection_established`, `source.connection_restored`,
`source.connection_lost`, `source.connection_failed` or
`source.connection_closed`; `reason` carries the error text for `lost` and
`failed`. A stop ends recording after the record in progress: when the
server had delivered values by then that were not recorded, the
`source.connection_closed` record carries `unrecorded: {from, values}`,
the number of those values and the time the oldest of them reached the
adapter; without the field every delivered value was recorded. Together with `chain_restart` this makes gaps in
the value stream explainable; `trailsource report` pairs them into gaps
with begin, end and duration.

## Modbus TCP: `source.value.observed` (preview)

| Modbus | Payload field | Notes |
|---|---|---|
| table + 0-based address | `native_node_id` | `hr:4` (holding) or `ir:0` (input) |
| | `table`, `address`, `register_count`, `raw_registers` | raw 16-bit words as read |
| configured type | `data_type`, `word_order` | `uint16`, `int16`, `bool`, `uint32`, `int32`, `float32`; word order per device |
| decoded value | `value`, `value_type` | `float32` as JSON number widened through 7 significant digits; integers native |
| configured `scale` | `scale`, `engineering_value` | exact decimal arithmetic |
| exception response | `status`, `quality` | `exception:<code>` and `bad`; the record is still emitted |
| | `source_timestamp`, `server_timestamp` | always `null`; Modbus has none, and that absence is information |
| point list hash | `inventory_hash` | `policy{kind: "addressspace"}` is the hash of the configured point list |

## EtherNet/IP (shim driver): `source.value.observed` (preview)

| CIP | Payload field | Notes |
|---|---|---|
| symbolic tag path | `native_node_id`, `name` | e.g. `Program:Robot.Mode` |
| configured CIP type | `cip_type` | `BOOL`, `DINT`, `REAL`, `STRING` |
| value | `value`, `value_type` | `REAL` as JSON number widened through 7 significant digits; `DINT`/`BOOL`/`STRING` native |
| | `source_timestamp`, `server_timestamp` | always `null` |
| | `driver` | `http-shim` in v0.1 |

## Alarm words

The extrusion simulator exposes alarms as 32-bit words
(`Alarms.AlarmWord1`). TrailSource transports the word as an integer; it
does not decode bits in v0.1. Decoding needs a versioned code table per
controller generation and belongs in a transform stage, not in the adapter.

## Verification

`trailsource verify <journal>` checks, per stream and in `seq` order:
schema, recomputed `content_hash`, recomputed `chain_hash` (over the core
with the recomputed `content_hash`), linkage of `prev_hash` (or
`anchor_hash` on restart) and `seq` continuity. Findings use the classes of
the specification: `hash_mismatch`, `chain_break`, `seq_gap` and
`schema_invalid` are errors, `restart` is a notice. `legacy_integer_seq` is the
notice for journals that still write `seq` as a JSON integer (accepted
during 0.x); TrailSource reports it once per stream with a count, the
reference verifier once per record. A non-canonical string such as `"01"`
is `schema_invalid`. A restart is a notice
when the previous segment is absent or the anchor matches its last
`chain_hash`; a restart whose anchor contradicts the previous segment in the
same journal is a `chain_break`. Any error sets a non-zero exit code. An
edited payload fails both hashes of its own line; a re-sealed edit breaks
the link of the following line (`docs/SCENARIOS.md`, tamper).
Journals written by TrailSource also verify with the `trail-evidence`
reference verifier, which applies the same rules.
