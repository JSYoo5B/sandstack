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
`created_at`, `updated_at`, and `revision_number`. Its status is `DOWN`
until a server holds the parent port [bound](network-port-binding.md) with
`vif_type` `ovs`; see [subport binding](#subport-binding). See [resource tags](network-tags.md) for `tags`.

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

While `admin_state_up` is false, adding subports, removing subports, and
deleting the trunk return `409 TrunkDisabled`.

## Port deletion

A port that a trunk uses cannot be deleted. `DELETE /network/v2.0/ports/{id}`
returns `409 PortInUseAsTrunkParent` or `409 PortInUseAsSubPort`, and removing
a router interface on such a port returns the same refusal.

## Bound parents

As with Neutron's Open vSwitch driver, a port with a `binding:host_id` cannot
become a parent (`409 ParentPortInUse`), and a trunk whose parent has one
cannot be deleted (`409 TrunkInUse`). Create the trunk before booting a server
with its parent port.

## Subport binding

While a server holds the parent port with `vif_type` `ovs`, the trunk is
`ACTIVE` and each subport is bound to the parent's host, as the
[Open vSwitch trunk driver] does: `device_owner` becomes `trunk:subport`,
`device_id` stays empty, and the status is `ACTIVE` unless `admin_state_up` is
false. Adding subports binds them at once.

A subport whose `binding:vnic_type` cannot bind puts the trunk in `ERROR`; the
subports of that attempt stay `DOWN`, and adding subports returns `409
TrunkInErrorState` until a removal or a new server binding clears it.

Removing a subport, or releasing the parent from its server, leaves the
subports' `binding:host_id` and `device_owner` in place and reports them
`DOWN`. Neutron does not unbind them either.

## Port details

The `trunk-details` extension adds `trunk_details` to a parent port. It holds
`trunk_id` and `sub_ports`, and each entry has `port_id`, `segmentation_type`,
`segmentation_id`, and `mac_address`. Other ports omit the attribute, and it
cannot be set. See the [port details definition].

## Lists

Lists accept `id`, `name`, `description`, `port_id`, `status`,
`admin_state_up`, `project_id`, `tenant_id`, `tags`, `tags-any`, `not-tags`,
`not-tags-any`, `fields`, `limit`, `marker`, `page_reverse`, and
`sort_key=name` with `sort_dir=asc` or `desc`. Other sort keys are not
supported. Other parameters return `400`.

## Access

A project sees its own trunks. `admin` and `service` see every project's
trunks. Creating, changing, and deleting a trunk, including both subport
actions, needs the `member` role in the owning project or `admin`, as the
[policy rules] declare. See [Networking policy](network-policy.md).

## Not supported

- Trunk quotas.
- The transient `BUILD` status, and `DEGRADED`.

[definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/trunk.py#L17-L115
[port details definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/trunk_details.py#L17-L57
[trunk plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/plugin.py
[validation rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/rules.py
[Open vSwitch trunk driver]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/rpc/server.py#L127-L193
[policy rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/trunk.py
