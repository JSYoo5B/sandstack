# Fail the next detailed volume list request

Use this SandStack control to test an explicit retry of a Cinder detailed
volume list without changing volumes. With a project-scoped Gophercloud
v2.15.0 Block Storage client, obtain a baseline using
`volumes.List(client, options).AllPages(ctx)`. Name and status filters and
`Limit: 1, Sort: "id:asc"` can exercise filtered pagination.

Send `PUT` to
`/_sandstack/volume/projects/{project_id}/unavailable-list` with
`X-SandStack-Admin-Token` set to the configured `SANDSTACK_ADMIN_TOKEN`.
The next valid detailed volume list for that project returns `503`,
`Content-Type: application/json`, and `Cache-Control: no-store`, with this
body and no `Retry-After` header:

```json
{"serviceUnavailable":{"code":503,"message":"Volume list is temporarily unavailable."}}
```

Construct a fresh `volumes.List(client, options)` pager and call `AllPages`
again to retry from the first page. With unchanged volume state, it returns
the same baseline. The default Gophercloud retry configuration returns the
error; a custom retry callback can change that behavior. See
[detailed list pagination](volume.md#page-through-the-detailed-volume-list)
for supported normal queries and ordering.

## Scope and validation

The target is the requesting token's project. The URL project must match
that token as for ordinary Block Storage requests. The control accepts any
configured [fixture project](identity.md#additional-fixtures), including
one with no volumes. Other projects' lists and
[image list failures](image-list-fault.md) are independent.

Authentication, API version, URL project, query, and marker validation
precede consumption. Rejected requests leave the failure pending. Unknown,
empty, and other projects' volume markers retain their ordinary `404`
response. A valid empty result or `limit=0` consumes the failure.

Volume detail and metadata reads, mutations, snapshot, backup, and transfer
requests, and internal volume lookups leave the list failure pending.
The [volume detail failure](volume.md#fail-the-next-volume-detail-read)
is independent. Neither fault changes volume state or the retained response
from a stale-detail control. Deleting a volume does not clear the project
list failure. Only the detailed volume list is supported by this control;
it does not add a summary volume list endpoint.

## Arm, cancel, and reset

Repeated `PUT` requests leave one failure pending, and concurrent valid
requests consume it once. `DELETE` cancels it. Both methods are idempotent
and return `204` with an empty body; no body is needed. Unknown projects
return `404` with `Project not found` followed by a newline. IDs are decoded
once per path segment: escaped equivalent IDs select the same project,
while double-escaped IDs are unknown. Missing, incorrect, or repeated
admin token headers return `401` before changing state.

The [sandbox reset](reset.md) clears pending failures for all projects and
restores fixture state. Authenticate again after reset because issued
tokens are invalidated too.

## Verification

The normal detailed list baseline follows Cinder commit
`e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified as the latest
default-branch commit when this control was added. See the
[Cinder detailed list controller](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/volumes.py#L154-L221)
and the [volume guide](volume.md) for normal list sources and limits.
The injection route and its error are SandStack's own contract.

Assembled-server tests use Gophercloud v2.15.0 to compare a filtered,
paginated baseline with a fresh retry after a single failure. Raw HTTP
checks cover the error shape, validation order, isolation, cancellation,
and reset. App tests check concurrent one-shot consumption and internal
lookup independence. These checks run against SandStack; no reference
OpenStack deployment was run for this scenario.
