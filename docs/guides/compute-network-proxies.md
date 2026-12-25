# Networking proxies in the Compute sandbox

[Compute sandbox](compute.md)

Nova keeps a few URLs that forward to Networking, for clients that predate
direct Neutron calls. SandStack serves them from the same state as its
[Networking service](network.md). They stop at microversion `2.35`: a later
version returns `404`.

| Request | Response |
| --- | --- |
| `GET /os-networks`, `GET /os-networks/{id}` | `200` with each network's `id` and `label`; the other fields are `null`, and administrators see the extra `null` fields. |
| `GET /os-tenant-networks`, `GET /os-tenant-networks/{id}` | `200` with `id`, `label`, and the string `"None"` as `cidr`. |
| `GET /os-floating-ip-pools` | `200` with the external networks by name. |
| `GET /os-floating-ips`, `GET /os-floating-ips/{id}` | `200` with `id`, `ip`, `pool`, `fixed_ip`, and `instance_id`. |
| `POST /os-floating-ips` | `200` with a floating IP from `pool`, `public` by default. |
| `DELETE /os-floating-ips/{id}` | `202`, whether or not the address is associated. |

The floating IP list holds the token project's addresses, also for an
administrator. See the Nova [networks], [tenant networks],
[floating IP pools], and [floating IPs] controllers.

A query parameter on a `GET` here, or on an `os-baremetal-nodes` read, gets
`500` naming `KeyError`, because Nova gives these routes an empty query schema.
`os-floating-ip-pools` ignores it. See [Nova query validation].

## Associate an address with a server

The `addFloatingIp` and `removeFloatingIp` server actions are served up to
`2.43` and return `202`. `addFloatingIp` takes `address` and an optional
`fixed_address`; without one it uses the server's first IPv4 address. The
server needs a port, such as one from the
[interface attachment](compute-servers.md#attach-and-detach-interfaces) calls, and its subnet needs a
router to the external network, as described in
[Networking floating IPs](network-floating-ips.md). The seeded server has no
port, so `addFloatingIp` returns `400`
`Instance network is not ready yet` until one is attached.

An unreachable subnet or an already associated fixed address returns `400`,
an unknown address `404`. A `SHELVED_OFFLOADED` server has no availability
zone, by which [Nova finds the
port](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L2725-L2741),
so `addFloatingIp` returns `400` for it, also after a failed unshelve puts it
in `ERROR`. `removeFloatingIp` returns `409` when the address
is not associated with the server. Its policy target is the server holding
the address, so an address on no server is refused with `403` for everyone
but an administrator. See the [Nova floating IP removal]. The Neutron error
text in these messages carries no client request IDs.

[Nova floating IP removal]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/floating_ips.py#L281-L311

Gophercloud v2.15.0 has no calls for these URLs; raw HTTP tests cover them.

## Fixed IP actions

The `addFixedIp` and `removeFixedIp` server actions are served up to `2.43`,
require `os_compute_api:os-multinic:add` or `:remove`,
`project_member_or_admin` by default, and return `202`. `addFixedIp` takes a
`networkId` and adds an address from one of that network's subnets to the
server's port there. `removeFixedIp` takes an `address` and removes it from
the port that holds it.

Nova does this work on the compute host, so an unknown network, an address
the server does not have, or a full subnet still returns `202` and changes
nothing. A locked server returns `500` to a non-administrator. See the
[multinic controller] and [Nova Networking client].

## Bare metal routes

Compute does not use the [Bare Metal API](bare-metal.md). Up to `2.35`, `os-baremetal-nodes` reads require an
administrator and return `500`, creating or deleting a node and the
`add_interface` and `remove_interface` actions return `400` naming the Ironic
command, and from `2.36` all return `404`. See the
[bare metal controller].

Nova decodes a request body before it checks the microversion, so a `POST`
here or to `/os-floating-ips` whose body is not JSON gets `400` at every
microversion. See [Nova request handling].

[Nova query validation]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/__init__.py#L351-L376
[networks]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/networks.py#L34-L97
[tenant networks]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/tenant_networks.py#L40-L108
[floating IP pools]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/floating_ip_pools.py#L27-L58
[floating IPs]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/floating_ips.py#L44-L345
[multinic controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/multinic.py
[Nova Networking client]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L2114-L2175
[bare metal controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/baremetal_nodes.py
[Nova request handling]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L527-L565
