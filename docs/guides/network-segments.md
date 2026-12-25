# Network segments

SandStack keeps one record for each segment of a network. The records back the
`provider:*` and `segments` attributes of the network. The behavior follows the
[segment database plugin][db], the [ML2 segment handler][ml2], and the
[segment policies][policy].

| Request | Behavior |
| --- | --- |
| `GET /network/v2.0/segments` | Lists segments for administrators; other callers get an empty list. |
| `POST /network/v2.0/segments` | Adds a segment to a network and returns `201`. A `segments` body returns `400`, [`Bulk operation not supported`](network.md#create-several-resources-in-one-request). |
| `GET /network/v2.0/segments/{id}` | Shows one segment. |
| `PUT /network/v2.0/segments/{id}` | Changes `name` or `description`. |
| `DELETE /network/v2.0/segments/{id}` | Deletes the segment and returns `204`. |

A segment has `id`, `network_id`, `name`, `description`, `network_type`,
`physical_network`, `segmentation_id`, `created_at`, `updated_at`, and
`revision_number`. Writes accept `If-Match: revision_number=N`. Segments have
[no tags][tagging]: there is no `tags` attribute, tag filter, or
`/segments/{id}/tags` resource.

Creating a segment validates and reserves the provider values the way network
creation does, so the [provider network rules](network.md) apply. The network
keeps its MTU: a segment whose MTU is smaller is refused with `InvalidInput`.
Deleting a segment releases its segmentation ID. Deleting a network removes its
segments.

## Subnets on segments

A subnet takes `segment_id` on create and update, from any caller who [may
write the subnet](network-policy.md#rules), and the subnet list filters and
sorts by it. Only administrators see it in subnet responses.
The [subnet checks][ipam] require all subnets of a network to be on segments or
none of them; subnets with the `network:routed` service type are not counted.
The segment must belong to the subnet's network. An update can only associate
the single subnet of a network that has one segment. A segment with a subnet
cannot be deleted and answers `SegmentInUse`.

Subnets on a segment get [host routes to the subnets of the other
segments][routes] of the same IP version through their own gateway. The routes
follow subnet creation, deletion, gateway changes, and host route updates, and
raise the revision of a changed subnet. A request whose routes would exceed 20
answers `400 HostRoutesExhausted`; an update of the other subnets stops at the
first one over the limit. An automatic-address subnet on a segment cannot be
deleted while it holds the only address of a port.

## Addresses on routed networks

The only host, `sandstack`, is [mapped to every segment with a physical
network][mapping], as the OVN driver maps a chassis that bridges it. Segments
without one, such as Geneve segments, are unreachable.

A network with a subnet on a segment [picks the subnets of a port][candidates]
by the port's `binding:host_id`. Subnet service types still apply.

| Port request | Result |
| --- | --- |
| No host and no `fixed_ips` | The port has no address and `ip_allocation` is `deferred`. |
| `fixed_ips` is `[]` | `ip_allocation` is `none`. |
| `fixed_ips` without a host | Allocates from one segment; two segments answer `400 FixedIpsSubnetsNotOnSameSegment`. |
| Host `sandstack` | Allocates from the segments mapped to the host. |
| Any other host | `409 HostNotConnectedToAnySegment`. |

Setting `binding:host_id` on a deferred port [allocates its
addresses][binding]. Setting it on a port whose addresses the host cannot reach
answers `409 HostNotCompatibleWithFixedIps`. `ip_allocation` keeps the value
given when the port was created and is read only.

Nova [accepts a deferred or unaddressed port][nova] without fixed addresses and
binds it to the host, which allocates a deferred port's addresses. A server
whose port cannot work on the host goes to `ERROR`, and an interface attachment
of such a port answers `400`.

Router gateways and floating IPs have no host, so they take addresses from
subnets off segments unless the request names a subnet or address. A gateway
without such a subnet has no address, and a floating IP answers that the network
has no free address. A router interface names its subnet. Ports with the
`network:dhcp` owner follow the port rules above.

## Network adjacency

Networks report a read-only [`l2_adjacency`][adjacency], which is `false` when
the first subnet of the network is on a segment.

## Extensions

The extension list includes `segment`, `standard-attr-segment`,
`subnet-segmentid-writable`, `segments-peer-subnet-host-routes`,
`ip_allocation`, and `l2_adjacency`.

## Differences

SandStack does not publish segment inventories to Nova or Placement.

[adjacency]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/segments/plugin.py#L95-L107
[db]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/segments/db.py
[ipam]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py#L361-L408
[tagging]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/models/segment.py#L30-L70
[routes]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/segments/plugin.py#L585-L783
[ml2]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L2676-L2720
[policy]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/segment.py
[mapping]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/ovn/mech_driver/mech_driver.py#L1656-L1669
[candidates]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/subnet.py#L348-L525
[binding]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py#L713-L780
[nova]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L2555-L2574
