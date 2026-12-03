# Select available volumes in name order

Set `Sort: "name:asc"` or `"name:desc"` in Gophercloud v2.15.0
`volumes.ListOpts` to enumerate matching volumes by name. Authenticate
with the [Identity fixture](identity.md) and discover the Block Storage v3
client as in the [volume guide](volume.md).

```go
opts := volumes.ListOpts{
    Status: "available",
    Metadata: map[string]string{"pool": "name choice"},
    Sort: "name:asc", Limit: 1,
}
```

Use `AllPages` to enumerate the candidates, or `EachPage` and stop after
the first callback to select one. The token's project and current name,
status, bootable and metadata conditions still restrict the result.

Ascending name order is `(name ASC, created_at ASC, id ASC)`. Descending
reverses all three fields. Creation time breaks equal-name ties and ID
breaks equal-name/equal-time ties. A marker must identify an owned volume,
even when filters exclude it; subsequent pages use that volume's full
tuple. Unknown and foreign markers return `404`.

An offset skips matches after the marker in the chosen name order, before
the limit. Next links retain the name sort and all other supported query
parameters. As with [other volume offsets](volume-offset.md), each next
request applies the offset again. A full page exposes its last ID as a
marker, including when the next page is empty.

Attach the first available candidate through the existing
[Nova volume attachment flow](volume.md#read-the-attachment-state).
Its state changes to `in-use`, so a fresh available-volume list selects the
next candidate. Detaching restores eligibility at its original name and
creation-time position. Other volume metadata stays unchanged. These
operations and sorted lists leave a pending
[detail failure](volume.md#fail-the-next-volume-detail-read) on another
volume intact: one GET fails, then an explicit retry returns its baseline.

## Supported boundary and verification

The new explicit expressions are exactly `name:asc` and `name:desc` on the
volume detailed list at API 3.0. The omitted sort remains
[creation-time/ID descending](volume-newest.md), and explicit `id:asc`
keeps its existing behavior. Snapshot and backup lists accept name sorting from API 3.30 and
3.37; see [microversioned list filters](volume-list-filters.md). Multiple or repeated sort parameters, omitted name-sort
directions, and surrounding whitespace remain outside this expression
subset and return `400`.

The source-backed scenarios use nonnull lowercase ASCII names. SandStack
orders its names deterministically; native SQL backend collation for case,
Unicode, punctuation or trailing spaces, and native NULL-name ordering
are outside these compatibility claims.

The baseline is Cinder `e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`,
verified as the latest default-branch commit for this scenario. The
[volume controller] maps `name` to `display_name`; the [sort parser]
supplies the requested directions; [unique ordering keys] append
creation time and ID in the first direction; and [tuple pagination]
uses strict marker comparisons before offset and limit.

Gophercloud tests select paginated candidates in both directions, stop
at the first page, attach and detach the chosen volume, and check full
metadata and a pending detail failure. Raw HTTP tests check name/time
tuples through pages, offsets, excluded-filter and foreign markers,
unchanged omitted-sort behavior, and resource boundaries. Application
tests use a controlled clock and nonmonotonic IDs to check equal-time
ties, strict traversal, offsets and the existing internal order modes.
Run `go test ./...` to execute these source-backed checks against
SandStack. No reference Cinder deployment or database collation
comparison was run for this scenario.

[volume controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/volumes.py#L174-L177
[sort parser]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L141-L187
[unique ordering keys]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3158-L3229
[tuple pagination]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/common/sqlalchemyutils.py#L132-L179
