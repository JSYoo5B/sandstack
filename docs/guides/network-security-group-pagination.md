# Select a security group from paged results

Use Gophercloud v2.15.0 `groups.ListOpts.Limit` and `Marker` to page
through owned security groups. The default order is ID ascending;
[name sorting](network-security-group-name-sort.md) selects another order. Existing name,
description, stateful, owner and tag filters continue to apply. The SDK
follows `security_groups_links` next URLs. Select a group from the first
page and pass its ID in `ports.CreateOpts.SecurityGroups` to bind a port
to that group. Group metadata updates appear in subsequent pages without
changing the port's assigned group.

A positive `limit` enables pagination. A visible marker anchors the list
even when other filters exclude that group. Unknown and invisible markers
are ignored: the request returns the first matching page with `200`.
A raw `page_reverse=true` query returns the preceding window, or the last
window without a valid marker. Both directions preserve the requested presentation order.
The pinned SDK has no `PageReverse` field for groups.

Zero or omitted limits return all matches and ignore markers and reverse
navigation. Negative, noninteger or repeated limits, repeated markers,
and repeated reverse flags return `400 BadRequest` in the `NeutronError`
wrapper. Name sorting is available through the separately documented name-sorting
options.

Nonempty pages include absolute next and previous links when matches
remain in those directions. The links retain filters and repeated query
values. Empty and unpaginated responses omit `security_groups_links`.
This preserves SandStack's existing pagination subset: link presence is
based on actual remaining matches, rather than native helper behavior
that can emit a successor for a final full page.

Listing ensures the project's default group exists before selecting a
page. Repeated paged lists retain the same default group and rules.
Ports with omitted security groups continue to bind the default group.
The scope remains owned, unshared groups; native security-group sharing
is outside this scenario.

Paged lists, port creation and group metadata updates leave an armed
[parent-network detail failure](network.md#fail-the-next-network-detail-read)
pending. The next network detail read fails once, and retry sees current
state. This scenario adds no security-group detail-failure control.

## Source and verification

The source baseline is Neutron
`67bc7d90880916d27afca40ac976fd6435888fdf` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, checked against their
latest default branches when added. The [security-group list] ensures the
default group and uses object pagination. The [pagination helper] appends
ID ascending. The [object pager] resolves markers separately from list
filters through a [scoped lookup] that returns no object for missing or
invisible IDs. The [query helper] applies marker windows and restores
reverse results to presentation order. The [link helper] retains query
parameters.

Real Gophercloud requests against SandStack cover full pages, first-page
selection, explicit port assignment, full group rules, metadata updates,
filtered-out and unknown markers, and independent parent-network failure
followed by retry. Raw HTTP checks cover forward/reverse windows, retained
query values, empty/unpaginated responses, invalid options and ordinary
authentication. Application tests cover default-group stability, ignored
invisible markers and detached rule snapshots. These source-backed
local checks do not include a reference OpenStack deployment. See [rule pagination](network-security-rule-pagination.md) for the separate
owned-group scenario and the policy-filtering limits that keep the
`pagination` extension unadvertised.

[security-group list]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/securitygroups_db.py#L165-L199
[pagination helper]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
[object pager]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/objects/base.py#L132-L141
[scoped lookup]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/objects/db/api.py#L24-L35
[query helper]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L297-L375
[link helper]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L126-L145
