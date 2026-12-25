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
~ namespace urn:example:extruder                               index: 2 -> 3 (ns_index)

1 added, 1 removed, 1 ns_index, 1 changed, 1 shape, 1 read_lost, 1 write_lost
exit 1: added, changed, ns_index, read_lost, removed, shape, write_lost
```

The two snapshots are made up, not taken from a plant. They are part of the
program, and as files in `examples/interface-diff`:
`trailsource diff before.json after.json` prints the same.

| Line | Meaning | Fails by default |
|---|---|---|
| `-` | the variable is gone: neither its path nor its node id is there | yes (`removed`) |
| `+` | the variable is new | yes (`added`) |
| `~ ... (id_changed)` | the path has another node id | yes |
| `! ... (id_reused)` | the node id names another variable now | yes |
| `? ... (unresolved)` | it cannot be told which variable became which | yes |
| `~ namespace ... (ns_index)` | a namespace of the variables has another index: no variable changed, but a client that stored `ns=2;...` reaches other nodes or none | yes |
| `~ ... (changed)` | another data type, name, path or node class | yes |
| `~ ... (shape)` | single value to array or back, or another array size | yes |
| `~ ... (read_lost)` | the variable can no longer be read | yes |
| `~ ... (write_lost)` | the variable can no longer be written | yes |
| `~ ... (access)` | any other change of the access rights, also a new right to write | no, with a note for a new right to write |
| `~ ... (description)` | another description | never |
| `note` | what to know when reading the result, for example that the two sessions differ in login | never |

An access right is shown as the server's number and in letters: `rw` read
and write, `r-` read only, `-w` write only, `--` neither.

The line before the last counts variables, not lines, and for `ns_index`
namespaces. The last one names the exit code and what caused it:

| Exit code | Meaning |
|---|---|
| 0 | no change of the kinds in `--fail-on` |
| 1 | such a change |
| 2 | the files cannot be compared, no change was found but something is `undecided`, or a usage error; the message says why |

`--fail-on` names the kinds that make `diff` exit 1; default are all but
`access`. When new variables are fine, leave out `added`:
`--fail-on removed,id_changed,id_reused,unresolved,ns_index,changed,shape,read_lost,write_lost`.
A client that looks its variables up by path can leave out `id_changed` and
`id_reused` as well, one that addresses them with the namespace URI
`ns_index`. `access` includes `read_lost` and `write_lost`.

### Another node id

Many controllers number their variables in order. One more variable in front,
and every number after it belongs to another variable. A client that stored
the numbers then reads wrong values without any error. `diff` pairs the
variables by path and names both sides. With two files of the repository:

```sh
trailsource diff testdata/diff/numbered.json testdata/diff/numbered-shifted.json
```

```
old  testdata/diff/numbered.json  (taken 2026-12-19T12:00:00.000Z, 3 variables)
new  testdata/diff/numbered-shifted.json  (taken 2026-12-19T12:00:00.000Z, 4 variables)
note 3 variable(s) have the same path and another node id: a client that stored the old one gets an error or, where it is reused, another variable's value without an error. The path is a name; it does not prove that the same sensor is behind it

+ Plant.Line01.Extruder01.FillLevel                            Double nsu=urn:trailsource:sim:opcua;i=1001
~ Plant.Line01.Extruder01.MeltPressureBar                      node_id: ns=2;i=1002 -> ns=2;i=1003 (id_changed) nsu=urn:trailsource:sim:opcua;i=1003
~ Plant.Line01.Extruder01.MeltPressureBar                      data_type: "Double" -> "Float" (changed) nsu=urn:trailsource:sim:opcua;i=1003
~ Plant.Line01.Extruder01.MeltTempC                            node_id: ns=2;i=1001 -> ns=2;i=1002 (id_changed) nsu=urn:trailsource:sim:opcua;i=1002
~ Plant.Line01.Extruder01.SetpointC                            node_id: ns=2;i=1003 -> ns=2;i=1004 (id_changed) nsu=urn:trailsource:sim:opcua;i=1004
~ Plant.Line01.Extruder01.SetpointC                            access_level: 3 rw -> 1 r- (write_lost) nsu=urn:trailsource:sim:opcua;i=1004
~ Plant.Line01.Extruder01.SetpointC                            user_access_level: 3 rw -> 1 r- (write_lost) nsu=urn:trailsource:sim:opcua;i=1004
! ns=2;i=1001                                                  was Plant.Line01.Extruder01.MeltTempC, now Plant.Line01.Extruder01.FillLevel (id_reused) nsu=urn:trailsource:sim:opcua;i=1001
! ns=2;i=1002                                                  was Plant.Line01.Extruder01.MeltPressureBar, now Plant.Line01.Extruder01.MeltTempC (id_reused) nsu=urn:trailsource:sim:opcua;i=1002
! ns=2;i=1003                                                  was Plant.Line01.Extruder01.SetpointC, now Plant.Line01.Extruder01.MeltPressureBar (id_reused) nsu=urn:trailsource:sim:opcua;i=1003

1 added, 3 id_changed, 3 id_reused, 1 changed, 1 write_lost
exit 1: added, changed, id_changed, id_reused, write_lost
```

`FillLevel` is new. The others kept their path and got another node id (`~`);
their fields are compared by path, so the data type and the lost right stand
with the right variable. The `!` lines say what an old node id reaches now.

The rules, in this order:

1. The same node id and the same path: the same variable.
2. The same path, if only one variable has it in each snapshot: `id_changed`.
3. The same node id with another path: renamed or moved, listed as `changed`
   with `browse_path`. Where the server gives its node ids out anew, this
   proves nothing, and it is `unresolved`.
4. Several variables with one path and new node ids are `unresolved`.

A path is a name. That it stayed does not prove that the same sensor is
behind it, and a snapshot holds no values to check that against.

Numeric node ids below the Server object in one namespace are exempt from
`id_changed` and `id_reused`: `http://opcfoundation.org/UA/Diagnostics`. Servers built with the OPC UA .NET
Standard stack keep variables of their own administration there
(`Server.ServerConfiguration`, `Server.Namespaces`), and some number them anew
at every start. `diff` compares them by path and counts them in a note. Several
of them with one path stay `unresolved`. For the plant's variables another node
id is always a change.

If you leave `unresolved` out of `--fail-on`, `diff` exits 2 instead of
claiming that none of the other kinds is behind it.

### Lost rights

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

A server may number its namespaces anew after an update, for example when
it registers one more before the others. `diff` matches variables by the
namespace URI, so no variable looks changed. A client that stored
`ns=2;s=...` instead of the URI is affected all the same: it reaches another
node, or none, and its own test may be the only one that fails. `diff`
therefore reports every namespace that holds variables in both snapshots
and has another index as `ns_index`: in a `~ namespace` line, in a `note`,
and in `--json` under `namespaces.renumbered`, with `uri`, `old_index` and
`new_index`. It counts once per namespace and fails by default.

If your clients address their variables with the namespace URI (`nsu=...`),
or look the index up when they connect, leave it out:
`--fail-on added,removed,id_changed,id_reused,unresolved,changed,shape,read_lost,write_lost`.

### For other tools: `--json`

| Member | Content |
|---|---|
| `failed`, `undecided` | the kinds that made it exit 1, and those left open |
| `counts` | variables by kind, for `ns_index` namespaces; every kind is there, also with 0 |
| `diff.added`, `diff.removed` | the variables |
| `diff.id_changed` | `browse_path`, `old_node_id`, `new_node_id` |
| `diff.id_reused` | `node_id`, `old_browse_path`, `new_browse_path` |
| `diff.unresolved` | `reason` (`same_path` or `same_node_id`), and `old` and `new`, each a list of `node_id` and `browse_path` |
| `diff.changed` | one entry per field: `browse_path`, `node_id`, `field`, `old`, `new`, `kinds` |
| `namespaces` | `added`, `removed`, `renumbered` |
| `notes`, `problems` | what the text output shows as `note` and `undecided` |

Node ids are written as the server does (`ns=2;i=1001`); the members ending in
`_uri` hold them with the namespace URI. `reason_code` is the code that a
record of `trailsource run` would carry for such a change
(`source.node_removed`, `source.node_changed` or `source.node_added`, the
first that applies). It is missing when only a namespace index differs.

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
password. `trailsource endpoints opc.tcp://192.0.2.10:4840` lists what the
server accepts. For anything but `None` with `anonymous`, write a small file.

A login (`configs/browse-login.yaml`):

```yaml
# A login with user name and password, for "trailsource browse --config".
# The password is sent encrypted only if the server asks for that; prefer
# browse-secured.yaml wherever the server offers it.
source:
  endpoint: opc.tcp://192.0.2.10:4840
  auth: username
  username: "${TRAILSOURCE_OPCUA_USERNAME}"
  password: "${TRAILSOURCE_OPCUA_PASSWORD}"
```

An encrypted session with a login (`configs/browse-secured.yaml`):

```yaml
# An encrypted session with a login, for "trailsource browse --config".
# "trailsource endpoints <address>" lists the policies, modes and logins that
# the server accepts. For an anonymous session leave out the last three lines.
source:
  endpoint: opc.tcp://192.0.2.10:4840
  security_policy: Basic256Sha256
  security_mode: SignAndEncrypt
  pki_dir: pki
  auth: username
  username: "${TRAILSOURCE_OPCUA_USERNAME}"
  password: "${TRAILSOURCE_OPCUA_PASSWORD}"
```

Set the two variables and browse; every option of the address form works here
too:

```sh
export TRAILSOURCE_OPCUA_USERNAME=reader
read -rs TRAILSOURCE_OPCUA_PASSWORD && export TRAILSOURCE_OPCUA_PASSWORD
trailsource browse --config browse-login.yaml --snapshot-out before.json
```

With encryption both sides have to trust each other's certificate once:

```sh
trailsource gen-cert --uri urn:trailsource:my-client --pki pki
trailsource browse --config browse-secured.yaml   # 1: refuses the server's certificate and says where the copy is
# compare its thumbprint with the server's, then move it from pki/rejected to pki/trusted/certs
trailsource browse --config browse-secured.yaml   # 2: the server refuses TrailSource's certificate
# have pki/own/certs/client.der trusted on the server
trailsource browse --config browse-secured.yaml --snapshot-out before.json
```

After each refusal a line `browse: next: ...` says whose certificate or login
it was and what to do. The details are in
[Connect your OPC UA server](CONNECT_YOUR_SERVER.md), steps 1 to 4. Use an
account that can only read.

The snapshot records how the session was secured, but no user name, password,
certificate or key, also when the configured address holds one. It does hold
the server's address and all variable names: treat it like other plant
documentation.

### On Windows

Unpack the zip file, open a terminal in that folder (right click in the
Explorer, "Open in Terminal") and write `.\trailsource.exe` instead of
`trailsource`. A double click only flashes a window: it is a command line
program. In PowerShell:

```powershell
.\trailsource.exe diff --example
.\trailsource.exe browse opc.tcp://192.0.2.10:4840 --root "nsu=urn:example:extruder;s=Plant" --snapshot-out before.json
$env:TRAILSOURCE_OPCUA_USERNAME = "reader"
$env:TRAILSOURCE_OPCUA_PASSWORD = "..."
.\trailsource.exe browse --config browse-login.yaml --snapshot-out before.json
$LASTEXITCODE   # the exit code of the last command
```

Keep the quotes around a node id: it holds a `;`.

## Between FAT and SAT

Take the first snapshot at the end of the FAT and keep it with the
acceptance documents or under version control. At the SAT take the second
one with the same login and options. The server address may differ.

A snapshot shows what the server offered at that moment. It is not signed,
and who can edit the file can also adjust its checksum.

Some servers build the namespace URI from the host name, so the same project
on another controller has another URI; an update can change it as well. A
`--root` with the old URI is then unknown to the server. Run `browse` without
`--root`, which prints the present node id of the object, and take the second
snapshot with that one. `diff` compares two roots that differ in the namespace
URI only as the same place, says so in a `note`, and pairs the variables by
path.

Every variable then has another node id, so the exit code is 1 in any case.
Look at the other lines: what else changed stands there, for example a lost
right.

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
- `browse` exits 1 when it got no snapshot and 2 when the call itself is
  wrong, such as a malformed address. `|| exit 2` keeps both apart from the 1
  of `diff`, which means a change. `diff` exits 2 when it cannot decide.
- A server that numbers its namespaces differently than the one of the
  baseline, for example a simulation next to the real controller, gives
  exit 1 with `ns_index`. If your clients use the namespace URI, name the
  kinds with `--fail-on` and leave that one out.

Without Go, take the binary from the release instead of `go install`:

```sh
version=0.2.0 file=trailsource_0.2.0_linux_amd64.tar.gz
url=https://github.com/RainerGewalt/trailsource/releases/download/v$version
curl -fsSLO "$url/$file"
curl -fsSL "$url/checksums.txt" | sha256sum --check --ignore-missing
tar -xzf "$file" trailsource   # then ./trailsource, or move it into the PATH
```

The same in an existing test suite, here with pytest, `baseline.json` next to
the test file and a fixture `server_url` that starts your server:

```python
import shutil
import subprocess
from pathlib import Path

BASELINE = Path(__file__).with_name("baseline.json")  # wherever pytest is started


def test_interface_is_unchanged(server_url, tmp_path):
    trailsource = shutil.which("trailsource")
    assert trailsource, "trailsource is not installed"  # no skip: that would look like "unchanged"
    now = tmp_path / "now.json"
    subprocess.run([trailsource, "browse", server_url, "--wait", "30s",
                    "--root", "nsu=urn:example:extruder;s=Plant", "--snapshot-out", now], check=True)
    diff = subprocess.run([trailsource, "diff", BASELINE, now], capture_output=True, text=True)
    assert diff.returncode == 0, diff.stdout + diff.stderr
```

After an intended change, take the baseline again in its folder with the same
options and commit it together with the change:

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
more than one of them: it is listed below the first. Roots that differ in the
namespace URI only are compared, see "Between FAT and SAT"; not if one of the
files uses both namespaces, as they are different nodes then.

The checksum covers the NodeId, the path in URI form, the node class and the
data type of every variable. Other edits, for example of an access right, pass
it, so keep baselines under version control.

Four causes leave a question open. The comparison is printed with an
`undecided` line, and the exit code is 2 unless a certain change makes it 1.
They count only while the kind they concern is in `--fail-on`: `read_lost` and
`write_lost` for the first two, `shape` for the third. With `access` in the
list, the first two concern every change of a right, not only a loss. The
last one concerns every kind, and only while `unresolved` is not in the list.

| Reason | Cause | Remedy |
|---|---|---|
| `user_context` | the logins differ in kind and the first one could read or write something; or only the session lost the right and it is not known to be the same user | same login for both; `--allow-incomplete` if it was the same user |
| `access_unread` | the server did not return the rights of a variable that may have been readable or writable | try again; an account that may read them; a `--root` without these nodes |
| `shape_unread` | the server failed to return the array form or the array size of a variable | try again; `--fail-on` without `shape` if the server never returns it |
| `unresolved` | it cannot be told which variable became which | look at the `?` lines; `unresolved` in `--fail-on` makes them a change like the others |

## What a comparison does not show

- **When** something changed, and what was in between. `trailsource run`
  records that.
- **Which sensor is behind a variable.** Paths and node ids are what the
  server calls things.
- **Values.** Only the interface is compared, not setpoints, scaling, units
  or meaning. A variable that keeps its name and type but now counts in
  another unit is not reported.
- **Methods, events and the fields of structures.** Variables only.
- **The index of a namespace without variables.** `ns_index` looks at the
  node ids of the variables. A namespace that holds only objects or methods,
  or that only qualifies browse names, can move unnoticed.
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
