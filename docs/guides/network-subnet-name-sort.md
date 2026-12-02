# Select a subnet by name order

Use Gophercloud v2.15.0 `subnets.ListOpts` with `SortKey: "name"`,
`SortDir: "asc"` or `"desc"`, and a positive `Limit`. Combine these
options with `NetworkID` or the existing subnet filters. Select a subnet
from the first page, then pass its ID in `ports.CreateOpts.FixedIPs` to
allocate an address from that subnet. Renaming a subnet changes its
position in subsequent lists without changing its addresses or ports.

Sorting uses name ascending or descending, followed by ID ascending in
both directions. The default remains ID ascending. Empty sort values are
ignored. Otherwise supply exactly one `sort_key=name` and one lowercase
`sort_dir=asc` or `sort_dir=desc`. Incomplete pairs, other keys or
directions, and multiple nonempty pairs return `400 BadRequest` in the
`NeutronError` wrapper. Native multi-key sorting is outside this subset.

A positive-limit marker uses the current name and ID tuple, independently
of other list filters. An unknown or invisible subnet marker is ignored:
forward paging starts at the first window, and reverse paging starts at
the last window. This differs from network pagination's missing-marker
error. Reverse pages preserve the requested presentation order. Next and
previous URLs retain sorting, filters, and repeated query values. Zero or
omitted limits remain unpaginated and ignore the marker. See
[subnet pagination](network-subnets.md#page-through-the-subnet-list).

Subnet listing, port allocation, and subnet renaming leave an armed
[parent-network detail failure](network.md#fail-the-next-network-detail-read)
pending. The following network detail read fails once and its retry
returns the unchanged parent network. There is no subnet detail-failure
control in this scenario.

## Source and verification

The source baseline is Neutron
`67bc7d90880916d27afca40ac976fd6435888fdf` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, checked against the latest
default branches when added. The [subnet definition] marks name sortable.
The [sort parser] validates key/direction pairs and the [pagination helper]
appends ascending ID. The [subnet collection] uses object pagination;
its [pager] resolves a marker through a [scoped lookup] that returns no
object for a missing or invisible ID. The [query helper] applies tuple
windows and restores reverse results to the requested display order.

Real Gophercloud requests against SandStack cover both directions,
equal-name ties, paginated first selection, explicit port allocation,
rename, complete subnet metadata, and an independent parent-network
failure followed by retry. Raw HTTP checks cover empty names, reverse
windows, filtered-out and unknown markers, retained query values,
unpaginated lists, and unsupported sorting syntax. Application tests
cover invisible markers and tuple comparisons. These source-backed local
checks do not include a reference OpenStack deployment. Deterministic
string ordering does not claim universal database collation or SQL
NULL-name parity. The `sorting` extension remains unadvertised because
other networking resources still lack sorting.

[subnet definition]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/subnet.py#L34-L47
[sort parser]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L222-L254
[pagination helper]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
[subnet collection]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/db_base_plugin_common.py#L317-L327
[pager]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/objects/base.py#L132-L141
[scoped lookup]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/objects/db/api.py#L24-L35
[query helper]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L297-L375
