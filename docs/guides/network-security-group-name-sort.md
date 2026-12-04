# Select a security group by name order

Use Gophercloud v2.15.0 `groups.ListOpts` with `SortKey: "name"`,
`SortDir: "asc"` or `"desc"`, and a positive `Limit`. Combine sorting
with the existing filters, including tags. Select a custom group from the
first page and assign it to a port using `ports.CreateOpts.SecurityGroups`.
Renaming that group changes its position in later lists while the port
retains the same group ID and the group's rules remain unchanged.

Name ordering is ascending or descending, followed by ID ascending in
both directions. Omitted sorting retains ID ascending, including internal
unpaged lists. Empty sort values are ignored. Otherwise supply exactly
one `sort_key=name` and one lowercase `sort_dir=asc` or `sort_dir=desc`.
Incomplete pairs, unsupported keys or directions, and multiple nonempty
pairs return `400 BadRequest` in the `NeutronError` wrapper. Native
multi-key sorting is outside this subset.

Positive-limit markers use current name and ID tuples independently of
other list filters. Missing or invisible markers are ignored, preserving
[security-group pagination](network-security-group-pagination.md).
Reverse windows preserve the requested presentation order. Page links
retain the original filters, sorting and repeated query values, and
follow the [network page links](network.md#page-links). Zero or omitted limits
remain unpaginated and ignore markers and reverse navigation.

The default group is initialized as before. This scenario changes no
reserved-name, sharing, ownership or port-binding rules. Use custom groups
for rename flows; the name `default` remains reserved. Sorted lists, port
creation and group renaming leave an armed
[network detail failure](network.md#fail-the-next-network-detail-read)
pending. The following parent-network detail read fails once and its
retry sees current state.

## Source and verification

The baseline is Neutron `67bc7d90880916d27afca40ac976fd6435888fdf`
and neutron-lib `e41f4032161fb41dcef9c751c015592ebe769734`, checked
against their latest default branches when added. Neutron's [group schema]
marks name sortable. The [sort parser] validates pairs, and the
[pagination helper] appends ascending ID. The [group collection] uses
object pagination; the [object pager] resolves markers through a
[scoped lookup] independently of list filters. The [query helper]
applies tuple windows and restores reverse results to presentation order.
The [name validator] reserves the default group name.

Real Gophercloud requests against SandStack cover both name directions,
equal-name ID ties, first-page selection, port assignment, rename, complete
group rules and metadata, and a pending parent-network failure followed by
retry. Raw HTTP checks cover empty names, reverse and filtered-out marker
windows, unknown markers, retained query values, unpaginated results and
unsupported syntax. Application tests cover default ID ordering, scoped
marker handling and current-name comparisons. These source-backed local
checks do not include a reference OpenStack deployment. Deterministic
string ordering does not claim universal database collation or SQL
NULL-name parity. The `sorting` extension remains unadvertised because
sorting is incomplete across networking resources.

[group schema]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/extensions/securitygroup.py#L215-L227
[sort parser]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L222-L254
[pagination helper]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
[group collection]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/securitygroups_db.py#L165-L199
[object pager]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/objects/base.py#L132-L141
[scoped lookup]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/objects/db/api.py#L24-L35
[query helper]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L297-L375
[name validator]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/extensions/securitygroup.py#L198-L203
