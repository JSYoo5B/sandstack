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
| `binding:vif_details` | `{"port_filter": true, "connectivity": "l2"}` for `ovs`, otherwise `{}`. |

`sandstack` is the only host that can bind a port. A `normal` port on it
reports `ovs`; any other host or VNIC type reports `binding_failed`.

A server sets `binding:host_id` to `sandstack` on its ports, both new and
given. Detaching the port or deleting the server clears the host of a port
that survives.

Port lists filter by `binding:host_id`.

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

Router interface and gateway ports are bound to `sandstack` when the router
takes them, as the [L3 agent] binds them, and report `ACTIVE` unless
`admin_state_up` is false. This also applies to a router that is
administratively down, whose ports an agent would leave alone. A floating IP's
own port is never bound and reports [`N/A`]. SandStack creates no DHCP ports.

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

## Not supported

- A failed binding during unshelve. A port whose `binding:vnic_type` changed
  while shelved reports `binding_failed`, and the server becomes `ACTIVE`.
- The `binding-extended` extension.

[definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/portbindings.py#L171-L241
[ML2 plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L592-L629
[L2 agent]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/rpc.py#L70-L80
[Shelve offload]: https://github.com/openstack/nova/blob/441df85828cd14d4de5aa8ab8a1b0b4e8c3a3f0e/nova/compute/manager.py#L7346-L7349
[binds them again]: https://github.com/openstack/nova/blob/441df85828cd14d4de5aa8ab8a1b0b4e8c3a3f0e/nova/compute/manager.py#L7500-L7505
[L3 agent]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/rpc/handlers/l3_rpc.py#L151-L185
[`N/A`]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1546-L1552
[Nova checks]: https://github.com/openstack/nova/blob/441df85828cd14d4de5aa8ab8a1b0b4e8c3a3f0e/nova/network/neutron.py#L266-L270
[policy rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/port.py
