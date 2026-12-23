# Network segments

SandStack keeps one record for each segment of a network. The records back the
`provider:*` and `segments` attributes of the network. The behavior follows the
[segment database plugin][db], the [ML2 segment handler][ml2], and the
[segment policies][policy].

| Request | Behavior |
| --- | --- |
| `GET /network/v2.0/segments` | Lists segments for administrators; other callers get an empty list. |
| `POST /network/v2.0/segments` | Adds a segment to a network and returns `201`. |
| `GET /network/v2.0/segments/{id}` | Shows one segment. |
| `PUT /network/v2.0/segments/{id}` | Changes `name` or `description`. |
| `DELETE /network/v2.0/segments/{id}` | Deletes the segment and returns `204`. |

A segment has `id`, `network_id`, `name`, `description`, `network_type`,
`physical_network`, `segmentation_id`, `tags`, `created_at`, `updated_at`, and
`revision_number`. Writes accept `If-Match: revision_number=N`, and the tag
requests work under `/network/v2.0/segments/{id}/tags`.

Creating a segment validates and reserves the provider values the way network
creation does, so the [provider network rules](network.md) apply. The network
keeps its MTU: a segment whose MTU is smaller is refused with `InvalidInput`.
Deleting a segment releases its segmentation ID. Deleting a network removes its
segments.

## Subnets on segments

Administrators set `segment_id` when creating a subnet, change it with an
update, filter and sort the subnet list by it, and see it in subnet responses.
The [subnet checks][ipam] require all subnets of a network to be on segments or
none of them; subnets with the `network:routed` service type are not counted.
The segment must belong to the subnet's network. An update can only associate
the single subnet of a network that has one segment. A segment with a subnet
cannot be deleted and answers `SegmentInUse`.

Subnets on a segment get [host routes to the subnets of the other
segments][routes] of the same IP version through their own gateway. The routes
follow subnet creation, deletion, gateway changes, and host route updates.

## Differences

Ports receive fixed addresses the same way as on other networks: SandStack does
not defer the allocation until a port has a host or pick subnets by the host's
segment. For that reason the extension list omits `segment`,
`standard-attr-segment`, `subnet-segmentid-writable`, and
`segments-peer-subnet-host-routes`.

[db]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/segments/db.py
[ipam]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py#L361-L408
[routes]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/segments/plugin.py#L585-L783
[ml2]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L2676-L2720
[policy]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/segment.py
