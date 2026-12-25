# Subnet pools and address scopes

[Networking sandbox](network.md)

Use subnet pools to test a client that allocates subnet CIDRs instead of
choosing them, and address scopes to group pools whose prefixes must not
overlap. Behavior follows `openstack/neutron` commit
`93b49a8faad520d763b6c88767164f98b92ecfb3` and `openstack/neutron-lib`
commit `d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400`. Authenticate with the
[Identity fixture](identity.md) and select the Networking endpoint with
Gophercloud v2.15.0 `openstack.NewNetworkV2`. Rules are listed in
[Networking policy](network-policy.md).

The sandbox starts with one shared default pool for each IP version, so a
subnet pool list is never empty. See
[Defaults](network-auto-allocated-topology.md#defaults).

| Request | Gophercloud | Behavior |
| --- | --- | --- |
| `POST /network/v2.0/address-scopes` | `addressscopes.Create` | Creates a scope. Returns `201`. |
| `GET /network/v2.0/address-scopes` | `addressscopes.List` | Lists visible scopes. |
| `GET /network/v2.0/address-scopes/{id}` | `addressscopes.Get` | Reads one scope. |
| `PUT /network/v2.0/address-scopes/{id}` | `addressscopes.Update` | Changes `name` or `shared`. Returns `200`. |
| `DELETE /network/v2.0/address-scopes/{id}` | `addressscopes.Delete` | Returns `204`. |
| `POST /network/v2.0/subnetpools` | `subnetpools.Create` | Creates a pool. Returns `201`. |
| `GET /network/v2.0/subnetpools` | `subnetpools.List` | Lists visible pools. |
| `GET /network/v2.0/subnetpools/{id}` | `subnetpools.Get` | Reads one pool. |
| `PUT /network/v2.0/subnetpools/{id}` | `subnetpools.Update` | Changes the pool. Returns `200`. |
| `PUT /network/v2.0/subnetpools/{id}/add_prefixes` | `subnetpools.AddPrefixes` | Adds prefixes and returns `{"prefixes":[...]}`. |
| `PUT /network/v2.0/subnetpools/{id}/remove_prefixes` | `subnetpools.RemovePrefixes` | Removes unallocated prefixes and returns `{"prefixes":[...]}`. |
| `DELETE /network/v2.0/subnetpools/{id}` | `subnetpools.Delete` | Returns `204`. |

A project sees its own scopes and pools and those shared with it; `admin` and
`service` tokens see all projects. A resource the token cannot see
returns `404 AddressScopeNotFound` or `404 SubnetPoolNotFound`.
[Reset the sandbox](reset.md) to remove every scope and pool. See the
[address scope API], the [subnet pool API], and the [address scope
database layer].

## Create an address scope

`ip_version` is required and must be `4` or `6`. `name` defaults to an
empty string, and `shared` to `false`. Only `admin` may create a shared
scope. The response contains `id`, `name`, `project_id`, `tenant_id`,
`shared`, and `ip_version`:

```json
{"address_scope":{"id":"<uuid>","name":"scope","project_id":"<project>","tenant_id":"<project>","shared":false,"ip_version":4}}
```

`ip_version` cannot be updated. A scope shared with the caller cannot be
set to `shared: false`:

```json
{"NeutronError":{"type":"AddressScopeUpdateError","message":"Unable to update address scope <id> : Shared address scope can't be unshared.","detail":""}}
```

Deleting a scope that a visible pool references returns
`409 AddressScopeInUse`. Lists accept `id`, `name`, `project_id`,
`tenant_id`, `ip_version`, and `shared` filters with `limit`, `marker`,
and `page_reverse`. A list converts
`ip_version` to an integer and refuses `sort_key=shared` as the [pool
list](#list-subnet-pools) does. `fields` on the list and detail keeps only the named
attributes, as in [Neutron field selection]; empty values and unknown
names are ignored, and `fields` is preserved in page links. Detail
[ignores other query parameters](network.md#extension-resource-requests).

## Create a subnet pool

`name` and `prefixes` are required. Prefixes must share one IP version
and are stored merged into the fewest CIDRs, so `10.0.0.0/24` and
`10.0.1.0/24` become `10.0.0.0/23`. The response contains:

| Field | Default |
| --- | --- |
| `min_prefixlen` | `8` for IPv4, `64` for IPv6 |
| `max_prefixlen` | `32` for IPv4, `128` for IPv6 |
| `default_prefixlen` | `min_prefixlen` |
| `default_quota` | `null` |
| `shared`, `is_default` | `false` |
| `address_scope_id` | `null` |
| `ip_version` | the version of the prefixes |
| `description`, `tags`, `created_at`, `updated_at`, `revision_number` | standard attributes |

Show, list, and create return the three prefix lengths as strings, and
update returns them as integers, as Neutron does. Gophercloud decodes
both. Bounds must satisfy `min_prefixlen <= default_prefixlen <=
max_prefixlen` and `max_prefixlen` must not exceed the address length,
otherwise the response is `400 IllegalSubnetPoolPrefixBounds`.

Creating a pool with `tags` returns `400 HTTPBadRequest`, because [Neutron
accepts tags on create only for
ports](https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/tagging.py#L60-L76).
Set them afterwards through the [tag API](network-tags.md).

Only `admin` may set `shared` or `is_default`. Each IP version holds at
most one default pool; a second one returns `400 InvalidInput`. `shared`
cannot be changed after creation. The `subnetpool` quota limits the
number of pools a project creates; see [quotas](network-quotas.md).

### Associate an address scope

Set `address_scope_id` on create or update. The scope must be visible to
the caller and have the pool's IP version, otherwise the response is
`404 AddressScopeNotFound` or
`400 IllegalSubnetPoolIpVersionAssociationToAddressScope`.
A pool may join a scope only if its prefixes overlap no other pool in the
scope:

```json
{"NeutronError":{"type":"AddressScopePrefixConflict","message":"Failed to associate address scope: subnetpools within an address scope must have unique prefixes.","detail":""}}
```

A pool in a scope owned by another project accepts updates only from
`admin`; others receive `400 IllegalSubnetPoolUpdate`. Changing the scope
of a pool whose subnets share a network with other subnets of the same IP
version returns `400 NetworkAddressScopeAffinityError`, and so does
creating a subnet whose pool is in a different scope than the network's
other pool-backed subnets of that version.

The [scope change check](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1299-L1335)
reads only the subnets the caller can see, so a non-admin pool owner can
move a pool to another scope when the conflict exists only on another
project's private network. The check on subnet creation reads every subnet
of the network.

## Change prefixes

An update of `prefixes` must keep every existing prefix, otherwise the
response is `400 IllegalSubnetPoolPrefixUpdate`. `add_prefixes` merges
the given prefixes into the pool. `remove_prefixes` removes them unless
an allocated subnet uses any part of them:

```json
{"NeutronError":{"type":"IllegalSubnetPoolPrefixUpdate","message":"Illegal update to prefixes: One or more the prefixes to be removed is in use by a subnet.","detail":""}}
```

Both actions require a non-empty `prefixes` list. Each change runs the
address scope overlap check and increments `revision_number`.

`remove_prefixes` checks only the subnets the caller can see, so a non-admin
pool owner can remove a prefix that only another project's private subnet
uses. See [Neutron prefix removal].

## Allocate a subnet from a pool

Create a subnet with `subnetpool_id` instead of `cidr`. SandStack
allocates a free block of `default_prefixlen`, or of `prefixlen` when
given, taking it from the smallest free range that fits, and returns the pool ID as the subnet's
`subnetpool_id`. Set `use_default_subnetpool: true` with `ip_version` to
use the default pool. A `cidr` within the pool requests that specific
block. Without `gateway_ip`, an allocated block's gateway is the address after
its network address for both IP versions, such as `2001:db8::1`; a specific
IPv6 block keeps the [IPv6 default](network-subnets.md#ipv6-subnets-and-dual-stack-ports),
its network address. IPv4 and IPv6 pools are both allocated from. See [Neutron subnet creation] and the
[Neutron subnet allocator].

| Condition | Response |
| --- | --- |
| No `cidr` and no pool | `400 BadRequest`, `Bad subnets request: a subnetpool must be specified in the absence of a cidr.` |
| `use_default_subnetpool` without a default pool | `400 BadRequest`, `Bad subnets request: No default subnetpool found for IPv4.` |
| `prefixlen` shorter than `min_prefixlen` | `400 MinPrefixSubnetAllocationError` |
| `prefixlen` longer than `max_prefixlen` | `400 MaxPrefixSubnetAllocationError` |
| Pool `default_quota` exceeded | `409 SubnetPoolQuotaExceeded` |
| No free block | `500 SubnetAllocationError` |
| Unknown or hidden pool | `404 SubnetPoolNotFound` |
| Pool differs from the network's other subnets | `400 NetworkSubnetPoolAffinityError` |

`default_quota` counts addresses in `/32` units for IPv4 and `/64` units
for IPv6, summed over the pool's subnets owned by the pool's project. A
quota of `0` or `null` is unlimited.

A network reports the address scope of its pool-backed subnets in
`ipv4_address_scope` and `ipv6_address_scope`, or `null`. See the
[Neutron network address scope extension].

## Delete a subnet pool

Deleting a pool that a visible subnet still uses returns `400`, as
Neutron does:

```json
{"NeutronError":{"type":"SubnetPoolDeleteError","message":"Unable to delete subnet pool: Subnet pool has existing allocations.","detail":""}}
```

## List subnet pools

Lists accept `id`, `name`, `description`, `project_id`, `tenant_id`,
`ip_version`, `shared`, `is_default`, `address_scope_id`, and the tag
filters, with `limit`, `marker`, and `page_reverse`. They also accept
`default_quota`, `default_prefixlen`, `min_prefixlen`, and `max_prefixlen`,
whose values must convert to integers. `ip_version` is [not
converted][Neutron pool attributes], so a value that is not an integer
matches nothing. Repeated `shared` values use only [the first][Neutron
shared matching].

Neutron's schema offers `shared` as a sort key, but its [database model does
not hold it][Neutron sort key check], so `sort_key=shared&sort_dir=asc`
returns `400`:

```json
{"NeutronError":{"type":"BadRequest","message":"Bad subnetpools request: 'shared' is an invalid attribute for sort key.","detail":""}}
```

The message names `address_scopes` on an address scope list. `fields` on the list
and detail selects attributes as for address scopes. Pools carry tags;
see [tags](network-tags.md).

## Share scopes and pools

`POST /network/v2.0/rbac-policies` accepts `address_scope` and
`subnetpool` objects with the `access_as_shared` action; see
[network RBAC](network-rbac.md) for the collection. The target project can
list, read, and use the object, but not change or delete it. Deleting the
object removes its policies.

`shared` is `true` when a policy targets the caller's project or `*`.
Creating a resource with `shared: true`, or updating a scope to `true`,
adds a `*` policy. Such a policy counts toward `rbac_policy` usage. See
[Neutron shared objects].

A policy for a pool that belongs to a scope requires the scope to be
shared with the same target or with `*`. Otherwise the request returns
`400`, including a `shared: true` pool created in an unshared scope:

```json
{"NeutronError":{"type":"InvalidInput","message":"Invalid input for operation: Failed to create RBAC policy on object <pool> because target project doesn't have access to associated address scope...","detail":""}}
```

See the [Neutron subnet pool sharing check].

Deleting or moving a policy returns `409 RbacPolicyInUse` with
`Details: project_id=<target>` while the target still depends on it: a
scope holds one of the project's pools, or a pool holds one of its
subnets. Removing a `*` policy also counts the object owner's pools or
subnets unless a policy names the owner. Another `*` policy, or a target
that is the owner, lets a targeted policy go. Deleting the scope share is
allowed while the target only uses the owner's pool.

## Delegate an IPv6 prefix

`subnetpool_id: "prefix_delegation"` with `ip_version: 6` and no `cidr` creates a
subnet whose prefix a delegating router would assign. It holds the provisional
prefix `::/64` with gateway `::`. No prefix delegation agent runs, so the prefix
never changes. See the [Neutron delegated subnet].

- `ipv6_ra_mode` and `ipv6_address_mode` must each be `slaac` or
  `dhcpv6-stateless`, and may differ. Otherwise the request returns
  `400 BadRequest`, as it does for IPv4 and for `allocation_pools`.
- A network may hold several such subnets, and their prefixes do not count as
  overlapping. Its other IPv6 subnets must not come from elsewhere:
  `400 NetworkSubnetPoolAffinityError`.
- With a `cidr`, the subnet is an ordinary one and `subnetpool_id` is `null`.
- A router interface takes a free address of the pool instead of the gateway.

Neutron picks that interface address at random; SandStack takes the lowest free
one. `use_default_subnetpool` does not choose delegation, as
[`ipv6_pd_enabled`] is off by default.

[Neutron delegated subnet]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L963-L1012
[`ipv6_pd_enabled`]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L937-L938

[address scope API]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/address_scope.py
[subnet pool API]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/subnetpool.py
[address scope database layer]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/address_scope_db.py#L45-L136
[Neutron subnet creation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L904-L1000
[Neutron prefix removal]: https://github.com/openstack/neutron/blob/93b49a8f/neutron/db/db_base_plugin_v2.py#L1821-L1855
[Neutron subnet allocator]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/ipam/subnet_alloc.py#L34-L198
[Neutron network address scope extension]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/address_scope_db.py#L131-L160
[Neutron pool attributes]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/subnetpool.py#L68-L108
[Neutron shared matching]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/db/model_query.py#L253-L288
[Neutron sort key check]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/db/utils.py#L32-L59
[Neutron field selection]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L290-L345
[Neutron shared objects]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/rbac_db.py#L150-L400
[Neutron subnet pool sharing check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/subnetpool.py#L106-L148

## Onboard network subnets

`PUT /subnetpools/{id}/onboard_network_subnets` with
`{"network_id":"..."}` serves `subnet_onboard`. It adds the CIDR of every
subnet of the pool's IP version on that network to the pool's prefixes, sets
their `subnetpool_id` and returns a bare list of `id` and `cidr`, following
[onboarding]. A CIDR overlapping a prefix already allocated from the pool
answers `400 IllegalSubnetPoolUpdate`. A missing `network_id` answers `400`,
an unseen network `404`, and another project's network `403` unless the
caller is an administrator. For other callers it moves and checks only the
subnets their [subnet query] returns.

[subnet query]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/model_query.py#L134-L170
[onboarding]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1474-L1552
