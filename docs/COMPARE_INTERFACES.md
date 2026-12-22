# Compare two states of an OPC UA interface

Take a snapshot of a server's variables, take another one later, and see
what changed. `browse` reads from the server and changes nothing on it;
`diff` works on the two files alone, so it can run on a machine that never
sees the plant network.

## Example without a server

```sh
trailsource diff examples/interface-diff/before.json examples/interface-diff/after.json
```

```
old  examples/interface-diff/before.json  sha256:1e5c4a2a50c9b1afc9956fab083b7e07ef98e940db9ee33d8c394422ef8a93f8
new  examples/interface-diff/after.json  sha256:a177046790528ebd2fe661421c8c47d00911f71acea12dc4e7a73a6b4a03e651

- Plant.Extruder.OrderId                                       string nsu=urn:example:extruder;s=Plant.Extruder.OrderId
+ Plant.Extruder.BarrelZone02.TempActualC                      float64 nsu=urn:example:extruder;s=Plant.Extruder.BarrelZone02.TempActualC
~ ns=3;s=Plant.Extruder.MeltPressureBar                        array_dimensions: "[]" -> "[4]" (shape)
~ ns=3;s=Plant.Extruder.MeltPressureBar                        value_rank: "-1" -> "1" (shape)
~ ns=3;s=Plant.Extruder.MeltTempC                              data_type: "float64" -> "float32" (changed)
~ ns=3;s=Plant.Extruder.RecipeId                               access_level: "3" -> "1" (write_lost)
~ ns=3;s=Plant.Extruder.RecipeId                               user_access_level: "3" -> "1" (write_lost)

1 added, 1 removed, 1 changed, 2 shape, 2 write_lost, 0 access, 0 description; reason source.node_removed
fails on: added,changed,removed,shape,write_lost
```

The two files are made up, not taken from a plant.

| Line | Meaning | Fails by default |
|---|---|---|
| `-` | the variable is gone | yes (`removed`) |
| `+` | the variable is new | yes (`added`) |
| `~ ... (changed)` | another data type, name, path or node class | yes |
| `~ ... (shape)` | single value to array or back, or another array size | yes |
| `~ ... (write_lost)` | the variable can no longer be written (`3` read and write, `1` read) | yes |
| `~ ... (access)` | any other change of the access rights, also a new right to write | no, with a note for a new right to write |
| `~ ... (description)` | another description | never |

`--fail-on` names the kinds that make `diff` exit 1, for example
`--fail-on removed,changed,shape,write_lost` when new variables are fine.
`access` includes `write_lost`. `--json` prints the same result for other
tools.

The server states two rights for every variable: `access_level` is what it
allows in general, `user_access_level` what it allowed this session. `diff`
reports both and treats them differently:

| What lost the right to write | Result |
|---|---|
| the variable (`access_level`) | exit 1, whoever logged in |
| only the session, both snapshots anonymous | exit 1 |
| only the session, any login by user name | `undecided`, exit 2: a snapshot does not record the user name, so it may have been another user |

An `undecided` line never hides a change that is certain: a removed variable
still gives exit 1. If you know that both snapshots used the same user,
`--allow-incomplete` counts the loss.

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

| Option | Default | Use |
|---|---|---|
| `--root <node id>` | the Objects folder | compare one part, repeatable: `--root "nsu=urn:example:extruder;s=Plant"`. Write the namespace as URI, not as `ns=2`: the index can change. |
| `--max-depth <n>` | 16 | levels below the root |
| `--max-nodes <n>` | 10000 | stops after this many variables |
| `--timeout <d>` | `2m` | for the whole browse |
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
TrailSource then sees other variables.

## In an automated test

Keep a reviewed snapshot as `baseline.json` and compare against it, for
example with a simulated controller in CI:

```sh
trailsource browse opc.tcp://localhost:4840 --snapshot-out current.json --force
trailsource diff baseline.json current.json
```

The second command fails the job for a change (1) and for a comparison that
was not possible (2). After an intended change, replace the baseline in the
same commit.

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
They count only while the kind they concern is in `--fail-on`: `write_lost`
for the first two, `shape` for the last. With `access` in the list, the first
two concern every right, not only the one to write.

| Reason | Cause | Remedy |
|---|---|---|
| `user_context` | the logins differ in kind and the first one could write something; or only the session lost the right and it is not known to be the same user | same login for both; `--allow-incomplete` if it was the same user |
| `access_unread` | the server did not return the rights of a variable that may have been writable | try again; an account that may read them |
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
  login; a note says so when the first one could write something.
- **Connected clients.** The server's diagnostics (`Server.ServerDiagnostics`)
  list the sessions of the moment and are left out.

The file format is described in [RECORD_MAPPING.md](RECORD_MAPPING.md),
"Snapshot files".
