# Fail the next port list request

Use this SandStack control to test an explicit retry of a Neutron port
list while preserving ports, addresses, security groups, and bindings.
Authenticate a Gophercloud v2.15.0 Networking client with a project-scoped
token and obtain a baseline with `ports.List(client, options).AllPages(ctx)`.

Send `PUT` to
`/_sandstack/network/projects/{project_id}/ports/unavailable-list` with
`X-SandStack-Admin-Token` set to the configured `SANDSTACK_ADMIN_TOKEN`.
The next valid `GET /network/v2.0/ports` from that project returns `503`:

```json
{"NeutronError":{"type":"ServiceUnavailable","message":"The service is unavailable.","detail":""}}
```

The response has a request ID, `Cache-Control: no-store`, and no
`Retry-After`. Create a fresh `ports.List(client, options)` pager and retry.
With unchanged resource state, the retry returns the same filtered,
sorted, paginated ports and fixed IPs. The default client returns the
failure without an automatic retry; a custom retry callback can change that.
See [port filtering and allocation](network-ports.md).

## Scope and validation

The requesting token's project selects the pending failure. Other
projects leave it pending. A valid empty result consumes it, including a
query whose `project_id` filter names another project.

Authentication and all query, fixed-IP filter, sort, and pagination
validation precede consumption. With a positive limit, a marker must
refer to a port of the requesting project or a port on a
[network it owns](network-policy.md#network-owner-access). Another project's
port on a network shared with it remains an invalid marker. Empty-owner gateway
and Floating IP ports are also invalid anchors for an ordinary project.
The resulting `404` preserves the pending failure. An owned marker may
remain valid when excluded by the current filters.

With `limit=0` or an omitted limit, markers retain their existing ignored
behavior and a valid request consumes the failure. `page_reverse` keeps
its ordinary parser: case-insensitive `true` enables it, while other
values select false.

Detail and quota reads, port mutations, internal device-port queries, and
Nova interface reads leave the failure pending. The
[network list failure](network-list-fault.md) is independent; both can be
armed and consumed separately. Failed list reads change no ports,
addresses, revisions, or quota usage.

## Arm, cancel, and reset

Repeated `PUT` requests keep exactly one failure pending. Concurrent valid
port lists consume it once. `DELETE` on the same URL cancels it. Both
methods return `204` with an empty body and need no request body.
The project existence, administrator-header, and once-decoded path rules
match the [network list control](network-list-fault.md#arm-cancel-and-reset).

The [sandbox reset](reset.md) clears network and port list failures for all
projects. Authenticate again after reset. The
[request journal](requests.md) records the port-list route, status, and
distinct response request IDs, while excluding queries and control paths.

## Source and verification

The error uses neutron-lib `5da6489a724035ee44107a2ef114e157c08bff62`
[ServiceUnavailable](https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L85-L87)
and its [HTTP mapping](https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/api/faults.py#L19-L24).
Neutron `e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5`
[serialization](https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/api/api_common.py#L486-L536)
preserves the original exception type. The one-shot control and its
consumption rules are SandStack's contract.

Gophercloud and HTTP tests compare a filtered, sorted page baseline with
retry, verify exact errors and validation order, and cover project and
collection isolation, cancellation, reset, encoded paths, administrator
headers, and journal privacy. Application tests cover pure-query
independence, port ownership of markers, unchanged leases and quotas, and
concurrent one-shot consumption. These are source-backed SandStack checks
without a reference OpenStack deployment observation.
