# Select the newest available volume

Detailed volume lists show newer volumes first by default. Set
`Sort: "created_at:desc"` in Gophercloud v2.15.0 `volumes.ListOpts`
to request that order explicitly. Combine it with `Name`, `Status: "available"`,
metadata or bootable filters, and `Limit: 1`. Use `EachPage` and stop after
the first callback to select one volume, or `AllPages` to enumerate matching
volumes in this order.

Ordering uses creation time descending, then ID descending when creation
times are equal. IDs alone do not indicate which volume was created later.
Updates and attachment changes do not change a volume's creation time.
For example, attaching the newest available volume changes it to `in-use`;
the same available-volume query then selects the next newest match.
Detaching makes the volume eligible again at its original position.

## Pagination and scope

The token's project and current filters still bound the results. A marker
must identify an owned volume, even when the filters exclude it. For this
sort, the next page contains older creation times, or lower IDs at the same
creation time. Unknown and other projects' markers return `404`.

An offset skips records after the marker in this tuple order, before the
limit. Next links retain `sort=created_at:desc` and all other supported
query parameters. As with [ordinary offset queries](volume-offset.md), an
offset is reapplied after the marker on every page; it is not a one-time
skip for an entire `AllPages` call. A full page has a next link, including
when its successor is empty.

Omitted sorting uses the same creation-time/ID descending order, while
explicit `sort=id:asc` uses ascending ID order. Next links keep an omitted
sort omitted. This volume default does not change the separately documented
snapshot and backup list subsets. Use [name ordering](volume-name-sort.md)
for `name:asc` and `name:desc`, or [oldest-first ordering](volume-oldest.md)
for `created_at:asc`. Other keys, multiple keys, and repeated sort
parameters remain outside the supported
subset and return `400`. This scenario does not add null creation times or
change the supported API microversion.

Query and marker validation precede the
[project list failure](volume-list-fault.md). Rejected sorts or markers
leave it pending. A valid sorted request consumes it and returns the normal
ordered data on retry. Sorting leaves volume state unchanged.

## Sources and verification

This scenario follows Cinder commit
`e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified as the latest
default-branch commit when implemented. See the
[sort parser](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L141-L187),
[unique ordering keys](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3158-L3229),
and [tuple marker comparisons](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/common/sqlalchemyutils.py#L132-L179).

Assembled-server tests use Gophercloud v2.15.0 to select the newest available
volume, page through results, and observe selection after attachment and
detachment. Raw HTTP checks cover links, excluded-filter markers, offset,
project bounds, and validation before a list failure. App tests inject equal
creation times and nonmonotonic IDs to verify the tie-breaker and default
ordering separately. API tests check omitted versus explicit order and
the shared parser's resource boundaries. Dedicated SDK tests compare
omitted order with reverse known creation order, explicit creation sort,
explicit ID sort, and a project-list failure followed by a fresh retry.
Raw HTTP tests check omitted-sort links, tuple markers excluded by filters,
and offset reapplication in that default order. These are source-backed checks against SandStack;
no reference Cinder deployment was run for this scenario.
