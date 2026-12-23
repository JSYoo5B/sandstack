# Select the oldest available volume

Set `Sort: "created_at:asc"` in Gophercloud v2.15.0 `volumes.ListOpts`
with `Status: "available"`, the existing name/metadata/bootable selectors,
and `Limit: 1`. Stop `EachPage` after its first callback to choose the
oldest matching volume, or use `AllPages` to enumerate the ordered set.
Attach the selected volume to a server through Nova. It then leaves the
available-volume result set; detaching makes it eligible again at its
original position.

Ordering is creation time ascending, followed by ID ascending for equal
creation times. Updates, attachments and detachments preserve creation
time. Omitted sorting retains the separately documented
[newest-first default](volume-newest.md); explicit ID and name orders
retain their existing behavior. The explicit volume expression
`created_at:asc` is supported at the Cinder3.0 boundary. See
[oldest snapshot selection](volume-snapshot-oldest.md) for the separate
snapshot flow; backup sorting retains its documented subset.

## Pagination and independent failures

Markers use the full creation-time/ID tuple even when current filters
exclude the marker. A following page contains strictly later
creation times, or higher IDs at the same creation time. Another
project's volume is a usable marker; unknown markers return `404`. Zero limits still validate the marker
before returning no rows.

Offsets skip records after marker selection and before limiting, and are
reapplied on every page as described in [offset queries](volume-offset.md).
Next URLs retain `sort=created_at:asc` and other supported query values.
A full page has a successor link even when its successor is empty.
Invalid sorts and markers leave the existing
[project list failure](volume-list-fault.md) pending; a valid list consumes
it and retry returns the ordered data.

Sorted lists and internal attachment operations also leave a scheduled
[volume detail failure](volume.md#fail-the-next-volume-detail-read)
pending. After attachment and detachment, one detail read fails and retry
returns the current available volume and preserved other metadata.

## Source and verification

The baseline is Cinder `e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`,
checked against the latest default branch when added. The [sort parser]
accepts the expression and the [normalizer] appends missing ID using the
first requested direction. The [query pipeline] resolves the marker
independently of filters, and the [pagination helper] applies strict tuple
comparisons and offset before limiting.

Real Gophercloud requests against SandStack cover oldest-first pages,
actual first-page selection, Nova attachment and detachment, changed
available candidates, full metadata, and preserved detail503 followed by
retry. Raw HTTP checks cover page links, excluded-filter markers, offset,
foreign/unknown marker errors, rejected options and independent list503.
Application tests cover controlled equal-clock ID ties, strict tuple
windows, offset, defaults and independent detail/list failures. Existing
newest-first and resource-specific sort tests remain in place. These
source-backed local checks do not include a reference OpenStack deployment.

[sort parser]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L141-L187
[normalizer]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3158-L3229
[query pipeline]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L2990-L3016
[pagination helper]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/common/sqlalchemyutils.py#L143-L179
