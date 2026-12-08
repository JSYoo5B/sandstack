# Retry subnet selection before allocating a port

Use this SandStack control to test an explicit retry of a Neutron subnet
list before selecting a subnet for a port. Authenticate a Gophercloud
v2.15.0 Networking client with a project-scoped token and capture a
filtered, name-sorted baseline with
`subnets.List(client, options).AllPages(ctx)`.

Send `PUT` to
`/_sandstack/network/projects/{project_id}/subnets/unavailable-list` with
`X-SandStack-Admin-Token` set to the configured `SANDSTACK_ADMIN_TOKEN`.
The next valid `GET /network/v2.0/subnets` from that project returns `503`:

```json
{"NeutronError":{"type":"ServiceUnavailable","message":"The service is unavailable.","detail":""}}
```

The response has a request ID, `Cache-Control: no-store`, and no
`Retry-After`. Create a fresh `subnets.List(client, options)` pager and
retry. With unchanged resource state, the retry returns the same subnet
models and page order. Select a returned subnet ID in `ports.CreateOpts`
`FixedIPs` to allocate an address from that subnet. See
[subnet selection and allocation](network-subnets.md) and
[name-sorted selection](network-subnet-name-sort.md).
The default client returns the failure without an automatic retry; a
custom retry callback can change that.

## Scope and validation

The requesting token's project selects the pending failure. Other
projects leave it pending. A valid empty result consumes it, including a
query whose `project_id` filter names another project.

Authentication and query, filter, sort, and pagination validation precede
consumption. Existing subnet marker behavior remains unchanged: an
unknown or inaccessible marker is treated as omitted, even with a
positive limit. That valid request consumes the failure. A visible
subnet on a shared network can serve as an anchor, including when
current filters exclude it. With `limit=0` or an omitted limit, markers
are ignored. Case-insensitive `true` enables `page_reverse`; other
values select false. See [subnet pagination](network-subnets.md#page-through-the-subnet-list).

Subnet detail, quota reads, mutations, and internal IP allocation queries
leave the failure pending. The [network](network-list-fault.md) and
[port](port-list-fault.md) list failures are independent. Failed lists
change no subnets, addresses, revisions, or quota usage.

## Arm, cancel, and reset

Repeated `PUT` requests keep exactly one failure pending. Concurrent valid
subnet lists consume it once. `DELETE` on the same URL cancels it. Both
methods return `204` with an empty body and need no request body.
The project existence, administrator-header, and once-decoded path rules
match the [network list control](network-list-fault.md#arm-cancel-and-reset).

The [sandbox reset](reset.md) clears all pending subnet list failures.
Authenticate again after reset. The [request journal](requests.md)
records the subnet-list route, status, and distinct response request IDs,
while excluding queries and control paths.

## Source and verification

The error uses neutron-lib `5da6489a724035ee44107a2ef114e157c08bff62`
[ServiceUnavailable](https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L85-L87)
and its [HTTP mapping](https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/api/faults.py#L19-L24).
Neutron `e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5`
[serialization](https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/api/api_common.py#L486-L536)
preserves the original exception type. The one-shot control and its
consumption rules are SandStack's contract. Subnet
[object pagination](https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/objects/base.py#L132-L141)
uses a scoped marker lookup and accepts an absent result. Subnets inherit
[network RBAC visibility](https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/db/models_v2.py#L251-L258),
so sharing the parent network can make its subnet a visible anchor.

Gophercloud and HTTP tests compare the baseline with retry and allocate
a port from the selected subnet. They cover exact errors, validation
order, marker visibility, project and collection isolation, cancellation,
reset, encoded paths, administrator headers, and journal privacy.
Application tests cover pure-query independence, unchanged state and
quota usage, and concurrent one-shot consumption. These are source-backed
SandStack checks without a reference OpenStack deployment observation.
