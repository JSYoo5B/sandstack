# IP availability in the Networking sandbox

[Networking sandbox](network.md)

`GET /network/v2.0/network-ip-availabilities` and
`GET /network/v2.0/network-ip-availabilities/{network_id}` report how many
addresses of each network and subnet are allocated, as the Neutron
`network-ip-availability` extension does. See the [API definition], the
[counting queries], and the [policy].

```sh
curl -sS -H "X-Auth-Token: $ADMIN_TOKEN" \
  "http://127.0.0.1:8080/network/v2.0/network-ip-availabilities/$NETWORK_ID"
```

The response carries `network_id`, `network_name`, `tenant_id`, `project_id`,
`total_ips`, `used_ips`, and one `subnet_ip_availability` entry per subnet.
`total_ips` counts the addresses in the subnet's allocation pools, or in the
whole CIDR when it has none. IPv6 counts are exact JSON integers and can
exceed 64 bits, so decode them as arbitrary-precision numbers or text. `used_ips` counts port fixed addresses, including
router gateway, router interface, and floating IP ports. SandStack creates no
DHCP ports, so a DHCP-enabled network reports fewer used addresses than a
deployment with DHCP agents.

The `network-ip-availability-details` extension adds `ip_availability_details`
to each network and subnet entry, as the [details queries] do:

| Field | Counts |
| --- | --- |
| `total_ips_in_subnet` | The CIDR's addresses, less two for IPv4 |
| `total_ips_in_allocation_pool` | Addresses in the allocation pools, `0` without pools |
| `used_ips_in_subnet` | All fixed addresses |
| `used_ips_in_allocation_pool` | Fixed addresses inside a pool |

A network entry sums its subnet entries.

The list filters on `network_id`, `network_name`, `tenant_id`, `project_id`,
and `ip_version`, accepts `fields`, and
[sorts](network.md#sort-a-list) by `network_id`. An invalid `limit` returns
`400`. Unsorted entries are ordered by network ID.

`limit`, `marker`, and `page_reverse` page the list by network ID and add
`network_ip_availabilities_links`, as [Neutron's emulated
pagination](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L245-L281)
does. An unknown marker returns an empty page, and `marker` or `page_reverse`
without `limit` changes nothing.

The default `get_network_ip_availability` rule allows administrators and the
`service` role, which see the networks of all projects. Other callers receive
an empty list, and `404` when showing a network. An unknown network returns
`404 NetworkNotFound`.

[API definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/network_ip_availability.py
[counting queries]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/network_ip_availability_db.py#L53-L182
[details queries]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/network_ip_availability_details_db.py#L31-L228
[policy]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network_ip_availability.py#L23-L47
