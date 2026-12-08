# Fail the next network list request

Use this SandStack control to test an explicit retry of a Neutron network
list while preserving networks, sharing, and visibility. Authenticate a
Gophercloud v2.15.0 Networking client with a project-scoped token and obtain
a baseline with `networks.List(client, options).AllPages(ctx)`.

Send `PUT` to
`/_sandstack/network/projects/{project_id}/unavailable-list` with
`X-SandStack-Admin-Token` set to the configured `SANDSTACK_ADMIN_TOKEN`.
The next valid `GET /network/v2.0/networks` from that project returns
`503`, `Cache-Control: no-store`, and this JSON body:

```json
{"NeutronError":{"type":"ServiceUnavailable","message":"The service is unavailable.","detail":""}}
```

The response retains a request ID and has no `Retry-After` header. Create
a fresh `networks.List(client, options)` pager and call `AllPages` again.
With unchanged network state, the retry returns the same filtered and
paginated baseline. The default Gophercloud client returns this failure
without automatically retrying it; a custom retry callback can change that.
See [network filters](network.md#filter-the-network-list) and
[pagination](network.md#page-through-the-network-list).

## Scope and consumption

The requesting token's project selects the failure, independently of
network ownership or a `project_id` filter. Other projects leave it
pending. A valid empty-result list consumes it too.

Authentication, project scope, query parsing, filters, sorting, and paging
validation precede consumption. Invalid tokens or queries leave the
failure pending. With a positive `limit`, a missing or hidden marker
retains its ordinary `404` and does not consume the failure. With `limit=0` or an omitted limit, the existing list contract ignores
markers; that valid request consumes the failure. Unscoped requests retain
their ordinary read behavior and leave project faults pending.

Detail reads, mutations, quota reads, and internal network-selection
queries leave the list failure pending. The
[detail failure](network.md#fail-the-next-network-detail-read) is
independent: either can remain pending while the other is consumed.
Network creation or deletion does not clear a project list failure.
The [port list failure](port-list-fault.md) has separate state and can be
armed and consumed independently.

## Arm, cancel, and reset

Repeated `PUT` requests keep one failure pending. Concurrent valid list
requests consume it exactly once. `DELETE` on the same control URL cancels
it. Both methods return `204` with an empty body and are idempotent; no
request body is needed.

The project must exist. Unknown projects return `404` with `Project not
found` and a trailing newline. IDs are decoded once per path segment:
equivalent encoded IDs select the same project, while a double-encoded
ID remains unknown. Missing, incorrect, or repeated administrator token
headers return `401` before checking the target or changing state.

The [sandbox reset](reset.md) clears failures for all projects and restores
fixtures. Authenticate again after reset because it invalidates issued
tokens. The injected response and retry appear in the
[request journal](requests.md) with the list route, status, and distinct
request IDs; control paths and query values are not recorded there.

## Source and verification

The generic error follows neutron-lib
`5da6489a724035ee44107a2ef114e157c08bff62`
[ServiceUnavailable](https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L85-L87)
and its [HTTP mapping](https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/api/faults.py#L19-L24).
Neutron `e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5`
[translation](https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/pecan_wsgi/hooks/translation.py#L28-L39)
and [error serialization](https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/api/api_common.py#L486-L536)
preserve the original exception type. The scenario models this generic
`ServiceUnavailable` exception. The one-shot control and consumption rules
are SandStack's contract.

Assembled-server tests use Gophercloud to compare a filtered, paginated
baseline with an explicit retry. HTTP checks cover the exact error,
validation order, isolation, encoded IDs, administrator boundary,
cancellation, reset, and journal privacy. Application tests check pure
query independence, unchanged IDs and quotas, and concurrent one-shot
consumption. These are source-backed SandStack checks without a reference
OpenStack deployment observation.
