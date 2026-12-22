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

## Access

Only `admin` and `service` read `binding:host_id`, `binding:profile`,
`binding:vif_type`, and `binding:vif_details`; other callers' ports omit them.
Setting `binding:host_id` needs `admin` or `service`, `binding:profile` needs
`service`, and `binding:vnic_type` is open to project members. See the
[policy rules] and [Networking policy](network-policy.md).

## Not supported

- Binding router, DHCP, or Floating IP ports, and binding subports of a trunk.
- Port `status` changes on binding.
- Unbinding the ports of a shelved server.
- The `binding-extended` extension.

[definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/portbindings.py#L171-L241
[ML2 plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L592-L629
[policy rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/port.py
