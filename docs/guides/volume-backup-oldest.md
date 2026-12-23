# Select the oldest backup for restore

Use `Sort: "created_at:asc"` with Gophercloud v2.15.0 backup list options,
`Status: "available"`, an owned source `VolumeID`, and a positive `Limit`.
Summary and detail pages order by creation time ascending, followed by ID
ascending at equal creation times. Select the first backup and
[restore it](volume-backups.md#restore-a-backup) into an existing suitably
sized available target, then finish restore using the existing control.

Summary responses retain only ID, name and links; detailed responses
retain their existing full fields. Omitted sorting keeps the newest-first
default, and explicit descending creation or ascending ID sorting remain
available. Other and multiple keys follow the
[sort keys](volume-list-filters.md#sorting-and-offsets) rules. Name sorting needs 3.37; see [sorting and
offsets](volume-list-filters.md#sorting-and-offsets) for name order and
offsets.

A marker uses the complete creation-time/ID tuple independently of current
filters, but must identify a backup the request can read: an owned one for a member,
any project's for an administrator. Unknown and unreadable markers
return `404`, including with a zero limit. Full positive pages retain the
existing successor-link behavior, and next URLs preserve sort and filters.
This scenario covers normally created backups with non-NULL creation
timestamps; it does not claim universal database NULL ordering.

Listing order uses `CreatedAt`. The `DataTimestamp` ordering used to select
incremental parents remains unchanged. Sorting the backup list neither
changes backup lineage nor chooses a different parent for future backups.

A scheduled source-volume
[detail failure](volume.md#fail-the-next-volume-detail-read) remains pending
through backup listing and restore. One source detail request fails and
retry returns current metadata. There is no backup detail-failure control
in this scenario.

## Source and verification

The baseline is Cinder `e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`,
checked against the latest default branch when added. The [controller]
passes sort options to both list views. The [project query] uses the
[shared normalizer] that appends ID using the first direction. Existing
incremental [parent selection] orders data time separately. The inherited
[timestamp mixin] permits NULL values, which are outside this ordering
scenario's claim.

Real Gophercloud requests against SandStack cover both list views,
oldest-first pages, actual first-page selection, restore into an existing
target, completed states and source-volume503 followed by retry. Raw HTTP
checks cover summary/detail projections, sort retention in links,
filtered-out markers, explicit default/ID orders, zero-limit marker
validation and unsupported syntax. Application tests cover controlled-clock
ID ties, scoped tuple windows, restore/fault independence and separation
from data-time lineage. These source-backed local checks do not include a
reference OpenStack deployment.

[controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/backups.py#L101-L139
[project query]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L6480-L6501
[shared normalizer]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3158-L3229
[parent selection]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L6543-L6577
[timestamp mixin]: https://github.com/openstack/oslo.db/blob/261ec85ee92276e0e76f1db9c845535e0d73fbf5/oslo_db/sqlalchemy/models.py#L128-L130
