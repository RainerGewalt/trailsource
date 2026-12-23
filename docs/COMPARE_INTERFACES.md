# Compare two states of an OPC UA interface

Take a snapshot of a server's variables, take another one later, and see
what changed. `browse` reads from the server and changes nothing on it;
`diff` works on the two files alone, so it can run on a machine that never
sees the plant network.

## Example without a server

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

1 added, 1 removed, 1 changed, 2 shape, 1 read_lost, 2 write_lost
exit 1: added, changed, read_lost, removed, shape, write_lost
```

The two snapshots are made up, not taken from a plant. They are part of the
program, and as files in `examples/interface-diff`:
`trailsource diff before.json after.json` prints the same.

| Line | Meaning | Fails by default |
|---|---|---|
| `-` | the variable is gone | yes (`removed`) |
| `+` | the variable is new | yes (`added`) |
| `~ ... (changed)` | another data type, name, path or node class | yes |
| `~ ... (shape)` | single value to array or back, or another array size | yes |
| `~ ... (read_lost)` | the variable can no longer be read | yes |
| `~ ... (write_lost)` | the variable can no longer be written | yes |
| `~ ... (access)` | any other change of the access rights, also a new right to write | no, with a note for a new right to write |
| `~ ... (description)` | another description | never |
| `note` | what to know when reading the result, for example a namespace that moved to another index | never |

An access right is shown as the server's number and in letters: `rw` read
and write, `r-` read only, `-w` write only, `--` neither.

`--fail-on` names the kinds that make `diff` exit 1, for example
`--fail-on removed,changed,shape,read_lost,write_lost` when new variables are
fine. `access` includes `read_lost` and `write_lost`. The last line names the
exit code and what caused it. `--json` prints the same result for other
tools.

The server states two rights for every variable: `access_level` is what it
allows in general, `user_access_level` what it allowed this session. `diff`
reports both and treats them differently:

| What lost the right to read or to write | Result |
|---|---|
| the variable (`access_level`) | exit 1, whoever logged in |
| only the session, both snapshots anonymous | exit 1 |
| only the session, any login by user name | `undecided`, exit 2: a snapshot does not record the user name, so it may have been another user |

An `undecided` line never hides a change that is certain: a removed variable
still gives exit 1. If you know that both snapshots used the same user,
`--allow-incomplete` counts the loss.

### A namespace with another index

A server may number its namespaces anew after an update. `diff` matches
variables by the namespace URI, so this is no change and never fails. A
client that stored `ns=2;s=...` instead of the URI is affected all the same:
it reaches another node, or none. `diff` therefore names every namespace
whose index changed in a `note` line and in `--json` under
`namespaces.renumbered`, with `uri`, `old_index` and `new_index`.

| Exit code | Meaning |
|---|---|
| 0 | no change of the kinds in `--fail-on` |
| 1 | such a change |
| 2 | the files cannot be compared, no change was found but something is `undecided`, or a usage error; the message says why |

## Your own server

```sh
trailsource browse opc.tcp://192.0.2.10:4840 --snapshot-out before.json
trailsource browse opc.tcp://192.0.2.10:4840 --snapshot-out after.json
trailsource diff before.json after.json
```

Two snapshots taken right after each other should give `no change`. Try that
first: it shows that the server answers the same way twice.

`browse` also prints what it saw: the namespaces, the objects below the root
with the node ids that `--root` takes, and every variable with the rights of
this session (`rw`, `r-`, `-w`, `--`, or `??` when the server did not return
them):

```
namespace    0 http://opcfoundation.org/UA/ (434 variables)
namespace    2 urn:example:press-line-3 (3 variables)

objects below the root; --root <node id> browses one of them only:
       7 variables in Objects.Aliases                           i=23470
     427 variables in Objects.Server                            i=2253
       3 variables in Objects.Press                             nsu=urn:example:press-line-3;s=Press
```

| Option | Default | Use |
|---|---|---|
| `--root <node id>` | the Objects folder | compare one part, repeatable: `--root "nsu=urn:example:extruder;s=Plant"`. Write the namespace as URI, not as `ns=2`: the index can change. |
| `--max-depth <n>` | 16 | levels below the root |
| `--max-nodes <n>` | 10000 | stops after this many variables |
| `--timeout <d>` | `2m` | for the whole browse |
| `--wait <d>` | do not wait | wait up to this long until the server answers, for one that is still starting |
| `--force` | | replace an existing file |

The Objects folder also holds the server's own nodes (`Objects.Server...`).
A firmware update may change those too. If only the plant's variables
matter, name their folder with `--root`.

### Encryption or a login

The address form opens an anonymous session without encryption and takes no
password. For anything else write a configuration, as in steps 1 to 4 of
[Connect your OPC UA server](CONNECT_YOUR_SERVER.md), and use

```sh
trailsource browse --config my-server.yaml --snapshot-out before.json
```

`trailsource endpoints opc.tcp://192.0.2.10:4840` lists what the server
offers. The snapshot records how the session was secured, but no user name,
password, certificate or key, also when the configured address holds one. It does hold the server's address and all
variable names: treat it like other plant documentation.

## Between FAT and SAT

Take the first snapshot at the end of the FAT and keep it with the
acceptance documents or under version control. At the SAT take the second
one with the same login and options. The server address may differ.

A snapshot shows what the server offered at that moment. It is not signed,
and who can edit the file can also adjust its checksum.

If every variable is reported as removed and added at once, look at the
`namespace` lines at the end: some servers build the namespace URI from the
host name, so the same project on another controller has another URI.
TrailSource then sees other variables. A `note` says how many kept their path
and got another node id, and names one of them.

A controller that numbers its variables in order gives the old numbers to
other variables when one is added. No node id disappears then, so there is no
such note: `diff` lists every number that names another variable now, with
`browse_path` from the old to the new one, and exits 1. A client that stored
the numbers reads the other variable without an error.

## In an automated test

Keep a reviewed snapshot as `baseline.json` under version control and compare
against it, for example with a simulated controller in CI. The whole job:

```sh
set -e
go install github.com/RainerGewalt/trailsource/cmd/trailsource@v0.2.0
export PATH="$PATH:$(go env GOPATH)/bin"

./start-simulated-controller & server=$!   # your server
trap 'kill $server 2>/dev/null || true' EXIT

trailsource browse opc.tcp://localhost:4840 --wait 60s \
  --root "nsu=urn:example:extruder;s=Plant" --snapshot-out current.json --force || exit 2
trailsource diff baseline.json current.json
```

- `--wait` bridges the start of the server. It ends as soon as the server
  answers; a server that answers before its variables exist needs its own
  check.
- `--root` leaves out the server's own nodes, which change with its version.
- `browse` exits 1 when it got no snapshot. `|| exit 2` keeps that apart from
  the 1 of `diff`, which means a change. `diff` exits 2 when it cannot decide.
- Without Go, take the binary from the release archive and check it against
  `checksums.txt`, or use the container image.

After an intended change, take the baseline again with the same options and
commit it together with the change:

```sh
trailsource browse opc.tcp://localhost:4840 \
  --root "nsu=urn:example:extruder;s=Plant" --snapshot-out baseline.json --force
```

The difference in version control then shows what was accepted.

## When `diff` refuses

These would otherwise look like changes of the server. `--allow-incomplete`
compares anyway and names the reason in a `note` line.

| Reason | Cause | Remedy |
|---|---|---|
| `browse_depth` | different `--max-depth`, and one browse reached its limit | take both with the same, larger depth |
| `truncated` | a browse stopped at `--max-nodes` | raise it, or name a `--root` |
| `skipped_differs` | one browse could not read some nodes, for lack of rights or because a read failed | same login; try again |

Different roots, a damaged file and another file version are
always refused. So are the same roots in another order when a node lies below
more than one of them: it is listed below the first.

The checksum covers the NodeId, the path in URI form, the node class and the
data type of every variable. Other edits, for example of an access right, pass
it, so keep baselines under version control.

Three causes leave one question open. The comparison is printed with an
`undecided` line, and the exit code is 2 unless a certain change makes it 1.
They count only while the kind they concern is in `--fail-on`: `read_lost` and
`write_lost` for the first two, `shape` for the last. With `access` in the
list, the first two concern every change of a right, not only a loss.

| Reason | Cause | Remedy |
|---|---|---|
| `user_context` | the logins differ in kind and the first one could read or write something; or only the session lost the right and it is not known to be the same user | same login for both; `--allow-incomplete` if it was the same user |
| `access_unread` | the server did not return the rights of a variable that may have been readable or writable | try again; an account that may read them; a `--root` without these nodes |
| `shape_unread` | the server failed to return the array form or the array size of a variable | try again; `--fail-on` without `shape` if the server never returns it |

## What a comparison does not show

- **When** something changed, and what was in between. `trailsource run`
  records that.
- **Values.** Only the interface is compared, not setpoints, scaling, units
  or meaning. A variable that keeps its name and type but now counts in
  another unit is not reported.
- **Methods, events and the fields of structures.** Variables only.
- **Nodes below `max_depth`.** If both browses reached the same limit, `diff`
  compares and says so in a note.
- **What the server hides.** With another login a server may show other
  nodes. A note says when the two sessions differ in login kind or security.
  The user name is not recorded, so two different users look like the same
  login; a note says so when the first one could read or write something.
- **Connected clients.** The server's diagnostics (`Server.ServerDiagnostics`)
  list the sessions of the moment and are left out.

The file format is described in [RECORD_MAPPING.md](RECORD_MAPPING.md),
"Snapshot files".
