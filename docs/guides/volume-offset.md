# Skip records in a detailed volume list

Use `Offset` in Gophercloud v2.15.0 `volumes.ListOpts` to skip matching
records before taking a page. Combine it with `Name`, `Status`, `Bootable`,
`Limit`, and `Sort: "id:asc"`. To fetch only that page, call `EachPage`
and return `false` from its callback after extracting the volumes.

SandStack first restricts results to the token's project and current filters,
then selects records after the marker, applies the chosen ordering, skips
the offset, and applies the limit. The default and explicit
[`sort=created_at:desc`](volume-newest.md) use creation time and ID descending;
[`sort=created_at:asc`](volume-oldest.md) uses both ascending;
`sort=id:asc` uses ascending ID order. A marker must still identify an owned
volume even when the offset would produce an empty page. A missing or
foreign marker returns `404`. Skipping all available records returns
`{"volumes":[]}` with no next link.

## Offset applies on every page

Cinder's next link retains the original offset and sets its marker to the
last returned volume. The next request skips the offset again after that
marker. Gophercloud follows the link without compensating for that skip.

For example, with `sort=id:asc` and matching IDs `a`, `b`, and `c`, `offset=1&limit=1`
returns `b`. Its next link has `marker=b&offset=1&limit=1`, which skips
`c` and returns an empty page. `AllPages` therefore returns only `b`.
Use ordinary [marker pagination](volume.md#page-through-the-detailed-volume-list)
without an offset to enumerate every matching record.

## Values and validation

An omitted offset is zero. A single raw `offset` accepts a decimal integer
from `0` through `2147483647`, inclusive. Optional signs, surrounding integer
whitespace, Unicode decimal digits, leading zeroes, and single underscores
between digits follow Python integer conversion. For example, `+1`, `00_1`,
and `١` each skip one record; negative zero skips none. These checks do not
claim parity with Python's configurable extreme digit-count limits.

Invalid values return `400` with a `badRequest` object containing code `400`
and one of these messages:

| Input | Message |
| --- | --- |
| Empty or non-integer text | `offset must be an integer` |
| Negative integer | `offset must be >= 0` |
| Integer above the maximum | `offset must be <= 2147483647` |

SandStack accepts one offset value per request; repeated offsets return
`400`. Native repeated-parameter cleanup is outside this supported subset.
Snapshot and backup lists apply the same offset rules; see
[microversioned list filters](volume-list-filters.md).

Authentication, query, and marker validation precede the
[project list failure](volume-list-fault.md). Rejected offsets leave that
failure pending. A valid empty result or zero-limit query consumes it.
Offset queries leave volume state and pending detail failures unchanged.

## Sources and verification

This scenario follows Cinder commit
`e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified as the latest
default-branch commit when implemented. See the
[offset parser](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L111-L117),
[integer validation](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/api_utils.py#L137-L152),
[oslo.utils 10.3.0 integer conversion](https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/strutils.py#L656-L693),
[database maximum](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/common/constants.py#L18),
[marker and offset pagination](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/common/sqlalchemyutils.py#L132-L179),
and [next-link parameters](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L258-L270).

Assembled-server tests use Gophercloud v2.15.0 to select one page and to
observe repeated skipping through `AllPages`, including marker and bootable
combinations. Raw HTTP checks cover numeric syntax, bounds, exact errors,
retained link parameters, and fault validation order. These are source-backed
checks against SandStack; no reference OpenStack deployment was run.
