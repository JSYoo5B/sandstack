# Select a router by name order

Use Gophercloud v2.15.0 `routers.ListOpts` with `SortKey: "name"`,
`SortDir: "asc"` or `"desc"`, and a positive `Limit`. Combine sorting
with the existing router filters, including tags. Select a router from
the first page, then attach an owned IPv4 subnet using
`routers.AddInterface`. The resulting interface port identifies the
selected router and subnet. Renaming a router changes its subsequent
list position without changing its interface.

Sorting uses name ascending or descending, followed by ID ascending in
both directions. Omitted sorting retains ID ascending. Empty sort values
are ignored. Otherwise supply exactly one `sort_key=name` and one
lowercase `sort_dir=asc` or `sort_dir=desc`. Incomplete pairs, other keys
or directions, and multiple nonempty pairs return `400 BadRequest` in
the `NeutronError` wrapper. Native multi-key sorting is outside this subset.

Positive-limit pages use the marker's current name and ID tuple even when
other filters exclude that router. Unknown and private foreign markers
return `404 RouterNotFound`, preserving existing visibility rules.
Reverse windows retain the requested presentation order. Next and
previous URLs retain the original filters, sorting and repeated query
values. Zero or omitted limits remain unpaginated and ignore markers.
See [router pagination](network-routers.md#page-through-the-router-list).

Router lists, interface operations and renames leave an armed
[network detail failure](network.md#fail-the-next-network-detail-read)
pending. The next parent-network detail read fails once, and its retry
returns current state. This scenario adds no router detail-failure control.

## Source and verification

The source baseline is Neutron
`67bc7d90880916d27afca40ac976fd6435888fdf` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, checked against their
latest default branches when added. The [router definition] marks name
sortable; the [sort parser] validates pairs and the [pagination helper]
appends ascending ID. The [router list] resolves a marker before
collection filtering. Its [lookup] produces RouterNotFound when the
scoped router is absent, and the [marker helper] runs only for a positive
limit. The [query helper] applies tuple windows and restores reverse
results to the requested presentation order. Existing interface behavior
follows the [interface dispatch] and [subnet prerequisites].

Real Gophercloud requests against SandStack cover both directions,
equal-name ID ties, first-page selection, interface attachment and removal,
rename, full router metadata, and independent parent-network detail503
followed by retry. Raw HTTP checks cover empty names, reverse windows,
filtered-out markers, retained query parameters, unpaginated lists and
unsupported sorting syntax. Application tests cover scoped marker errors
and tuple comparisons. These source-backed local checks do not include
a reference OpenStack deployment. Deterministic string ordering does not
claim universal database collation or SQL NULL-name parity. The `sorting`
extension remains unadvertised because sorting is incomplete across
networking resources.

[router definition]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/l3.py#L63-L75
[sort parser]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L222-L254
[pagination helper]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
[router list]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/l3_db.py#L687-L700
[lookup]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/l3_db.py#L228-L235
[marker helper]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/utils.py#L119-L135
[query helper]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L297-L375
[interface dispatch]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/l3_db.py#L982-L1004
[subnet prerequisites]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/l3_db.py#L914-L919
