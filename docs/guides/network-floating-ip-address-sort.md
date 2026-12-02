# Select a floating IP by address order

Use Gophercloud v2.15.0 `floatingips.ListOpts` with
`SortKey: "floating_ip_address"`, `SortDir: "asc"` or `"desc"`, and a
positive `Limit`. Combine sorting with the existing filters, including
tags. Select an unassociated address from the first page and update its
`PortID` to associate it with an owned, routed port.

The supported address order is textual, followed by ID ascending in both
directions. For example, `203.0.113.10` precedes `203.0.113.3` ascending;
it follows it descending. Address sorting uses the canonical IPv4 string,
not numeric address order. Omitted sorting retains ID ascending.
Association changes no floating address or sort position.

Empty sort values are ignored. Otherwise supply exactly one
`sort_key=floating_ip_address` and one lowercase `sort_dir=asc` or
`sort_dir=desc`. Other keys, incomplete pairs, invalid directions and
multiple nonempty pairs return `400 BadRequest` in the `NeutronError`
wrapper. Native multi-key sorting is outside this subset. The existing
policy restricting explicitly requested addresses at creation is unchanged;
this scenario sorts automatically allocated addresses.

Positive-limit markers use the full address and ID tuple independently
of the other filters. Missing and private foreign markers remain ignored,
as described in [floating-IP pagination](network-floating-ips.md#filter-and-page-through-floating-ips).
Reverse windows preserve the requested presentation order. Links retain
sorting, filters and repeated query values. Zero or omitted limits remain
unpaginated and ignore markers and reverse navigation.

Sorted lists and association leave a scheduled
[floating-IP detail failure](network-floating-ips.md#fail-the-next-floating-ip-detail-read)
pending. One subsequent detail read fails and retry returns current
association metadata. Other candidate addresses remain unassociated.

## Source and verification

The baseline is Neutron `67bc7d90880916d27afca40ac976fd6435888fdf`
and neutron-lib `e41f4032161fb41dcef9c751c015592ebe769734`, checked
against their latest default branches when added. The [attribute schema]
marks the address sortable. The [storage model] uses a nonnullable SQL
string column. The [sort parser] validates pairs, and the [pagination
helper] appends ascending ID. The [collection path] uses object pagination
with the request context. The [query helper] applies tuple marker windows
and restores reverse results to presentation order.

Real Gophercloud requests against SandStack cover both directions,
textual-versus-numeric ordering, first-page selection, association,
complete metadata and independent detail503 followed by retry. Raw HTTP
checks cover reverse windows, excluded-filter and missing markers,
retained query values, unpaginated results and unsupported syntax.
Application tests cover tuple comparisons, default ordering and the
existing ignored-marker behavior. These source-backed local checks do
not include a reference OpenStack deployment. The ordering claim covers
canonical IPv4 strings and does not extend to IPv6 or universal database
collation parity. The `sorting` extension remains unadvertised because
sorting is incomplete across networking resources.

[attribute schema]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/l3.py#L106-L117
[storage model]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/models/l3.py#L73-L85
[sort parser]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L222-L254
[pagination helper]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
[collection path]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/l3_db.py#L1786-L1801
[query helper]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L297-L375
