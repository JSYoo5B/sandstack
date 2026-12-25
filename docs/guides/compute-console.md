# Console output in the Compute sandbox

[Compute sandbox](compute.md)

Use the Nova v2.1 console output action to read the fixture server's
console log, such as a client that waits for a boot or login line, or ask
for a remote console URL.

## Read the console log

Use `servers.ShowConsoleOutput` in Gophercloud v2.15.0 with the fixture
server ID. It sends `POST /servers/{server_id}/action` with
`{"os-getConsoleOutput":{}}`, or with `{"length":N}` when
`ShowConsoleOutputOpts.Length` is positive. Nova returns `200` with
`{"output":"..."}`. Gophercloud omits a zero length, so it cannot request
`0` or `-1`. See the [Nova console output reference], [Nova console output
controller], and [Gophercloud console output].

The server ID in the action URL is decoded once. Percent-encoding an
unreserved UUID character addresses the same server; double-encoded text
retains its literal percent sequence and returns `404`. This applies to
both the base and project-prefixed Compute URLs. See [URI equivalence]
and [URI decoding].

The fixture log has four lines. The last one ends with a
space and no newline:

```text
[    0.000000] Linux version 6.8.0-sandstack (fixture@sandstack) #1 SMP
[    1.000000] Run /sbin/init as init process
cloud-init: modules:final finished
fixture-server login: 
```

The last line ends with a space after the colon. No guest runs in the sandbox,
so a created server has the same log with its own hostname before `login:`, as
if its guest had finished booting. The [control](#replace-the-console-log)
sets another log. The project member role
of the fixture user may read the log. See the [Nova console output policy].

## Select the last lines

Nova splits the log on `\n` and returns the last `length` segments joined
with `\n`. A log that ends in a newline has an empty final segment, so
`length` `1` returns an empty string and `2` returns the last line with
its newline. A length larger than the log returns the whole log. `0`
returns an empty string. An omitted or `null` length returns the whole
log. See the [Nova console tail].

The length is an integer, a string of decimal digits with an optional
leading `-`, or `null`. An integral JSON number such as `3.0` is accepted.
Values below `-1`, including strings such as `"-2"`, return `400`. A
fraction, a boolean, another field, or another action key in the same
body returns `400`. See the [Nova console output schema] and [Nova numeric
string minimum].

The schema notes that `-1` means an unlimited length, but Nova does not
convert it. The compute manager slices from the second segment, so `-1`
returns the log without its first line. SandStack follows the source. No
reference deployment has confirmed this case.

Nova decodes the log as ASCII and replaces each non-ASCII byte with
U+FFFD. It then removes control characters from `0x00` to `0x1F` except
tab and newline, so carriage returns are removed. Line selection happens
before removal. See the [Nova console tail] and [Nova console output
controller].

## Errors and server state

An unknown server returns `404` after body validation. Nova reads the log
without lock or state checks and returns `409`
`Instance {server_id} is not ready` only when the server has no compute
host, such as one still building or whose build failed before placement, or a
shelved offloaded one. The fixture server has a host, so its log is readable
while it is stopped, paused, suspended, locked, or in an injected `ERROR`.
A server whose guest a refused [shelve offload](compute-shelve.md) destroyed
returns `404` `Instance {server_id} could not be found.`
SandStack does not model `404` for a missing log or `501` for a driver
without console support. Reading the log records no
[server action](compute-actions.md). See the [Nova console host check] and the
[Nova console output host check].

## Replace the console log

Use the `console-output` control with the SandStack admin token to set the
log that the next reads return. The request body is the raw log, up to
1 MiB, in any encoding. The control URL decodes its server ID once, so
an escaped unreserved character selects the same server. A double-escaped
ID returns `404`. The log body remains literal, including `%2F` and `+`,
before the normal console read transformations. Missing, incorrect, or
repeated admin token headers receive `401` without replacing or clearing
the log.

```sh
server_id=d8ba25c2-8224-4e09-88ef-fab16c654770
console_url="http://127.0.0.1:8080/_sandstack/compute/servers/${server_id}/console-output"
printf 'booting\nready\n' | curl --fail -X PUT --data-binary @- \
  -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$console_url"
```

The control returns `204`. Later reads apply the same line selection,
decoding, and character removal to the new log. An empty body sets an
empty log. Send `DELETE` to the same URL to restore the boot log. An
unknown server ID returns `404`, and a larger body returns `413`.
[Reset the sandbox](reset.md) to restore the fixture log as well.

## Open a remote console

Use `remoteconsoles.Create` in Gophercloud v2.15.0 with microversion `2.6`
or later. It sends `POST /servers/{server_id}/remote-consoles` and returns
`200` with `protocol`, `type`, and `url`. Before `2.6` the URL returns
`404`. The `mks` protocol and `webmks` type are accepted from `2.8`, and the
`spice-direct` type from `2.99`. From
`2.1` to `2.5`, the `os-getVNCConsole`, `os-getSPICEConsole`, and
`os-getSerialConsole` actions return `{"console":{"type":…,"url":…}}`; from
`2.6` they return `404`. See the [Nova remote console controller] and its
[Nova remote console schema].

SandStack follows Nova's default configuration, which enables only the VNC
proxy. A `novnc` URL has the form
`http://127.0.0.1:6080/vnc_auto.html?path=%3Ftoken%3D<token>`. No proxy
listens there. SPICE, serial, and MKS requests return `400`
`Unavailable console type <type>.`, as does the `rdp` protocol.
`os-getRDPConsole` returns `400` for any body. Another type on the `vnc`
protocol returns `400` `Invalid console type <type>`; through the
`os-getVNCConsole` action the same case returns `500`, because Nova does
not catch it there. Before `2.99`, `spice-direct` fails schema validation
with `400`; from `2.99` the `spice` protocol refuses it as an unavailable
console type and the `vnc` protocol as an invalid one. See the [Nova console manager].

The project member or admin may open a console, as in the
[Nova remote console policy]. The actions check the policy before looking up
the server, and `remote-consoles` checks it after. A server with no compute
host, such as a shelved offloaded one, returns `409`. A stopped or locked
server still returns a URL. A server without its guest returns `404` for the
`novnc` type and `400` for the disabled ones, whose check comes first. The
compute host records a refused type as a fault, which `GET
/servers/{server_id}` shows while the server is in `ERROR`. See the [Nova fault
wrapper].

A server left in task state `deleting`, as when its ports cannot be deleted
while the compute service is down, refuses a console. `os-getVNCConsole`
returns `409` `Cannot 'get_vnc_console' instance {server_id} while it is in
task_state deleting`. The other actions and `remote-consoles` return `500`
naming `nova.exception.InstanceInvalidState`, because Nova does not catch the
refusal there. See the [Nova console state check].

## Show a console token

`GET /os-console-auth-tokens/{token}` is an admin call that returns the
`instance_uuid`, `host`, `port`, and `internal_access_path` behind a token.
The values are the fake driver's `fakevncconsole.com` and `6969` with a
fixed access path. Before `2.31` it returns `400`. From `2.99`, any query
parameter returns `400` before the policy check; earlier microversions
ignore them. Nova adds `tls_port` to the response from `2.99` only for a
`spice-direct` token, which needs SPICE enabled, so SandStack's VNC tokens
never carry it. A token is valid for 600
seconds; an unknown or expired token, or one whose server was deleted,
returns `404` `Token not found`. [Reset the sandbox](reset.md) to discard
all tokens. See the [Nova console token controller], [Nova console token
query schema], [Nova console token policy], [Nova console token lifetime], and [Nova fake console driver].
Gophercloud v2.15.0 has no call for this URL.

## Verification

Remote console tests create a VNC console through Gophercloud and check the
version gates, refusals, policy, and token reads with raw HTTP. Token expiry
and reset are checked against the Compute service with a fixed clock.

The SDK test reads the whole fixture log and its last two lines, replaces
the log, and reads it again while the server is stopped and locked. It
also checks that no action is recorded, that `DELETE` and reset restore
the fixture log, and that an unknown server returns `404`. Raw HTTP checks
the length schema, line selection including `0` and `-1`, character
removal against the pinned Nova source, and the error statuses of
SandStack's console control.

Encoded-ID regressions exercise this read through Gophercloud and raw HTTP,
including project-prefixed URLs, authorization, length validation, and
double encoding. Console reads remain live while detail snapshots and
one-shot detail failures are set. These checks follow Nova
`d215fcbb9b1b4912938db7f1fac96b21c3876f66`, verified as the latest upstream
commit when added, and the URI rules below. They run against SandStack;
no reference OpenStack deployment was observed for this flow.

Encoded console-control tests replace the raw log, read its full and tail
output through Gophercloud, and restore the original log with `DELETE`.
They distinguish an empty replacement from restoration and verify that
rejected admin headers and double-escaped IDs leave the log and server
metadata unchanged. These checks exercise SandStack's own control API.

[Nova console output reference]: https://docs.openstack.org/api-ref/compute/#show-console-output-os-getconsoleoutput-action
[Nova console output controller]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/console_output.py#L36-L73
[Gophercloud console output]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L1095-L1125
[Nova console output policy]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/policies/console_output.py#L25-L35
[Nova console tail]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/manager.py#L7561-L7584
[Nova console output schema]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/schemas/console_output.py#L15-L36
[Nova numeric string minimum]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/validation/validators.py#L258-L340
[Nova console output host check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5164-L5168
[Nova console host check]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L5040-L5044
[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Nova remote console controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/remote_consoles.py#L45-L209
[Nova remote console schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/remote_consoles.py#L17-L121
[Nova console state check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5128-L5162
[Nova console manager]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L7604-L7648
[Nova remote console policy]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/remote_consoles.py#L23-L55
[Nova console token controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/console_auth_tokens.py#L33-L109
[Nova console token query schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/console_auth_tokens.py#L15-L22
[Nova console token policy]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/console_auth_tokens.py#L23-L35
[Nova console token lifetime]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conf/consoleauth.py#L18-L32
[Nova fake console driver]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/fake.py#L482-L486
[Nova fault wrapper]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L192-L216
