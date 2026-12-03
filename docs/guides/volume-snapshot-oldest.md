# Select the oldest snapshot for a new volume

Set Gophercloud v2.15.0 `snapshots.ListOpts.Sort` to `"created_at:asc"`
with `Status: "available"`, the existing name selector and a positive
`Limit`. Select the first returned snapshot, pass its ID as
`volumes.CreateOpts.SnapshotID`, then complete volume creation using the
existing [snapshot restore flow](volume-sources.md#create-a-volume-from-a-snapshot).
The new volume retains its selected snapshot reference and source size
according to the existing creation contract.

Both summary and detail lists order by creation time ascending, then ID
ascending for equal creation times. Their existing fields and extended
detail attributes remain unchanged. The omitted sort still selects the
[newest-first default](volume-snapshots.md#filter-and-page-through-the-detailed-snapshot-list).
Explicit ID and descending creation orders retain their current behavior.
Creation-time sorting is supported from Cinder 3.0. Snapshot name sorting
needs 3.30; see [sorting and offsets](volume-list-filters.md#sorting-and-offsets).
See [oldest backup selection](volume-backup-oldest.md) for the separate
backup restore flow.

A marker anchors the full creation-time/ID tuple independently of current
filters, but must identify an owned snapshot. Unknown or foreign markers
return `404`, including with `limit=0`. A full positive page retains the
existing successor-link behavior even when its successor is empty. Next
URLs preserve `sort=created_at:asc`, filters and limit. Offset remains
unsupported on snapshot lists.

Sorted lists and internal snapshot-to-volume creation leave a scheduled
[snapshot detail failure](volume-snapshots.md#fail-the-next-snapshot-detail-read)
pending. One subsequent snapshot GET fails; retry sees the unchanged
snapshot metadata. Existing source-volume detail controls remain separate.

## Source and verification

The baseline is Cinder `e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`,
checked against the latest default branch when added. Both list views
share the [snapshot controller]; its later name-translation gate does not
restrict creation-time sorting. The [snapshot query] delegates to the
[shared normalizer], which appends ID using the first requested direction.
The [pagination helper] applies strict tuple comparisons. Existing base
projections follow the [snapshot views], with the already implemented
extended detail attributes retained.

Real Gophercloud requests against SandStack cover oldest-first pages,
actual first-page selection, volume creation from the chosen snapshot,
size and provenance, complete snapshot metadata and independent
snapshot503 followed by retry. Raw HTTP checks cover both list views,
projection fields, retained sort links, filtered-out markers, default/ID
orders, zero-limit marker validation and unsupported syntax. Application
tests cover controlled-clock ID ties, scoped tuple windows, detached
metadata and internal clone lookup with a pending detail failure. These
source-backed local checks do not include a reference OpenStack deployment.

[snapshot controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/snapshots.py#L122-L181
[snapshot query]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L4025-L4075
[shared normalizer]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3158-L3229
[pagination helper]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/common/sqlalchemyutils.py#L143-L179
[snapshot views]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/views/snapshots.py#L28-L62
