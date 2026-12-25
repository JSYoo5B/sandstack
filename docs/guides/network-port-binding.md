# Port binding in the Networking sandbox

[Networking sandbox](network.md)

The `binding` extension reports where a port is plugged in. Gophercloud
v2.15.0 serves it through
`openstack/networking/v2/extensions/portsbinding`. The behavior follows the
[definition], the [ML2 plugin], and the [policy rules].

| Attribute | Value |
| --- | --- |
| `binding:host_id` | Empty until the port is bound. |
| `binding:vnic_type` | `normal` unless set to another Neutron VNIC type. |
| `binding:profile` | The stored object, `{}` by default. |
| `binding:vif_type` | `unbound`, `ovs`, or `binding_failed`. |
| `binding:vif_details` | The [details](#vif-details) for `ovs`, otherwise `{}`. |

`sandstack` is the only host that can bind a port. A `normal` port on it
reports `ovs`; any other host or VNIC type reports `binding_failed`.

A server sets `binding:host_id` to `sandstack` on its ports, both new and
given. Detaching the port or deleting the server clears the host of a port
that survives.

Port lists filter by `binding:host_id`.

## VIF details

A port bound to `sandstack` reports what the [OVN driver] stores:

```json
{"port_filter": true, "connectivity": "l2", "ovs_create_tap": true,
 "bridge_name": "br-int", "datapath_type": "system", "bound_drivers": {"0": "ovn"}}
```

`bridge_name` and `datapath_type` come from the host. SandStack reports the
default bridge and the datapath type of a kernel Open vSwitch. `bound_drivers`,
the mechanism driver of each [binding level], is absent from the `vif_details`
of [the port's bindings](#several-bindings-of-one-port). A trunk's subport
reports `{}`.

[OVN driver]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/mech_driver.py#L1474-L1492
[binding level]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L964-L968

## Server moves

[Shelve offload] clears the host of the server's ports, which keep their
`device_id` and `device_owner` and report `unbound` and `DOWN`. Unshelve
[binds them again]. Resize leaves the binding alone, as do cold migration, live
migration, and evacuation, which fail for lack of a second host.

## Status

A server's port is `ACTIVE` while its `binding:vif_type` is `ovs` and its
`admin_state_up` is true. Other server ports and unbound ports are `DOWN`,
including a port that only has `binding:host_id` set and no device. The status
changes at once: SandStack does not show the `BUILD` state of an [L2 agent].

## Router and floating IP ports

A router gateway port is bound to `sandstack`, where OVN [schedules the
gateway]. A router interface port is [never bound]: it keeps the binding it had,
so one that SandStack creates has an empty `binding:host_id` and the
`binding:vif_type` `unbound`. Both report `ACTIVE` unless `admin_state_up` is
false, also on a router that is administratively down. A floating IP's own port
is never bound and reports [`N/A`]. SandStack creates no DHCP ports.

[schedules the gateway]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/ovn_l3/plugin.py#L320-L336
[never bound]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/mech_driver.py#L1555-L1570

## Failed binding

A given port fails when it already reports `binding_failed` or does so after
the server binds it, as [Nova checks].

- Server create: the server goes to `ERROR` with `Build of instance <id>
  aborted: Failed to allocate the network(s), not rescheduling.`, and the given
  ports are released.
- Interface attach: `500` naming `PortBindingFailed_Remote`. A port that
  already failed stays unattached; one that fails on this binding stays attached
  and is deleted with the server.

Nova would instead find no valid host for an SR-IOV `binding:vnic_type`;
SandStack treats it like any other failed binding.

## Access

Only `admin` and `service` read `binding:host_id`, `binding:profile`,
`binding:vif_type`, and `binding:vif_details`; other callers' ports omit them.
Setting `binding:host_id` needs `admin` or `service`, `binding:profile` needs
`service`, and `binding:vnic_type` is open to project members. See the
[policy rules] and [Networking policy](network-policy.md).

A port update that gives another `binding:vnic_type` while the port reports a
`binding:vif_type` other than `unbound`, including `binding_failed`, answers
`409 PortInUse` and changes nothing, even when the same request clears
`binding:host_id`, as [Neutron validates the update].

[Neutron validates the update]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L1968-L1990

## Several bindings of one port

The `binding-extended` extension serves the bindings of a port below
`/v2.0/ports/{port_id}/bindings`. Gophercloud v2.15.0 has no client for it.

| Request | Success | Allowed |
| --- | --- | --- |
| `GET /bindings`, `GET /bindings/{host}` | `200` | `admin`, `service` |
| `POST /bindings` | `201` | `service` |
| `PUT /bindings/{host}` | `200` | `admin` |
| `DELETE /bindings/{host}` | `204` | `service` |
| `PUT /bindings/{host}/activate` | `200`, the binding without a `binding` key | `service` |

A binding has `host`, `vif_type`, `vnic_type`, `status`, `profile`, and
`vif_details`. A create needs `host`, and `vnic_type` and `profile` are optional.
An update without `profile` clears it. Lists filter by `host`, `vif_type`,
`vnic_type`, and `status`, and accept `fields` and `limit`. No attribute sorts, and
a `marker` with a `limit` returns `500`. Only ports whose `device_owner` starts with
`compute:` or `manila:` have this API; others return `400 BadRequest`. Refused
reads by other callers return an empty list or `404`. A port outside the
project and its networks returns `404 PortNotFound` without `admin` or `service`. See the [binding
definition], the [binding rules], and the [binding operations].

At most one binding is `ACTIVE`, the one the port's `binding:` attributes
report. An unbound port has an `ACTIVE` binding with an empty `host`.

- Creating a binding beside an `ACTIVE` one makes it `INACTIVE` and binds it at
  once. OVN binds a port only on a host with an OVN controller agent, as its
  [host lookup] shows, so any host other than `sandstack` returns
  `500 PortBindingError` and stores nothing. A VNIC type other than `normal` fails
  the same way.
- Activating a binding turns the previous one `INACTIVE` with `vif_type`
  `unbound`. Neither is bound again, so activating the previous binding later
  leaves the port `unbound` until its next update.
- Updating the `ACTIVE` binding binds it again. A failure returns
  `500 PortBindingError` and leaves `binding_failed`. An `INACTIVE` binding keeps
  its `vif_type`. Updating one that is `unbound` returns `500`, since the binding
  that Neutron [builds for it] names no port.
- Deleting the `ACTIVE` binding removes the `binding:` attributes from the port,
  and updates of the port return `404 PortNotFound` until a create adds an
  `ACTIVE` binding. A server that detaches a given port or is deleted meanwhile
  cannot [clear the port], which keeps its `device_id` and `device_owner`. A
  shelve offload leaves the port as it is, and an
  [unshelve](compute-shelve.md) then fails.
- An existing host returns `409 PortBindingAlreadyExists`, an active one
  `409 PortBindingAlreadyActive`, and an unknown one `404 PortBindingNotFound`.

Creating a binding on a missing port returns `500`, as does an update by a caller
without `admin`, for which Neutron's default rule finds no project, and an
activation with a body. A server operation that binds a port to `sandstack`
replaces an `INACTIVE` binding there.

## Not supported

- A failed binding during unshelve. A port whose `binding:vnic_type` changed
  while shelved reports `binding_failed`, and the server becomes `ACTIVE`.

[binding definition]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/portbindings_extended.py
[binding rules]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/policies/port_bindings.py
[binding operations]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L2776-L3018
[host lookup]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/mech_driver.py#L1389-L1397
[clear the port]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L629-L698
[builds for it]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L720-L741
[definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/portbindings.py#L171-L241
[ML2 plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L592-L629
[L2 agent]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/rpc.py#L70-L80
[Shelve offload]: https://github.com/openstack/nova/blob/441df85828cd14d4de5aa8ab8a1b0b4e8c3a3f0e/nova/compute/manager.py#L7346-L7349
[binds them again]: https://github.com/openstack/nova/blob/441df85828cd14d4de5aa8ab8a1b0b4e8c3a3f0e/nova/compute/manager.py#L7500-L7505
[`N/A`]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1546-L1552
[Nova checks]: https://github.com/openstack/nova/blob/441df85828cd14d4de5aa8ab8a1b0b4e8c3a3f0e/nova/network/neutron.py#L266-L270
[policy rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/port.py
