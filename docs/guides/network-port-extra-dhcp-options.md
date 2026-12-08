# Store extra DHCP options on a port

Use Gophercloud v2.15.0's `extradhcpopts` extension to configure a port's
PXE boot metadata. SandStack stores and returns the configuration; it
does not run a DHCP server or boot a guest.

Wrap `ports.CreateOpts` in `extradhcpopts.CreateOptsExt`, and provide
`ExtraDHCPOpts` entries with `OptName` and `OptValue`, such as
`bootfile-name` and `tftp-server`. An omitted `IPVersion` defaults to `4`.
Each stored entry contains `opt_name`, `opt_value`, and `ip_version`.
Options with the same name and different IP versions are separate entries.
Version `6` option metadata is supported on an IPv4 port; this does not
provide IPv6 address allocation or DHCPv6 delivery.

Extract the response with `ExtractInto` into a struct embedding
`ports.Port` and `extradhcpopts.ExtraDHCPOptsExt`. Use the same composite
for detail and update responses, and `ports.ExtractPortsInto` for list
results. A port without options reports `extra_dhcp_opts: []`.
Option order is not part of the client contract.

## Merge or remove options

Wrap `ports.UpdateOpts` in `extradhcpopts.UpdateOptsExt`. An update merges
entries by option name and IP version. A non-nil `OptValue` replaces that
entry's value; a nil pointer sends `opt_value: null` and removes that
entry. Omitting the IP version selects version `4`, including for removal.
Omitting the outer field, sending `null`, or sending an empty list leaves
existing options unchanged. To remove all options, send a null value for
each stored name and version.

Creating options with null values leaves those entries absent. The exact
lowercase names `router` and `classless-static-route` accept an empty
string; ordinary names require a nonblank value or null.
Changes preserve the port's fixed address, MAC, security settings, and
device binding. Option additions, replacements, and removals update the
port's standard attributes once per request. An options-only request
that writes no changes leaves them unchanged. Deleting
the port removes its options. Reset removes client-created ports and their
options with the rest of the fixture state.

## Validate option inputs

Names accept at most 64 Unicode code points and ordinary values at most
255. Names and ordinary non-null values must be nonblank and contain at
most one line; a single trailing line separator is accepted. The exact
lowercase names `router` and `classless-static-route` also permit blank or
multiline values of at most 255 code points. Stored strings retain their
case, whitespace, and literal percent or plus characters.

Each entry requires `opt_name` and `opt_value` and accepts only the
optional `ip_version` field. Versions use Neutron's integer converter and
must resolve to `4` or `6`; for example, a JSON string `"4"` converts to
`4`, and a JSON number `4.9` truncates to `4`. Identical input dictionaries
are rejected before conversion. Schema validation failures return `400 InvalidInput`
in the `NeutronError` wrapper. An overflowing numeric version such as
`1e400` follows the native uncaught conversion error and returns a generic
`500 HTTPInternalServerError`. A rejected request leaves the port and its
address allocation unchanged.

## Repeated option keys

Use one entry per name and converted IP version in ordinary requests.
Distinct input dictionaries can resolve to the same key. On create this
returns `409 NeutronDbObjectDuplicateEntry` and leaves no new port or
address lease. Implicit default security-group initialization occurs before
option storage and can remain after that failure. Existing IP allocation
and port-security checks also precede option-storage errors.

Updates look up keys in the option set present at the start of the
request, even while applying entries in order. This produces the
following behavior for repeated keys:

| Initial value | Requested values in order | Result |
| --- | --- | --- |
| Absent | `a`, `b` | `409`, no changes |
| Absent | `a`, null | New value `a` remains |
| `a` | `b`, `c` | Value becomes `c` |
| `a` | null, `a` | Entry is deleted |
| `a` | null, `b` | `404 ObjectNotFound`, no changes |
| `a` | `b`, `a` | Value returns to `a`; revision increases once |

Identical raw dictionaries still fail the earlier duplicate validation.
SandStack's `409` and `404` diagnostics identify the option name and
version. Native database column diagnostics and internal option-row UUIDs
are not reproduced; the status, error type, and transaction outcome follow
the source behavior.

## Source and verification

The scenario uses neutron-lib
`5da6489a724035ee44107a2ef114e157c08bff62`'s
[extra DHCP option attributes](https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/api/definitions/extra_dhcp_opt.py)
and Neutron `e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5`'s
[option persistence](https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/db/extradhcpopt_db.py),
[object writes](https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/objects/base.py#L878-L945),
and [revision propagation](https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/services/revisions/revision_plugin.py#L76-L108).
The supported surface is port configuration through create, detail, list,
update, and deletion. DHCP packets and guest boot behavior are outside it.

Gophercloud tests exercise typed option extraction, changes on a port bound
to the fixture server, no-op updates, and deletion while preserving IP,
MAC, security groups, and binding data. HTTP checks cover validation and
transaction outcomes; application tests cover snapshot semantics, copies,
revision changes, and rollback. These checks use SandStack with expectations
derived from the pinned source; no reference OpenStack deployment was run.
String diagnostics use CPython 3.14.10 Unicode 16 printability independently
of the Go runtime. The generated property table retains its Unicode data
notice in `internal/platform/pythontext/UNICODE-LICENSE.txt`.
