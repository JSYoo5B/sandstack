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
Python decimal integer syntax supports signs, surrounding integer
whitespace, Unicode decimal digits and single underscores between digits.
Negative zero is zero. Malformed or negative limits return `400`, with
`Invalid input received: limit must be an integer` or
`Invalid input received: limit must be >= 0`, respectively. Configurable
extreme digit-count limits in a Python deployment are outside these claims.

SandStack accepts one value each for `name`, `status`, `image`, `flavor`,
`ip`, `changes-since`, `all_tenants`, `project_id`, `tenant_id`, `limit`
and `marker`, and from 2.66 `changes-before`. [Changes-since
polling](compute-changes-since.md) filters current update times without
changing creation-based ordering; see also the [changes-before
filter](compute-microversion-changes.md#changes-before-filter).
Repeated scalar values, custom sorting, offsets and other list
queries remain unsupported. The source-backed pagination checks exercise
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
