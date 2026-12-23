# Select snapshots from one source volume

Set Gophercloud v2.15.0 `snapshots.ListOpts.VolumeID` to an owned source
volume's ID. Both `snapshots.List` and `ListDetail` combine this selector
with name, status, sorting and pagination. Select an available snapshot
from the filtered pages and use its ID to
[create a new volume](volume-sources.md#create-a-volume-from-a-snapshot).
The existing size, image provenance and requested metadata contract applies.

`volume_id` compares the stored snapshot source reference directly. It
performs no volume lookup, UUID validation, URL extraction, trimming or
operator parsing. An unknown, empty or foreign volume ID returns `200`
with an empty snapshot array. Omission leaves the source unrestricted.
The SDK omits an empty string; use raw `volume_id=` to request that empty
selector. URI and operator-looking operands remain literal query values.
Database collation and padding equivalence are outside this scenario's
claim.

Repeated raw `volume_id` parameters use the last value. Next links retain
all original values in order, rather than collapsing them, along with
the other supported query fields. Other keys follow
[repeated parameters](volume-list-filters.md#repeated-parameters). A visible owned marker from another source still anchors
the selected tuple before filtering. Unknown snapshot markers, and foreign ones
for a member,
return `404`, even when the source filter matches no rows or the limit
is zero.

A snapshot's and source volume's independent detail503 controls remain
pending across filtered lists and internal snapshot-to-volume creation.
Each subsequent detail request fails once; each retry returns current
metadata. The selector changes no snapshot, source volume or visibility.

## Source and verification

The baseline is Cinder `e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`,
checked against the latest default branch when added. The [allowed filters]
include `volume_id` at API3.0. The [exact query] collects scalar filters
into a dictionary, retaining the final repeated value, and applies exact
conditions with AND. The [service scope] keeps project isolation. The
[link builder] copies raw request parameters and replaces only the marker;
WebOb1.8.11 [ordered items] preserves repeated pairs.

Real Gophercloud requests against SandStack cover two owned source volumes,
filtered summary/detail pages, omitted/unknown source selection, actual
first-page selection and derived-volume creation, full metadata and
provenance, and both detail503 controls followed by retries. Raw HTTP
checks cover repeated LAST selection with original page queries, literal
and empty operands, foreign-private exclusion, name conjunction and a
marker from another source. Application tests cover exact conjunctions,
scoped markers, paging and internal clone lookup. These source-backed
local checks do not include a reference OpenStack deployment.

[allowed filters]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/snapshots.py#L79-L106
[exact query]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3917-L3931
[service scope]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/volume/api.py#L726-L749
[link builder]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L258-L270
[ordered items]: https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/multidict.py#L259-L266
