# Floating IP port forwarding in the Networking sandbox

[Networking sandbox](network.md)

The `floating-ip-port-forwarding` extension forwards one TCP or UDP port of a
floating IP to a port of an internal address. Gophercloud v2.15.0 serves it
through `openstack/networking/v2/extensions/layer3/portforwarding`. The
behavior follows the [definition], the [plugin], and the [policy rules].

| Request | Result |
| --- | --- |
| `GET /network/v2.0/floatingips/{id}/port_forwardings` | Lists the entries. |
| `POST /network/v2.0/floatingips/{id}/port_forwardings` | Creates an entry and returns `201`. |
| `GET /network/v2.0/floatingips/{id}/port_forwardings/{entry}` | Shows one entry. |
| `PUT /network/v2.0/floatingips/{id}/port_forwardings/{entry}` | Changes an entry. |
| `DELETE /network/v2.0/floatingips/{id}/port_forwardings/{entry}` | Deletes the entry and returns `204`. |

An entry reports `id`, `external_port`, `internal_port`,
`internal_ip_address`, `protocol`, `internal_port_id`, and `description`.
Create requires `internal_ip_address`, `protocol`, `internal_port_id`, and both
sides of the ports. `description` holds up to 1024 characters and defaults to
empty. Ports range from 1 to 65535 and `protocol` is one of `dccp`, `icmp`,
`ipv6-icmp`, `sctp`, `tcp`, or `udp`, in lower case.

## Port ranges

The `floating-ip-port-forwarding-port-ranges` extension adds
`external_port_range` and `internal_port_range`, written as `first:last` or one
port. The internal range is one port or as long as the external range. A single
port given with a range replaces it. An entry always reports both ranges.
`external_port` and `internal_port` appear when their range holds one port;
otherwise reads omit them and the create response reports `null`. Gophercloud
v2.15.0 has no fields for the ranges.

As in Neutron, these requests fail with `500`: a create that names neither
attribute of one side, a range sent as a JSON number, and changing the internal
address of an entry with an internal range. Updating an entry also returns `400`
when another entry of the same floating IP and protocol has a range on the same
side.

## Conflicts

| Case | Response |
| --- | --- |
| The floating IP is associated with a port | `409 FloatingIPPortAlreadyAssociated` |
| Associating or deleting a floating IP that has entries | `409 FipInUseByPortForwarding` |
| External ports or internal sockets overlap another entry | `400 BadRequest` |
| The internal address is not on the internal port | `400 BadRequest` |
| The floating network is not reachable from the internal subnet | `400 BadRequest` |
| Removing the router interface that serves an entry | `409 RouterInterfaceInUseByFloatingIP` |

The internal port may have a floating IP of its own, which stays associated.
Neutron refuses that port only behind a [distributed router], which the emulated
OVN router service does not provide.

[distributed router]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/portforwarding/pf_plugin.py#L352-L372

## Effect on the floating IP and port

The first entry sets the floating IP's `router_id` and the last removal clears
it. SandStack reports the floating IP `ACTIVE` while it has entries, as an L3
agent does. Each change advances the revision of the floating IP and of the
internal port. Deleting the internal port deletes its entries. Replacing the
port's fixed addresses deletes the entries of removed addresses, unless no IPv4
address remains.

## Floating IP responses

A floating IP reports `port_forwardings`, an array with the `id`,
`external_port`, `internal_port`, `internal_ip_address`, `protocol`, and
`internal_port_id` of each entry, as the `expose-port-forwarding-in-fip` and
`floating-ip-port-forwarding-detail` extensions declare. Gophercloud v2.15.0
floating IP results have no field for it.

## Lists

Lists accept the filters `id`, `external_port`, `protocol`,
`internal_port_id`, `external_port_range`, and `description`. Other attributes
return the [refused filter](network.md#refused-list-filters) error, as
[neutron-lib marks them](https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/fip_pf_port_range.py).
Gophercloud v2.15.0 still offers `InternalPort` and `InternalIPAddress`. Lists
also take `fields`, `limit`, `marker`, `page_reverse`, and
`sort_key` with `sort_dir`. `sort_key` takes `id` or `protocol`;
`external_port`, `external_port_range`, and `internal_port_id` return `400` as
in Neutron. Next and
previous links are in `port_forwardings_links`. Gophercloud v2.15.0 reads
`port_forwarding_links`, so its pager stops after the first limited page.

## Access

The floating IP's project and `admin` can use the entries. Creating, changing,
and deleting need the `member` role and reading needs `reader`, as the
[policy rules] declare. Another project's floating IP is not found, except that
a create returns `403`.

## Bulk create

A `{"port_forwardings":[...]}` body creates several entries and returns `201`
with the collection in request order. Items may be wrapped in
`port_forwarding`. Every item is validated and authorized first, and an empty
list returns `400 HTTPBadRequest`, `Resources required`. The entries are then
created one by one. If one fails, the earlier ones are deleted and its
single-create error is returned, as in [Neutron's emulated bulk
creation][emulated bulk]. The items of the response also carry `floatingip_id`,
`floating_ip_address`, `router_id`, `created_at`, `updated_at`, and
`revision_number`, which no other response has.

[definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/floating_ip_port_forwarding.py
[plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/portforwarding/pf_plugin.py
[policy rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/floatingip_port_forwarding.py
[emulated bulk]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L402-L436
