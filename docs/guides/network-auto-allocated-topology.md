# Auto-allocated topology

[Networking sandbox](network.md)

Neutron can build a project's first network on request: a private network,
a subnet from each default subnet pool, and a router to the default external
network. Nova uses it for `"networks": "auto"`. Gophercloud v2.15.0 has no
helper for these paths or for a network's `is_default`, so send them through
its service client. See the [auto allocation plugin].

## Defaults

As in a [default DevStack][DevStack networks], the sandbox starts with both
defaults, so a project can build its topology at once:

- The external network `public` has `is_default` set.
- The admin project owns two shared default
  [subnet pools](network-subnet-pools.md), which every project can use:

  | Name | Prefix | Default prefix length |
  | --- | --- | --- |
  | `shared-default-subnetpool-v4` | `10.0.0.0/22` | `26` |
  | `shared-default-subnetpool-v6` | `fd4c:7a1e:5b00::/56` | `64` |

DevStack picks a random unique local prefix for IPv6; SandStack's is fixed.
To test missing defaults, an administrator deletes the pools and sends
`PUT /v2.0/networks/{id}` with `{"network":{"is_default":false}}` on `public`.
To use other pools, delete these first, because a second default pool for the
same IP version is refused. [Reset](reset.md) restores them.

`is_default` is admin only and applies to external networks; other networks
ignore it. One external network at a time is the default, and a second
returns `409 DefaultExternalNetworkExists` with `A default external network
already exists: {network_id}.` Making the network internal drops the flag.
External networks report `is_default`. Network lists accept it as a filter
that narrows nothing, as Neutron's does.

## Check, build, and delete

The paths are `/v2.0/auto-allocated-topology/{project_id}`. The project ID
`None` means the caller's project. Another project's ID returns `403
NotAuthorized` unless the caller is an administrator.

`GET` with `?fields=dry-run` checks the defaults and returns
`{"auto_allocated_topology":{"id":"dry-run=pass","project_id":"..."}}`. Any
other `fields` value returns `400`.

`GET` returns the topology's network ID as `id`, with `project_id`, and
first builds the topology when the project has none: the network
`auto_allocated_network`, subnets `auto_allocated_subnet_v4` and `_v6`, and
the router `auto_allocated_router`. The network comes up once the router is
wired. These resources do not count against the network, subnet, and router
quotas. Failures are `409 AutoAllocationFailure` with `Deployment error: `
followed by one of:

| Message | Cause |
| --- | --- |
| `No default router:external network.` | No external network is the default |
| `No default subnetpools defined.` | A dry run finds no default pool |
| `Unable to provide project private network.` | There is no default pool, or a subnet cannot be allocated |
| `Unable to provide external connectivity.` | A subnet cannot be attached to the router |

A default pool's exhausted `default_quota` is the exception: Neutron passes
it through as `409 SubnetPoolQuotaExceeded` rather than as a deployment error,
and SandStack does the same. An IPv6 default pool gives the network a subnet
without IPv6 address modes.

`DELETE` removes the router interfaces, router, and network, and returns
`204`. A port still on the network returns `409 NetworkInUse`. Neutron reads
the topology before deleting it, so deleting from a project without one
builds it first, and returns `409` when the defaults are missing.

The topology has no revision number, so a request with `If-Match` cannot write.
A `DELETE` returns `400 BadRequest` and changes nothing. A `GET` that would
build the topology returns `409` with `Unable to provide project private
network.`, or the same `400` when the project has no default security group yet.
A `GET` of an existing topology ignores the header.

Reading needs the `reader` role and deleting the `member` role. Deleting the
network forgets the topology, and a sandbox reset removes it.

## Boot with automatic networking

With `"networks": "auto"` (compute 2.37), Nova uses the project's only
available network: an owned network that is up, or a shared one. With none
it runs the dry run, answering `400` `Unable to automatically allocate a
network for project {project_id}` when the defaults are missing, then builds
the topology and connects the server to its network. A build that fails
leaves the server in `ERROR` with the same message. See [Nova
auto-allocation].

[auto allocation plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/auto_allocate/db.py
[DevStack networks]: https://github.com/openstack/devstack/blob/42fbe37595cf9f2a2f8d16b4ec02cd44e54c1f61/lib/neutron_plugins/services/l3
[Nova auto-allocation]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L2463-L2510
