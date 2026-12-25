# Trunks in the Networking sandbox

[Networking sandbox](network.md)

The `trunk` extension groups a parent port with subports that carry VLAN tags.
Gophercloud v2.15.0 serves it through
`openstack/networking/v2/extensions/trunks`. The behavior follows the
[definition], the [trunk plugin], its [validation rules], and the
[policy rules].

| Request | Result |
| --- | --- |
| `GET /network/v2.0/trunks` | Lists the visible trunks. |
| `POST /network/v2.0/trunks` | Creates a trunk and returns `201`. |
| `GET /network/v2.0/trunks/{id}` | Shows one trunk. |
| `PUT /network/v2.0/trunks/{id}` | Changes `name`, `description`, or `admin_state_up`. |
| `DELETE /network/v2.0/trunks/{id}` | Deletes the trunk, keeps its ports, and returns `204`. |
| `GET /network/v2.0/trunks/{id}/get_subports` | Returns `{"sub_ports": [...]}`. |
| `PUT /network/v2.0/trunks/{id}/add_subports` | Adds subports and returns the trunk without a `trunk` wrapper. |
| `PUT /network/v2.0/trunks/{id}/remove_subports` | Removes subports and returns the trunk without a `trunk` wrapper. |

A trunk reports `id`, `name`, `description`, `port_id`, `status`,
`admin_state_up`, `project_id`, `tenant_id`, `sub_ports`, `tags`,
`created_at`, `updated_at`, and `revision_number`. See
[trunk status](#trunk-status) for `status` and
[resource tags](network-tags.md) for `tags`. A create or update that names
`tags`, `created_at`, `updated_at`, or `revision_number` returns `400`.

## Subports

A subport entry carries `port_id`, `segmentation_type`, and
`segmentation_id`. The only segmentation type is `vlan`, with IDs from 1 to
4094. `inherit` takes the type and ID of the subport's network, so it succeeds
only for a VLAN network. A trunk holds up to 128 subports.

| Case | Response |
| --- | --- |
| The parent port already has a trunk | `409 ParentPortInUse` |
| A subport is the parent of its trunk or of another trunk | `409 ParentPortInUse` |
| A port is already a subport | `409 TrunkPortInUse` |
| A subport has a `device_id` | `409 PortInUse` |
| A subport's network MTU exceeds the parent's | `409 SubPortMtuGreaterThanTrunkPortMtu` |
| A segmentation is used twice on a trunk | `409 DuplicateSubPort` |
| A port does not exist or is not visible | `404 PortNotFound` |
| A removed port is not a subport | `404 SubPortNotFound` |
| More than 128 subports | `400 TooManySubPorts` |
| A subport entry is malformed in an action | `400 InvalidInput` |
| An action has no body or no `sub_ports` | `500 HTTPInternalServerError` |

A refused request changes nothing.

A port that the caller cannot see answers `404 PortNotFound` even when it is the
parent of another project's trunk, since [Neutron's query scope] hides that
trunk. Subports belong to no project, so a port that is a subport anywhere
answers `409 TrunkPortInUse`.

While `admin_state_up` is false, adding subports, removing subports, and
deleting the trunk return `409 TrunkDisabled`.

## Port deletion

A port that a trunk uses cannot be deleted. `DELETE /network/v2.0/ports/{id}`
returns `409 PortInUseAsTrunkParent` or `409 PortInUseAsSubPort`, and removing
a router interface on such a port returns the same refusal.

## Bound parents

As with Neutron's [OVN trunk driver], a parent port can be trunked, and its
trunk deleted, whether or not it has a `binding:host_id`, a server, or a
router. A subport is refused when it has a `device_id`, not when it only has a
host.

## Trunk status

A trunk becomes `ACTIVE` when it is created, including on an unbound parent.
Releasing the parent from its host makes it `DOWN`, and the parent becoming
`ACTIVE` makes it `ACTIVE` again.

`add_subports` and `remove_subports` answer with `DOWN`, and a later read shows
`ACTIVE`. A request with an empty `sub_ports` list leaves the trunk `DOWN`.

Each status change raises `revision_number`, and the subports themselves do
not. A new trunk therefore reports `1`, and adding or removing subports raises
it once in the response and once more in a later read. See the
[subport actions].

A parent with `binding:vnic_type` `direct`, `direct-physical`, `macvtap`, or
`baremetal` is left to hardware outside OVN: the trunk stays `DOWN` and its
subports are not changed when they are attached.

## Subport binding

Attaching a subport sets its `device_owner` to `trunk:subport`, its
`binding:vif_type` to `ovs`, and `parent_name` and `tag` in its
`binding:profile`. `device_id` and `binding:host_id` are not changed. The
subport is `ACTIVE` while a server or router holds the parent port and
`admin_state_up` is true on the subport, and `DOWN` otherwise.

Removing a subport or deleting the trunk clears `device_owner` and the two
profile keys and keeps `binding:host_id`. The subport becomes `DOWN`, and one
without a host reports `unbound` again.

## Port details

The `trunk-details` extension adds `trunk_details` to a parent port. It holds
`trunk_id` and `sub_ports`, and each entry has `port_id`, `segmentation_type`,
`segmentation_id`, and `mac_address`. Other ports omit the attribute, and it
cannot be set. See the [port details definition].

## Lists

Lists accept `id`, `name`, `description`, `port_id`, `status`,
`admin_state_up`, `project_id`, `tenant_id`, `tags`, `tags-any`, `not-tags`,
`not-tags-any`, `fields`, `limit`, `marker`, `page_reverse`, and
[sort pairs](network.md#sort-a-list). Other parameters return `400`.

## Access

A project sees its own trunks. `admin` and `service` see every project's
trunks. Creating, changing, and deleting a trunk, including both subport
actions, needs the `member` role in the owning project or `admin`, as the
[policy rules] declare. See [Networking policy](network-policy.md).

## Quota

Neutron [registers a `trunk` quota][trunk quota registration] without an option
of its own, so it takes `default_quota` and is unlimited (`-1`). After an
administrator sets a limit through the
[quota API](network-quotas.md#administer-quotas), a create that would exceed
it returns `409 OverQuota` with `Quota exceeded for resources: ['trunk'].`
The check follows the request body and [policy checks][create order] and
precedes the port checks. Subports are not counted.

## Not supported

- The `BUILD`, `ERROR`, and `DEGRADED` statuses.

[subport actions]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/trunk/plugin.py#L342-L457
[definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/trunk.py#L17-L115
[port details definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/trunk_details.py#L17-L57
[trunk plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/plugin.py
[validation rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/rules.py
[Neutron's query scope]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/utils.py#L172-L191
[OVN trunk driver]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/drivers/ovn/trunk_driver.py
[trunk quota registration]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/trunk.py#L26-L36
[create order]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L473-L512
[policy rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/trunk.py
