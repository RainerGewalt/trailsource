# Connect your OPC UA server

This guide takes an OPC UA server you can reach over TCP to a running,
verified TrailSource journal. Every step before `trailsource run` is a
single command that reads from the server and changes nothing on it.

TrailSource is read-only in every configuration. It calls GetEndpoints,
CreateSession, ActivateSession, Read, Browse, BrowseNext,
CreateSubscription, CreateMonitoredItems, Publish, DeleteSubscriptions and
CloseSession. It never calls Write, Call, AddNodes, DeleteNodes or
HistoryUpdate, and there is no setting that would make it do so. Give it
an account that can only read anyway: a read-only account is the control
that holds even if this paragraph is wrong.

## 1. Ask the server what it offers

```sh
make build
./bin/trailsource endpoints opc.tcp://192.0.2.10:4840
```

```
None                   None            level=0   tokens=anonymous,username     opc.tcp://192.0.2.10:4840
Basic256Sha256         Sign            level=6   tokens=anonymous,username     opc.tcp://192.0.2.10:4840
Basic256Sha256         SignAndEncrypt  level=10  tokens=anonymous,username     opc.tcp://192.0.2.10:4840
server application_uri=urn:example:server product_uri=...
server certificate thumbprint (SHA-1) c75e5e8f51168ba9aa9fd4af07836de63850e71f
```

Each line is an endpoint: security policy, message security mode, the
server's own security level, and the user token types it accepts. No
session is opened for this.

## 2. Choose the security mode

| Setting | When |
|---|---|
| `security_policy: None`, `security_mode: None` | Lab and simulators only. Everything, including a password, crosses the network in clear text. |
| `Basic256Sha256` + `Sign` | Messages are signed, not encrypted. |
| `Basic256Sha256` + `SignAndEncrypt` | The default choice for a real server. |
| `Aes128_Sha256_RsaOaep`, `Aes256_Sha256_RsaPss` | Newer policies; use them when the server offers them. |

The policy names are the ones `endpoints` prints. TrailSource has been
run against two public servers with `None` and with `Basic256Sha256`,
`Aes128_Sha256_RsaOaep` and `Aes256_Sha256_RsaPss` in both `Sign` and
`SignAndEncrypt`, anonymously and with a username (`docs/INTEROP.md`, runs
of 3 November in the evening). Certificate and issued-token logins and the
deprecated `Basic128Rsa15` and `Basic256` have not been exercised.

`Sign` and `SignAndEncrypt` need a client certificate and a trust list
for the server's certificate (step 3).

Write the names exactly as above. A value TrailSource does not know, such
as `signandencrypt` or `basic256sha256`, a secured mode with policy
`None`, or a policy with mode `None`, stops `browse` and `run` before any
connection, and the message names the accepted values.

## 3. Certificates in both directions

`Sign` and `SignAndEncrypt` need two decisions: the server has to trust
TrailSource's certificate, and TrailSource has to trust the server's.
TrailSource keeps both in one directory with the layout OPC UA
applications use (`source.pki_dir`, default `pki`):

```
pki/own/certs/client.der            TrailSource's certificate
pki/own/private/client.key.pem      its private key (mode 0600)
pki/trusted/certs/                  server certificates and CA certificates you trust
pki/trusted/crl/                    revocation lists of those CAs
pki/issuers/certs/, issuers/crl/    intermediate CAs and their lists, not trusted on their own
pki/rejected/                       server certificates TrailSource refused, for review
```

### TrailSource's own certificate

```sh
./bin/trailsource gen-cert --uri urn:trailsource:host01:extruder-01 --host host01 --pki pki
```

This creates the layout, writes the certificate and the RSA 2048 key to
`own/`, and prints the SHA-1 thumbprint. The URI becomes the certificate's
subject alternative name and the session's ApplicationURI; most servers
reject a session whose ApplicationURI differs from the certificate, so
keep them identical (TrailSource takes it from the certificate). Use one
URI per adapter instance. With `security_mode` other than `None`,
`certificate_file` and `private_key_file` default to the two files in
`own/`; set them explicitly only for another location.

```yaml
source:
  security_policy: Basic256Sha256
  security_mode: SignAndEncrypt
  pki_dir: /etc/trailsource/pki
```

The server has to trust this certificate. Most servers move an unknown
client certificate to their own "rejected" list on the first attempt; an
administrator moves it to "trusted" (the thumbprint identifies it). Some
demo servers trust every client certificate; production servers should
not. Keep the private key out of Git and out of images; mount it.

### The server's certificate: trust list

With a secured endpoint TrailSource uses a server certificate only if it
passes the trust list. Nothing is accepted silently, and there is no
setting that would make it so. A certificate passes when

- it is within its validity period,
- its URI subject alternative name is the server's ApplicationURI from the
  endpoint description, and
- it is in `trusted/certs` itself (the usual case: a self-signed server
  certificate), or it chains to a CA certificate in `trusted/certs`,
  possibly through intermediates in `issuers/certs`, and every CA on the
  way has a current revocation list in `trusted/crl` or `issuers/crl` that
  does not list it. A CA without a current list means the revocation
  status is unknown, and the certificate is refused, as OPC UA requires.

A refused certificate is copied to `rejected/<thumbprint>.der`, the session
is not opened, and the journal gets one `source.connection.changed` record
with `reason_code: source.certificate_rejected`, the failed check
(`untrusted`, `expired`, `revoked`, `revocation_unknown`, `uri_mismatch`,
...), the thumbprint, subject, validity and the path of the copy. The
adapter keeps retrying; it records the rejection again only for a
different certificate.

The first connection to a new server therefore goes like this (here
against the public Eclipse Milo demo server, see `docs/INTEROP.md`):

```sh
./bin/trailsource browse --config my-server.yaml
# browse: connect: server certificate rejected (untrusted): neither the certificate
#   nor an issuer is in trusted/certs, thumbprint c75e5e8f51168ba9aa9fd4af07836de63850e71f,
#   copied to pki/rejected/c75e5e8f51168ba9aa9fd4af07836de63850e71f.der
openssl x509 -inform der -in pki/rejected/c75e5e8f51168ba9aa9fd4af07836de63850e71f.der -noout -subject -enddate -ext subjectAltName
mv pki/rejected/c75e5e8f51168ba9aa9fd4af07836de63850e71f.der pki/trusted/certs/
./bin/trailsource browse --config my-server.yaml     # connects
```

Check the certificate before you move it: compare the thumbprint with the
one the server's administrator or its own certificate store shows, not
only with what arrives over the same network. A certificate that is
replaced on the server (renewal, new hardware) is rejected again until it
is trusted; that is the point.

### Optional: pin the certificate

In addition to the trust list you can pin one certificate:

```yaml
source:
  server_thumbprint: "c75e5e8f51168ba9aa9fd4af07836de63850e71f"   # from `trailsource endpoints`
```

With a pin, TrailSource also refuses a certificate that passes the trust
list but is not this one (for example another server certificate issued by
the same CA), an unsecured endpoint, and an unavailable endpoint list.
Every inventory and connection record of a secured session carries the
thumbprint it accepted in `payload.session.server_certificate_thumbprint`.

## 4. User identity

```yaml
source:
  auth: username                       # or anonymous
  username: "${TRAILSOURCE_OPCUA_USERNAME}"
  password: "${TRAILSOURCE_OPCUA_PASSWORD}"
```

Values come from the environment. Instead of `password`, the password
can be read from a file that only its owner may read:

```yaml
source:
  auth: username
  username: "${TRAILSOURCE_OPCUA_USERNAME}"
  password_file: /etc/trailsource/opcua.password   # chmod 600; anything wider is refused
```

`username` and `password` are masked before `config_version` is computed
(only the path of a `password_file` is part of the configuration), so
rotating them does not change the hash and the hash never contains them.
Neither appears in records or logs; records carry only `auth: username`.

A login does not belong in `source.endpoint`
(`opc.tcp://user:password@host`): the address is written to the log, the
journal, the state file and MQTT, and TrailSource never used a login in it to
sign in. Such a configuration is refused at the start. Up to 0.1.5 it was
accepted; if you used one, see "A password was in the endpoint address"
below.

With security mode `None` the password is protected only by the server's
user token policy (usually encrypted with its certificate); prefer
`SignAndEncrypt`. Use an account whose role grants read and browse only. The access levels the session saw (`access_level`,
`user_access_level`, `writable`, `user_writable`) are recorded for every
node, so a reviewer can later see what this account could have written,
even though TrailSource did not.

## 5. Browse once

Copy `configs/opcua-extruder.yaml` and set `source.endpoint`, the security
settings and `browse_roots`. The example is written for the container demo
stack, so a local run (the binary, not Docker) also needs these fields
changed:

| Field | Example value | Local value |
|---|---|---|
| `state_dir` | `/state` | `state` |
| `journal.path` | `/journal/plant-a-ext-01-extruder-01-opcua.jsonl` | `journal/<source-id>.jsonl` |
| `mapping_file` | `/config/mapping/extruder.yaml` | remove it until step 6 writes yours, then `configs/mapping/my-server.yaml` |
| `mqtt.broker` | `tcp://mosquitto:1883` | your broker, for example `tcp://localhost:1883` |

`state` and `journal/<source-id>.jsonl` are also the defaults when the
two lines are removed. Relative paths are resolved against the directory
you start `trailsource` in; the commands below assume the same one. Left
unchanged, `run` stops with `load mapping: open
/config/mapping/extruder.yaml: no such file or directory`, then with `open
journal: mkdir /journal: permission denied`, and with an unreachable
broker with `mqtt connect timeout`. `browse` uses none of these four
fields. For the container image, keep the container paths and mount the
directories as shown in the README ("Install"). Then:

```sh
./bin/trailsource browse --config my-server.yaml
```

```
endpoint     opc.tcp://192.0.2.10:4840
session      auth=anonymous policy=Basic256Sha256 mode=SignAndEncrypt server_uri=urn:example:server
roots        ns=3;s=Line1
variables    412 (visited 530 nodes with 61 requests in 3.2s)
fingerprint  sha256:...

  r  float64      Line1.Extruder.MeltPressure             ns=3;s=Line1.Extruder.MeltPressure
  rw float64      Line1.Extruder.Zone1.Setpoint           ns=3;s=Line1.Extruder.Zone1.Setpoint
  ...
```

This is exactly the browse the adapter does at start, without MQTT,
journal or state files. Adjust until the list is the data you want:

- `browse_roots`: NodeIds where the walk starts. Prefer the namespace-URI
  form, `nsu=urn:example:plc;s=Line1`: a server may register its
  namespaces in another order after a restart or a project download, and
  `ns=3;s=Line1` then points somewhere else. Browsing `ns=0;i=85` (the
  Objects folder) also walks the server's own diagnostics, often thousands
  of nodes; start lower.
- `max_depth` (default 16) and `max_nodes` (default 2500): when
  `max_nodes` stops the walk, `browse` says `truncated`, and the inventory
  records carry `truncated: true`. The inventory is then the first
  `max_nodes` variables in a depth-first order that depends on the address
  space only (children sorted by BrowseName), not on the order the server
  returns them in: the same on every browse while the server does not
  change, but not the whole address space.
- `browse_timeout_s` (default 120): for the whole walk. The walk batches
  its requests (one Browse and one Read per group of siblings); against a
  public server over the internet, 3213 nodes took 38 seconds.
- `rebrowse_interval_s` (default 30): how often the adapter browses again
  to detect address-space changes. The subscription stays; only monitored
  items of nodes that appeared or disappeared are added or deleted, and
  values keep flowing during the browse. On large servers 300 seconds or
  more is reasonable. A monitored node that the server deletes triggers a
  re-browse on its own.
- `sampling_interval_ms` (default: `subscription_interval_ms`): how often
  the server samples each node. `0` asks for the server's fastest rate,
  which on some servers means ten values per node and second.
- `liveness_interval_s` (default 10): how often the adapter asks the server
  for its current time. A connection that stays open but carries nothing
  (a half-open connection behind a firewall or a switched-off device) is
  otherwise never noticed; with this check it ends as
  `source.connection_lost` within `liveness_interval_s` plus
  `request_timeout_s`.
- `keepalive_interval_s` (default 10): the keep-alive period requested for
  the subscription (as MaxKeepAliveCount). When neither data nor a
  keep-alive arrives within the server's revised count times its revised
  publishing interval, times 1.5, while the session still answers, the
  adapter records `source.subscription_stalled`, rebuilds the subscription
  and, once data flows again, declares the interval with `common.gap`.

Each variable's `entity_key` (its identity downstream) is derived from its
browse path below the root. It stays the same when the server only
reorders its references, renumbers its namespaces or restarts; it changes
when a node is renamed or moved, and the inventory record then lists the
old and the new path (`docs/RECORD_MAPPING.md`, "Bindings and
fingerprint").

## 6. Generate the mapping file from the first browse

```sh
mkdir -p configs/mapping
./bin/trailsource browse --config my-server.yaml --mapping-out configs/mapping/my-server.yaml
```

An existing file is not replaced: once you have edited the mapping,
`browse --mapping-out` stops with a message instead of overwriting it.
Add `--force` to replace it on purpose.

The skeleton has one rule per node, with the exact browse path and a
derived role (`MeltPressure` becomes `melt_pressure`), and the data type,
access and NodeId as a comment:

```yaml
rules:
  - path: Line1.Extruder.MeltPressure # float64, r, ns=3;s=Line1.Extruder.MeltPressure
    semantic_role: melt_pressure
```

Edit it before use: rename roles to your vocabulary, add `unit` (UN/CEFACT
Rec. 20 codes such as `BAR`, `CEL`, `RPM`), `scale_decimals` for PLC-style
scaled integers, `context: true` for recipe, order and batch variables
that every record should repeat, and replace groups of exact paths with
one `pattern` rule (`Line1.Extruder.Zone*.Setpoint`). Delete rules you do
not need: unmatched nodes still get a derived role. Bump `version` on
every change; the file's hash travels in every record as
`context.mapping.hash`. Then set `mapping_file` in the configuration.

## 7. Run, check, verify

```sh
./bin/trailsource config-version --config my-server.yaml   # the hash every record will carry
./bin/trailsource run --config my-server.yaml
mosquitto_sub -h <broker> -t 'trailsource/+/+/+/health' -v
```

A login for the broker goes into `mqtt.username` and `mqtt.password`. One in
the address (`tcp://user:password@host:1883`) works too and wins over these
settings; the log shows only scheme, host and port of the address. Up to
0.1.5 the log held the whole address, password included: if yours did,
change that password and treat the old logs as confidential.

For a broker with TLS, the scheme of the address switches it on, and
`mqtt.tls` holds the certificates:

```yaml
mqtt:
  broker: ssl://broker.example:8883   # wss:// for a WebSocket
  tls:
    enabled: true                     # refuses an address without TLS
    ca_cert: /etc/trailsource/broker-ca.pem
```

`ssl://`, `tls://`, `mqtts://`, `mqtt+ssl://`, `tcps://` and `wss://` use TLS;
`tcp://`, `mqtt://`, `ws://`, `unix://` and an address without a scheme do
not. Set `enabled: true` whenever the connection has to be encrypted: without
it, `tcp://` connects in clear.

The retained health message shows the state of the source as
`last_event` and `last_seen` (see `docs/STATUS.md`):
`source.connection_established` or `source.inventory_initial` with a
`last_seen` a second old is a source that delivers.

After a few minutes:

```sh
./bin/trailsource verify journal/<source-id>.jsonl
./bin/trailsource report journal/<source-id>.jsonl --html report.html
```

## A password was in the endpoint address

Up to 0.1.5, `run` accepted `opc.tcp://user:password@host` and wrote the
address, password included, wherever it writes the endpoint. This command
lists the files that hold such an address:

```sh
grep -lE '"endpoint": ?"[^"]*@' journal/*.jsonl state/*.inventory.json
```

1. Change that password on the server. This is the step that counts: copies
   of the old one cannot all be recalled. The address, password included, was
   also sent to the server in clear.
2. Take the login out of `source.endpoint` and, if the server needs one, set
   `source.auth: username` as in step 4.
3. Treat what was written before as confidential: journals, logs, state
   files, HTML reports, mapping files from `browse --mapping-out`, and
   whatever received the records over MQTT. Do not edit a journal to remove
   the password: that breaks its hash chain, and `verify` reports it.

After a start with the corrected address new records no longer hold the old
one, and the retained health message is replaced. The state file
`<source-id>.inventory.json` keeps it until the address space changes.

## TLS was switched on, but the connection was not encrypted

Up to 0.1.5, `mqtt.tls.enabled: true` did not encrypt anything when
`mqtt.broker` was a `tcp://`, `mqtt://`, `ws://` or `unix://` address, had no
scheme or was not set. There was no warning. Since 0.1.6 such a configuration
stops the start with `mqtt.tls.enabled is true, but mqtt.broker ... connects
without TLS`. If you see that message after an update:

1. Change the password of the broker login. It went over the network in
   clear with every connection, also when the broker accepts only TLS on that
   port and never let TrailSource in: the login is the first thing sent.
   Over `unix://` it did not leave the machine.
2. Change the address to a TLS scheme and to the TLS port of the broker,
   often 8883 instead of 1883, and check `mqtt.tls.ca_cert`. From then on the
   broker's certificate is checked, so a wrong CA or host name now stops the
   connection. `config_version` changes with the address.
3. Treat the records sent until then as readable by others on that network,
   and as not protected against changes on the way. The local journal is not
   affected; `trailsource verify` checks it, and a consumer can compare what
   it received with the journal.

Do not set `enabled: false` to get rid of the message, unless the connection
is meant to be unencrypted.

### Certificates are set, but `enabled: true` is missing

`ca_cert`, `client_cert` and `client_key` do not switch TLS on, and
TrailSource does not warn about it, 0.1.6 included. Check every
configuration that has an `mqtt.tls` section without `enabled: true`:

| `mqtt.broker` | Without `enabled: true` |
|---|---|
| `tcp://`, `mqtt://`, `ws://`, no scheme, not set | **Not encrypted.** The login and all records go over the network in clear; the certificates are ignored. |
| `ssl://`, `tls://`, `mqtts://` | Encrypted, and the certificates are used. |
| `mqtt+ssl://`, `tcps://`, `wss://` | Encrypted, but the certificates are ignored: the broker is checked against the CAs of the operating system, and no client certificate is sent. With a CA of your own the connection fails. |

In the first case, set `enabled: true` and do the three steps above, the new
password included. In the others, set `enabled: true` as well: from then on
an address without TLS is refused.

## When it does not work

| Symptom | Likely cause |
|---|---|
| `BadCertificateUntrusted`, `BadSecurityChecksFailed` on first connect | The server has not trusted the client certificate yet (step 3). |
| `BadCertificateUriInvalid` | The certificate's URI SAN and the ApplicationURI differ; regenerate with `gen-cert --uri`. |
| `BadIdentityTokenRejected`, `BadUserAccessDenied` at session level | Wrong user or token type not offered on that endpoint (`endpoints` lists the token types). |
| `source.endpoint must not hold a user name or password` | The address contains an `@`. Use `source.auth: username` (step 4); write an `@` that belongs to the path as `%40`. |
| `mqtt.broker is not a valid address` | A character in the login is not encoded: write `/` as `%2F`, `@` as `%40`, `:` as `%3A`, or use `mqtt.username` and `mqtt.password`, which take every character. |
| `mqtt.tls.enabled is true, but mqtt.broker ... connects without TLS` | The address has no TLS scheme. See "TLS was switched on, but the connection was not encrypted" above. |
| `... text not shown` in an MQTT message of the log | The text held a part of the login or of the parameters of `mqtt.broker`, or the address cannot be read reliably. The type of the error is shown instead. |
| `browse root ... unreadable: BadNodeIdUnknown` | The root NodeId does not exist; namespace indexes can differ between servers and firmware versions. |
| `browse: ... context deadline exceeded` | Raise `browse_timeout_s` or narrow `browse_roots`. |
| `monitor rejected ... BadTooManyMonitoredItems` in the log | The server limits monitored items per session; lower `max_nodes`. |
| `server certificate rejected (untrusted)` and a `source.certificate_rejected` record | The server's certificate is not in `pki/trusted/certs` yet. Check the copy in `pki/rejected/` and move it (step 3). |
| `server certificate rejected (revocation_unknown)` | The certificate is CA-signed and the CA's current CRL is missing from `trusted/crl` or `issuers/crl`, or outdated. |
| `server certificate rejected (uri_mismatch)` | The certificate was issued for another ApplicationURI than the server reports; usually a copied or wrong certificate on the server. |
| `server certificate rejected (pin_mismatch)` | The server presents a different certificate than the pinned one: renewed, or not your server. Check before updating the pin. |
| Values with `quality: bad` and `status_name` `StatusBadNodeIDUnknown` | The server deleted the node; a re-browse follows and records the change. |
