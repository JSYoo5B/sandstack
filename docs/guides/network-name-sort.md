# Select a network by name order

Use Gophercloud v2.15.0 `networks.ListOpts` with `SortKey: "name"`,
`SortDir: "asc"` or `"desc"`, and a positive `Limit` to select a network
from name-ordered pages before creating a subnet and port on it. Combine
sorting with the existing network filters, including tags. Renaming a
network changes its position in subsequent lists.

The supported order is name ascending or descending, followed by ID
ascending in both directions. Omitted sorting retains ID ascending.
Empty sort values are ignored; otherwise supply exactly one `sort_key=name`
and one lowercase `sort_dir=asc` or `sort_dir=desc`. Other keys, incomplete
pairs, and multiple nonempty sorting pairs return `400 BadRequest` in the
`NeutronError` wrapper. This is a subset of native multi-key sorting.

Positive-limit pages use the marker's complete name and ID tuple, even
when a visible marker does not match the list filters. Private foreign
markers remain hidden. Reverse pages return the preceding window in the
requested presentation order. The `networks_links` next and previous
URLs retain the original filters and sorting parameters. A zero or omitted
limit remains unpaginated and ignores the marker, as described in
[network pagination](network.md#page-through-the-network-list).

Lists use current metadata and do not consume a scheduled
[network detail failure](network.md#fail-the-next-network-detail-read).
Creating a subnet or port and renaming the selected network also leave
that failure pending. The next detail read fails once; its retry returns
the current network.

## Source and verification

The scenario uses Neutron `67bc7d90880916d27afca40ac976fd6435888fdf`
and neutron-lib `e41f4032161fb41dcef9c751c015592ebe769734`, checked
against their latest default branches when added. The [query hook]
installs requested sorts before the [pagination helper] appends ascending
ID. The [network definition] marks name sortable. The [sort parser]
ignores empty values and validates paired directions. The [query helper]
implements marker windows and reverse presentation; the [link builder]
retains query parameters.

Real Gophercloud requests against SandStack cover both directions,
equal-name ID ties, paginated selection, subnet and port creation, rename,
and a pending detail failure followed by retry. Raw HTTP checks cover
reverse windows, filtered-out markers, empty names, retained repeated
query values, unpaginated marker handling, and rejected sort options.
Application tests cover visibility and complete tuple comparisons. These
are source-backed local checks without a reference OpenStack deployment.
Names use deterministic string ordering; no universal database collation
or SQL NULL-name parity is claimed. The `sorting` extension remains
unadvertised because sorting is incomplete across networking resources.

[query hook]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/pecan_wsgi/hooks/query_parameters.py#L100-L110
[pagination helper]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
[network definition]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/network.py#L41-L53
[sort parser]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L222-L254
[query helper]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L297-L375
[link builder]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L126-L145
