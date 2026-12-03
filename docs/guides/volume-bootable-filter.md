# Find bootable volumes

Use `Bootable: &bootable` in Gophercloud v2.15.0 `volumes.ListOpts` to
select the current bootable flag in the detailed volume list. A pointer to
`false` selects nonbootable volumes; omitting it leaves the flag unrestricted.
Combine it with `Name`, `Status`, `Limit`, and `Sort: "id:asc"`, then call
`volumes.List(client, options).AllPages(ctx)` to follow matching pages.
The token's project still bounds the results.

Use the existing [set-bootable action](volume.md#set-the-volume-bootable-flag)
to change a flag and relist. A volume leaving the selected set disappears
from subsequent lists; setting its flag back makes it eligible again.
Filtering does not change volume state, attachment, image metadata, or
the pending [detail failure](volume.md#fail-the-next-volume-detail-read).
The independent [list failure](volume-list-fault.md) still applies to valid
filtered requests and leaves ordinary filtering intact on retry.

## Cinder 3.0 query values

SandStack supports Block Storage API **3.0**. Its raw `bootable` query
conversion follows Cinder's pre-3.2 behavior:

| Raw value | Selected flag |
| --- | --- |
| Empty text, `false`, `False`, `FALSE` | `false` |
| Any other nonempty text | `true` |
| Parameter omitted | Either flag |

There is no trimming or general case normalization. For example, `0`,
`off`, `FaLsE`, and ` false ` all select bootable volumes. These values do
not cause a boolean validation error at API 3.0. The action body has its
own validation rules and does not use this query conversion.

The last repeated `bootable` value determines the selected flag. Pagination
links retain all original values in their original per-key order, so a
follow-up request selects the same flag. Other list parameters retain
their documented validation. Snapshot and backup lists ignore
`bootable` below API 3.31 and reject it from 3.31. From API 3.2 the volume
list uses strict boolean validation; see [microversioned list filters](volume-list-filters.md).

## Sources and verification

This scenario follows Cinder commit
`e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified as the latest
default-branch commit when implemented. The
[volume controller](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/volumes.py#L154-L213)
chooses strict conversion only from microversion 3.2. The
[boolean filter conversion](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/volume/api.py#L2345-L2414)
defines the older values and processes repeated parameters in order.
[Collection links](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L258-L270)
copy the original query parameters. WebOb 1.8.11's
[MultiDict assignment](https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/multidict.py#L94-L107)
and [ordered items](https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/multidict.py#L259-L266)
explain last-value filtering and repeated link values.

Assembled-server tests use Gophercloud v2.15.0 for both flag values,
filtered pagination, and mutation followed by relisting. Raw HTTP checks
cover query conversion, repeated values and links, project isolation, and
the unchanged limits on other list endpoints and microversions. These are
source-backed checks against SandStack; no reference OpenStack deployment
was run for this scenario.
