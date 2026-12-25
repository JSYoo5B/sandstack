# Networking policy

The Networking API authorizes its implemented routes with the default
Neutron policy rules from `openstack/neutron` commit
`93b49a8faad520d763b6c88767164f98b92ecfb3` and the shared check strings
from `openstack/neutron-lib` commit
`d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400`. Scope checks and the new
defaults are enforced; deprecated rules do not apply. Rules read the roles
of the project-scoped token, including implied roles, so `admin` also holds
`member` and `reader`. See the [Neutron base rules], the [neutron-lib rule
strings], and the [Neutron policy engine].

The primary [Identity fixture](identity.md) user holds `member` and
`reader` and keeps its existing behavior. Use the
[Keystone role assignments](identity-role-assignments.md) to obtain tokens
with other roles.

## Rules

`admin` satisfies every rule. Without `admin`, the rules allow:

| Resource | Read (`get_*`) | Create, update, delete |
| --- | --- | --- |
| Networks | `reader` of the owner, or any project for shared and external networks | `member` of the owner |
| Subnets | `reader` of the owner, or any project on shared and external networks | `member` of the network owner; update and delete also `member` of the owner |
| Ports | `reader` of the owner or network owner | create: `member` of the network owner, or anyone on a shared network; update: `member` of the owner; delete: `member` of the owner or network owner unless the device owner starts with `compute:`, `baremetal:`, or `manila:` or is `network:distributed`, or the request carries a [service token](identity-tokens.md#requests-with-a-service-token) |
| Routers, interfaces, extra routes | `reader` of the owner | `member` of the owner |
| Floating IPs | `reader` of the owner | `member` of the owner |
| Security groups | `reader` of the owner, or any project the group is shared with | `member` of the owner |
| Security group rules | `reader` of the group owner | `member` of the group owner |
| RBAC policies | `reader` of the owner | `member` of the owner |
| Subnet pools, `add_prefixes`, `remove_prefixes` | `reader` of the owner, or any project for shared pools | `member` of the owner |
| Address scopes | `reader` of the owner, or any project for shared scopes | `member` of the owner |
| Availability zones | `reader` | none |
| [Port bindings](network-port-binding.md#several-bindings-of-one-port) | `service` | `service`; not `admin` alone. Update: only `admin` |

`service` also passes `get_network`, `get_subnet`, the port rules, and
their attribute rules. See the [network],
[subnet], [port], [router], [floating IP], [security group], [RBAC], [subnet pool], [address
scope], and [availability zone] rules.

Attributes in a create or update body add their own rules, as Neutron's
policy engine does:

| Rule | Allowed without `admin` |
| --- | --- |
| `create_network:shared` | none |
| `create_network:port_security_enabled`, `update_network:port_security_enabled` | `member` of the owner |
| `create_port:device_id`, `create_port:device_owner`, `update_port:device_id`, `update_port:device_owner` | `service` |
| `*_port:binding:host_id` | `service` |
| `*_port:binding:profile` | `service`; `admin` is refused too |
| `*_port:binding:vnic_type` | `member` of the owner, or `service` |
| `create_port:mac_address` | `member` of the network owner |
| `update_port:mac_address` | `manager` of the network owner, or `service` |
| `create_port:fixed_ips`, `create_port:fixed_ips:subnet_id` | `member` of the network owner, or anyone on a shared network |
| `create_port:fixed_ips:ip_address`, `update_port:fixed_ips*` | `member` of the network owner |
| `*_port:allowed_address_pairs*`, `*_port:port_security_enabled` | `member` of the network owner |
| `*_router:external_gateway_info`, `*_router:external_gateway_info:network_id` | `member` of the owner |
| `*_router:external_gateway_info:enable_snat` | none |
| `*_router:ha`, `*_router:enable_default_route_bfd`, `*_router:enable_default_route_ecmp` | none |
| `create_router:flavor_id` | `member` of the owner |
| `create_floatingip:floating_ip_address` | `manager` of the owner |
| `create_rbac_policy:target_tenant`, `update_rbac_policy:target_tenant` | any target other than `*` |
| `create_rbac_policy:action` | any action other than `access_as_external` |
| `create_subnetpool:shared`, `create_subnetpool:is_default`, `update_subnetpool:is_default` | none |
| `create_address_scope:shared`, `update_address_scope:shared` | none |
| `mtu`, `flavor_id`, and `qos_policy_id` of any resource | any role of the owner, but not `service` for another project |

A create leaves out an attribute that equals its default, such as an empty
`device_id` or the `binding:vnic_type` `normal`. An update checks every
attribute it sends, so a `member` may create a port with an empty `device_id`
but may not clear it later.

Neutron also defines rules that its API never checks, because the attribute
definition does not ask for them. A `member` of the network owner therefore
sets the [`service_types`][service type definition] and
[`segment_id`][segment definition] of a subnet, although only `admin` passes
`create_subnet:service_types` and `create_subnet:segment_id`, and
`router_id` adds no rule to a floating IP request. See the [Neutron attribute
checks].

[service type definition]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/subnet_service_types.py
[segment definition]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/segment.py
[Neutron attribute checks]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/policy.py#L122-L252

A request is allowed only when the action rule and every attribute rule
pass. The refusal names all of them in the order of Neutron's attribute
definitions, for example:

```json
{"NeutronError":{"type":"PolicyNotAuthorized","message":"(rule:create_network and rule:create_network:shared) is disallowed by policy","detail":""}}
```

A subnet create on another project's network is refused with `403`,
whether or not the caller sees that network. A port create is allowed on a
shared network, refused with `403` on an external network that is not
shared, and answers `404` for a network the caller does not see. See the
[Neutron policy checks].

A request without policy attributes names only the action, such as
`rule:create_network is disallowed by policy`. See the [rule composition].

## Order of checks

Each route first validates the request body. A network, subnet, or port
create then checks the resource quota and the creation rule, so
`409 OverQuota` precedes a policy refusal. Other creates check the rule
first, as [Neutron's extension controller] does. A create is refused with
`403`.

Show, update, delete, and router member actions first find the resource as
the database layer does. A project sees what it owns and what is shared
with it; `admin` and `service` see every project's resources. A resource
the token cannot see returns the route's existing `404`, such as
`NetworkNotFound`. The rule then runs against the stored resource merged
with the submitted attributes. When it fails, the response is `403`,
unless the token also fails the resource's `get_*` rule; then the response
is:

```json
{"NeutronError":{"type":"HTTPNotFound","message":"The resource could not be found.","detail":""}}
```

A show route returns the same `404` when its `get_*` rule fails. Router
interface and extra-route actions check `get_router` this way before their
own rule. Lists omit the entries whose `get_*` rule fails, so a token
whose roles grant no `get_*` rule sees nothing of its own project. See the [Neutron policy hook] for networks, subnets, and ports, and the [Neutron controller] for the other resources.

## Network owner access

The owner of a network lists and shows other projects' ports on it,
deletes them with the `member` role, and is refused `403` when updating
them. It may create a trunk from such a port. Associating one with its own
floating IP answers `400`, since only `admin` may cross projects there. It
reads the port's [tags](network-tags.md) and, with the `member` role, deletes
them, but is refused `403` when adding or replacing them.

It does not see a subnet that another project holds on the network unless the
network is shared with it or external: lists omit the subnet, and show,
update, and delete answer `404 SubnetNotFound`. Its tag routes answer
`404 TagResourceNotFound`, because the policy passes and the query does not.
See the [Neutron port query hook], the [Neutron model query], and the
[Neutron floating IP association].

## Administrator access

An `admin` token reads, updates, and deletes another project's networks,
subnets, ports, routers, floating IPs, security groups and rules, and RBAC
policies by ID, and the change applies to the owner's project. It may set
`project_id` when creating networks, subnets, ports, routers, floating
IPs, and security groups, and may create a network with `shared: true`,
which shares it with every project. A floating IP created for another
project belongs to that project and counts toward its quota.

An `admin` token also refers to any project's resources in a request: it
creates subnets and ports on an unshared network, assigns another
project's security groups to a port, names them as `remote_group_id`,
and associates a floating IP with another project's port through a
router of any project. The new resource belongs to the requested
project, which is the token's project by default, not to the owner of
the resource it refers to. A security group rule added to another
project's group therefore counts against the adding project's quota,
while the group owner still reads and deletes it. The `service` role
creates ports on any network, but a new port takes only security groups
that the port's project owns or shares; an update assigns any group. It
cannot replace or remove a bound QoS policy that its own project neither
owns nor shares, nor build another project's [auto-allocated
topology](network-auto-allocated-topology.md). See the [Neutron subnet
creation], the [Neutron floating IP association], and the [Neutron
project population].

List calls for networks, subnets, ports, routers, floating IPs, security
groups, security group rules, and RBAC policies return every project's
resources to `admin` and `service` tokens without an `all_tenants`
parameter, as the database layer stops scoping queries to the token's
project. This includes the fixture networks, the external subnet, default
security groups and their rules, and router gateway and floating IP ports,
which belong to no project. The `project_id` and `tenant_id` filters
select among all projects, and pagination markers, sorting, and tag
filters work across them. Entries keep the list order of each route.
Subnet pool and address scope lists and reads follow the same rule; see
[subnet pools](network-subnet-pools.md). See
the [Neutron model query] and [Neutron query scope].

`admin` and `manager` tokens pass `get_quota` and read another project's
quotas and default quotas, but a `manager` token sees the defaults in place
of that project's overrides; quota details of another project require
`admin`. `admin` also lists, updates, and deletes quotas; see
[quota administration](network-quotas.md#administer-quotas). See the
[Neutron quota controller].

## Hidden attributes

Neutron leaves out of a response each attribute whose `get_*` attribute
rule refuses the caller. SandStack does the same for these attributes:

| Resource | Attributes | Shown to |
| --- | --- | --- |
| Network | `provider:network_type`, `provider:physical_network`, `provider:segmentation_id`, `segments` | `admin` |
| Subnet | `segment_id` | `admin` |
| Port | `binding:host_id`, `binding:profile`, `binding:vif_type`, `binding:vif_details` | `admin`, `service` |
| Port | `resource_request` | `admin` |
| Router | `ha` | `admin` |
| Network, subnet, port | `tags` | callers of the [tag read rules](network-tags.md#read-tags), which leave out `service` |

A list decides whether to show `tags` once, for its first entry, so a
`service` token sees them on every network of a list that starts with a
shared or external one. See the [Neutron attribute exclusion].

[Neutron attribute exclusion]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/pecan_wsgi/hooks/policy_enforcement.py#L223-L250

## Advanced service role

Like `service`, an `advsvc` token [looks up resources of every project], so a
rule it fails answers `403` where the resource is shown to it, and lists keep
only what the read rules allow.

[looks up resources of every project]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/utils.py#L172-L191

## Tokens without a project

### Domain and system tokens

`get_network` and `get_subnet` accept [project scope] only. A domain-scoped or
system-scoped token, including an administrator's, therefore lists no network
or subnet, and a read of one returns `404`. It gets `403 InvalidScope` for the
tags of any network or subnet.

For other resources, these tokens get an empty list, and `404` from a read or
delete of one resource, as the [Neutron policy hook] answers them. Their other
writes, quotas, agent schedulers, tags of other resources, and member actions
return `403`. Neutron instead checks a create or update body first, and it
skips the scope check when the body sets an attribute with its own rule;
SandStack does not.

### Unscoped tokens

An unscoped token passes the scope check as a [project-scoped caller] with no
project ID and no role. The rules above apply to it, and its
[database view][Neutron unscoped query] holds only what is shared with all
projects and external networks:

- Lists return networks and subnets that are external or shared, and security
  groups, address groups, QoS policies, subnet pools, and address scopes
  shared with all projects. Other lists are empty, including ports on a shared
  network. No default security group is created.
- A read of anything else returns `404`, and so does an update or delete.
  An update or delete of a listed resource returns `403`.
- Tags are read from resources shared with all projects. An external network
  that is not shared answers `403`, as [tag reads](network-tags.md) describe.
- A create must [name a project][Neutron project population], which this
  token may not do. Without `project_id` it returns `400` with
  `Running without keystone AuthN requires that project_id is specified`,
  before the attributes are checked. Naming any project returns `400`.
  Resources without an owner attribute, such as flavors and agents, are
  refused by their policy with `403`.
- `GET /quotas/project` and `/quotas/tenant` return `400`
  `QuotaMissingTenant`; other quota requests return `403`.
- `/auto-allocated-topology/None` returns the deployment's requirement error,
  or `404` when the requirements are met. A project ID returns `403`.

## Omissions

- Tag routes keep their own role checks, described in [tags](network-tags.md).
- Lists of other roles keep SandStack's existing scope: routers, floating
  IPs, security group rules, and RBAC policies of the token's project;
  ports also on its networks; and networks, subnets, and security groups
  also shared with it.

[Neutron's extension controller]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L473-L512
[Neutron base rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/base.py
[neutron-lib rule strings]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/policy/rules.py
[Neutron policy engine]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/policy.py
[network]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py
[subnet]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/subnet.py
[port]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/port.py
[router]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/router.py
[floating IP]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/floatingip.py
[security group]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/security_group.py
[RBAC]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/rbac.py
[subnet pool]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/subnetpool.py
[address scope]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/address_scope.py
[availability zone]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/availability_zone.py
[rule composition]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/policy.py#L200-L252
[Neutron policy hook]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/policy_enforcement.py#L71-L146
[Neutron quota controller]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/quotasv2.py#L51-L171
[Neutron model query]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/model_query.py#L134-L173
[Neutron query scope]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/utils.py#L172-L191
[Neutron controller]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py
[Neutron subnet creation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L953-L1010
[Neutron floating IP association]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1361-L1375
[Neutron project population]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/attributes.py#L244-L268
[Neutron policy checks]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/policy.py#L331-L450
[Neutron port query hook]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L115-L141
