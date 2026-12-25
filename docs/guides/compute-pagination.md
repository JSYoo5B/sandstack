# Page through hosted Nova servers

Use `Limit` and `Marker` in Gophercloud v2.15.0 `servers.ListOpts` to
enumerate a project's servers. Authenticate with the [Identity fixture](identity.md)
and discover the Compute v2 client as in the [Compute guide](compute.md).

```go
opts := servers.ListOpts{
    Name: "^paged-node$", Status: "ACTIVE", Limit: 1,
}
pages, err := servers.List(client, opts).AllPages(ctx)
```

`servers.List` reads detailed records. `servers.ListSimple` uses the same
options for basic records containing only ID, name and links. `AllPages`
follows each view's `servers_links` without changing the query. Use
`EachPage` and stop after the first callback to select just one record.
The existing name and status conditions still apply, and every returned
server belongs to the requesting project unless an administrator lists
[all projects](compute-policy.md#list-servers-in-all-projects).

## Order, markers, and links

The hosted-instance tuple is `(created_at DESC, UUID ASC)`: newer servers
come first, with ascending public UUIDs for equal creation timestamps.
Markers use the same strict comparison. A visible marker excluded by the
current name or status condition still anchors the next page.

Native Nova resolves markers independently of the requesting project.
SandStack likewise accepts a currently stored server from another project
as a marker, while returning only the requesting project's matching
servers after that tuple. The marker does not grant access to that other
server. A nonempty unknown marker returns `400` with a `badRequest` fault
whose message is `marker [ID] not found`. An empty marker acts as omitted.
Marker lookup precedes zero-limit handling, so an unknown nonempty marker
still fails when `limit=0`.
When [flavor selection](compute-flavor-filter.md) is supplied, its lookup
precedes marker handling: an unknown flavor returns an empty list before
the marker is resolved. Known flavors retain the marker rules above.

A positive page that fills its effective limit includes an absolute `next`
link, even if the following page is empty. The link uses the last returned
UUID as its marker and retains the other query values. Basic links stay on
`/servers`, detailed links on `/servers/detail`. Project-qualified and
projectless URL forms retain their corresponding paths, including the
`/compute/v2.1` service prefix.

## Limits and supported scope

The default and maximum page size are 1,000. Larger positive limits cap to
1,000, including values beyond a machine integer's range. A raw zero limit
returns `{"servers":[]}` without a next link; Gophercloud omits a
zero-valued `ListOpts.Limit`, so use raw HTTP to request zero explicitly.
Each `limit` value must be ASCII digits. An empty value returns `400`
`Invalid input for query parameters limit. Value: . '' should be non-empty`,
and any other returns `400` `Invalid input for query parameters limit.
Value: {value}. '{value}' does not match '^[0-9]*$'`, both before the policy
check. See the [Nova server list query schema].

[Changes-since
polling](compute-changes-since.md) filters current update times without
changing the order; see also the [changes-before
filter](compute-microversion-changes.md#changes-before-filter). Offsets
are ignored.

## Query parameters

A parameter outside the Nova query schema of the request's microversion is
ignored below 2.75. From 2.75 it returns `400` `'{name}' does not match any of
the regexes: '^_'`, or `'{name}', '{name}' do not match ...` with the names
sorted. A name starting with `_` returns `400` `Invalid filter field: {name}.`
at every microversion. A repeated parameter applies its last value, repeated `status`
values select any of them, and every value must be valid. Nova collects the
`vm_state` and the `task_state` values of all requested statuses and matches
them apart, so `status=REBOOT&status=SHUTOFF` also returns an `ACTIVE` server
without a task. A status value is
one Nova derives from `vm_state` and `task_state`, so `confirming_resize` and
`unknown` are invalid, and `password` selects an `ACTIVE` server whose
password is being updated. A next link keeps
one value of each repeated parameter, the greatest, as Nova does.

`sort_key` and `sort_dir` may repeat. The keys default to `created_at`, the
directions to `desc`, and missing directions take the first one. Ties are
ordered by ascending UUID. With several keys and fewer directions, Nova gives
the second key `asc`. Keys that Nova ignores are dropped, and only a token
passing `context_is_admin` may sort by `host` or `node`. Text is compared
byte by byte. See the [Nova server list], [Nova server list query schema], and
[Nova sort defaults].

A token passing `os_compute_api:servers:allow_all_filters` has every schema
filter applied; other filters are ignored for other tokens. See the
[Nova filter names] and [Nova column matching].

| Filter | Match |
| --- | --- |
| `uuid`, `host`, `image_ref` | Exact value; every placed server's host is `sandstack` |
| `display_name` | Same as `name`; the one appearing later in the query wins |
| `node`, `display_description`, `locked_by`, `root_device_name` | Regular expression; a server without the value never matches |
| `kernel_id`, `ramdisk_id` | Regular expression against the image ID, or an empty value without one |
| `config_drive` | Regular expression against `True` or an empty value |
| `access_ip_v4`, `access_ip_v6` | Regular expression; a server without the address never matches |
| `auto_disk_config` | Regular expression against `0` or `1` |
| `launch_index` | Regular expression against the server's index in its create request |
| `reservation_id` | Regular expression |
| `description` | Accepted and ignored, as Nova has no such column |

With `ip` or `ip6`, a nonempty `uuid` adds that server to a nonempty set of
address matches instead of narrowing it. An invalid `launch_index` expression
matches nothing. An empty regular expression, including `name=`, returns
`400` `Invalid input for query parameters name. Value: . '' is not a 'regex'`
with the parameter's name. SandStack gives the same answer to an expression of
more than 10,000 characters and operators, where `[ab]{1000}` counts as 1,000
because repetitions are written out. Nova has no such limit.

## Deleted servers

A token with all filters lists only deleted servers with `deleted=true` or
`status=DELETED`; `status=DELETED` returns `403` for other tokens. Without a
`deleted` filter, `changes-since` and `changes-before` lists include the
servers deleted in that window, for every token, within the project scope. A
deletion sets `updated` to its time. Other lists show only live servers, and
`GET /servers/{id}` of a deleted server returns `404`. A marker may name a
deleted server.

A [soft-deleted server](compute-servers.md#soft-deletion) counts as deleted in
these lists, so `status=SOFT_DELETED` alone returns nothing and
`deleted=true&status=SOFT_DELETED` finds it. For a token with all filters, any
nonempty `soft_deleted` value, even `False`, adds soft-deleted servers to a
list of live servers, and an empty one takes them out of a `deleted=true` list,
as the [Nova deleted filter] tests the text for truth.

A deleted server has status `DELETED`, `OS-EXT-STS:vm_state` `deleted`, no
task state, `OS-EXT-STS:power_state` `0`, and `OS-SRV-USG:terminated_at`. It
has no addresses, security groups, metadata, tags, attached volumes, fault, or
lock reason, and keeps its flavor, image, host, and other attributes. Deleted
servers stay listed until [reset](reset.md). See the [Nova server list] and
[Nova deleted filter].

The source-backed pagination checks exercise The source-backed pagination checks exercise
hosted `ACTIVE` instances. Native build-request and cell0 aggregation,
cross-cell failures, and markers for deleted or archived instances are
outside this subset. Lists use current records; this does not provide
snapshot pagination across concurrent changes.

Both list forms leave [detail failures](compute-faults.md#fail-the-next-detail-read)
and [retained detail responses](compute-faults.md#make-a-detail-read-stale)
untouched. Paged detailed reads show the live model even while GET retains
an earlier response. A pending detail failure is still consumed by its
next GET, followed by the ordinary retained or current response.

## Source and verification

The baseline is Nova `20e4cd8ba54b624cddadc720573483972b8ff528`,
verified as the latest default-branch commit for this scenario. The
[server controller] supplies the creation-time sort; [instance sort
context] appends ascending UUIDs and resolves markers under elevated
context. The [limit parser] and [configured default] define page sizes;
[cross-cell iteration] resolves markers before queries; and the [page
link builder] defines full-page links. The [marker error mapping] defines
the `400` explanation.

Gophercloud tests traverse basic and detailed one-item pages, start after
a middle marker, retain each projection and full successful metadata,
and leave a detail failure for its GET. Raw HTTP tests check both URL
forms, exact link paths and queries, owned filtered-out and foreign
markers without foreign rows, zero and large limits, empty markers,
integer syntax and exact errors. Application tests inject equal
timestamps and IDs to check the UUID tie, strict traversal, detached
records, global marker scope and live-list versus stale/fault detail
independence. Run `go test ./...` to execute these source-backed checks
against SandStack. No reference Nova deployment was run for this scenario.

[server controller]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/servers.py#L321-L350
[instance sort context]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/instance_list.py#L27-L87
[limit parser]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L200-L241
[configured default]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/conf/api.py#L219-L225
[cross-cell iteration]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/multi_cell_list.py#L252-L265
[page link builder]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L367-L445
[marker error mapping]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/servers.py#L351-L353

[Nova server list]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L192-L366
[Nova server list query schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L596-L733
[Nova sort defaults]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/utils.py#L52-L128
[Nova deleted filter]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1739-L1762
[Nova filter names]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3265-L3332
[Nova column matching]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1826-L1838
