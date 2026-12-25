# Share a network through RBAC policies

[Networking sandbox](network.md)

Use network RBAC policies to test a client that shares a network owned by
one project with a second project, lets the second project attach ports,
and then revokes that access. The second project is an
[additional project and user](identity.md#additional-identities) created
through the Keystone API with an administrator token. Authenticate each project with
the [Identity fixture](identity.md) and select the Networking endpoint
with Gophercloud v2.15.0 `openstack.NewNetworkV2`.

| Request | Behavior |
| --- | --- |
| `POST /network/v2.0/rbac-policies` | Shares an owned network with one project. Returns `201`. |
| `GET /network/v2.0/rbac-policies` | Lists the policies the token's project created, or every project's policies for `admin` and `service`. |
| `GET /network/v2.0/rbac-policies/{id}` | Reads one of the project's policies. |
| `PUT /network/v2.0/rbac-policies/{id}` | Moves the policy to another target project. Returns `200`. |
| `DELETE /network/v2.0/rbac-policies/{id}` | Revokes the access. Returns `204` without a body. |

Security groups use the same collection; see
[security-group sharing](network-security-group-rbac.md) for attachment and
revocation rules.

All routes require a project-scoped token. SandStack advertises
[`rbac-policies`, `rbac-security-groups`, `rbac-address-group`,
`rbac-address-scope`, and
`rbac-subnetpool`](network-extensions.md#list-extensions). Policies
accept `network`, `security_group`,
[`address_group`](network-address-groups.md#sharing),
[`address_scope`, and `subnetpool`](network-subnet-pools.md#share-scopes-and-pools),
and [`qos_policy`](network-qos.md#sharing) objects.

## Share a network

Call `rbacpolicies.Create` from
`openstack/networking/v2/extensions/rbacpolicies` with `ObjectType:
"network"`, the network ID as `ObjectID`, `Action:
rbacpolicies.ActionAccessShared`, and the other project's ID as
`TargetTenant`. The response wraps one `rbac_policy` object:

```json
{"rbac_policy":{"id":"<uuid>","project_id":"<owner>","tenant_id":"<owner>","object_type":"network","object_id":"<network>","target_tenant":"<target>","action":"access_as_shared"}}
```

`object_type` is trimmed and lowercased, so `" NETWORK "` is stored as
`network`. `target_tenant` must be UUID-like; Keystone's 32-character
hexadecimal project IDs qualify. Only the network owner or an administrator can
create a policy. An administrator can name another `project_id` or `tenant_id` as
the policy's owner, as [Neutron's owner check] allows. A policy that
names the owner itself is accepted. Below its project quota, a second
policy with the same network, action, and target returns `409
DuplicateRbacPolicy`. See the [RBAC attribute map], [RBAC create], and
[network RBAC validation].

## Use the shared network from the target project

After the policy exists, the target project's token can:

- list and read the network and its subnets;
- see `shared: true` on the network and select it with
  `networks.ListOpts{Shared: &true}`;
- create ports on it with `ports.Create`. The port belongs to the target
  project and receives an address from the owner's subnet.

`shared` reflects whether the network is shared with the caller. It is
`true` for the target project or for every project under a `*` policy,
and `false` for the owner and for projects without a policy. Other
projects still receive `404` for the network. See the [network shared
attribute], [network shared filter], and [RBAC visibility query].

The target project can read but not update, delete, or tag the network.
The owner lists the target project's ports on the network; see [network
owner access](network-policy.md#network-owner-access). A server created
without `networks` selects among the project's own networks and those shared
with it. An external network that the project owns is one of them, so a
server that the admin project boots without `networks` lands on `public`.
Without the `admin` role such a server ends in `ERROR`.

## List and read policies

Call `rbacpolicies.List` and `rbacpolicies.Get`. Policies are visible only
to the project that created them; the target project lists none and
receives `404 RbacPolicyNotFound` for the ID. The list is ordered by ID.

`id`, `object_type`, `object_id`, `target_tenant`, `action`,
`project_id`, and `tenant_id` filters are exact and accept repeated
values as alternatives. `object_type` values are normalized like the
create field, and an unknown type returns `400 InvalidInput`. Empty values match nothing.
`limit`, `marker`, and `page_reverse` are ignored, because Neutron
registers this collection without pagination. Other keys return
`400 HTTPBadRequest` naming them, for example
`['tags'] is invalid attribute for filtering`, which includes the tag
filters in `rbacpolicies.ListOpts`. Every `sort_key` returns
`400 HTTPBadRequest`, as in [list sorting](network.md#sort-a-list). `fields` on the list and detail keeps only the named
attributes, as in [Neutron field selection]; empty values and unknown
names are ignored. Detail
[ignores other query parameters](network.md#extension-resource-requests). See [RBAC list], [filter parsing], and the
[RBAC controller].

## Move or revoke access

Call `rbacpolicies.Update` with a new `TargetTenant` to move the access,
or `rbacpolicies.Delete` to revoke it. The previous target loses
visibility immediately. Updating to the current target is a no-op. An update
without `target_tenant` returns `409 RbacPolicyInUse` with `'target_project'`
as its details, except for a network shared with its own project, where it
changes nothing.

A project that created a policy on an object it does not own, such as a
member of the administrator project, cannot move it: the update returns
`409 RbacPolicyInUse` with `Only admins can manipulate policies on objects
they do not own` (`networks` for a network). A network that the project cannot
see gives `Network <id> could not be found.` instead. An `access_as_external`
policy moves without this check, because Neutron [looks for its owner only on
create](https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/external_net_db.py#L161-L217).

Neither operation may strand ports. While the previous target project
still has ports on the network, update and delete return `409`:

```json
{"NeutronError":{"type":"RbacPolicyInUse","message":"RBAC policy on object <network> cannot be removed because other objects depend on it.\nDetails: Unable to reconfigure sharing settings for network <network>. Multiple projects are using it.","detail":""}}
```

Delete the target project's ports first. Revoking a policy that names
the owner never conflicts. A `*` policy keeps every project's ports
reachable, so removing a targeted policy then succeeds. Removing the `*`
policy fails while ports belong to projects without their own policy.
Moving a policy onto a target that already has one returns `409
DuplicateRbacPolicy`. Deleting the network removes its policies; the
network itself still returns `409 NetworkInUse` while any project has
ports on it. See [RBAC update and delete], [network RBAC validation],
[RbacPolicyInUse], and [InvalidSharedSetting].

## Delete a shared object

A target project can read and use a shared object, but its update or delete
returns `403`. The owner's delete depends on what the target holds:

| Object | Target's use | Owner's delete |
| --- | --- | --- |
| Network | A port | `409 NetworkInUse` |
| Security group | A port in the group | `409 SecurityGroupInUse` |
| Address group | A rule naming the group | `409 AddressGroupInUse` |
| QoS policy | A network or port bound to it | `409 QosPolicyInUse` |
| Subnet pool | A subnet the owner cannot see | `204` |
| Address scope | A subnet pool the owner cannot see | `204` |

The [address group check] ignores who owns the rules, while the
[subnet pool check] and [address scope check] count only what the caller can
see. Deleting an object removes its policies.

## Grant external access

An administrator can create `access_as_external` policies on any network.
A project can read an external network, and use it for router gateways and
floating IPs, when the network has an `access_as_external` policy for `*`
or for that project. The seeded external network carries a `*` policy owned
by its project, so it counts toward that project's `rbac_policy` quota.
Creating a network with `router:external: true`, or updating it to `true`,
adds a `*` policy; updating it to `false` removes every
`access_as_external` policy of the network.

Creating a policy on an internal network makes it external without adding
a `*` policy, so only the named projects gain access. Deleting or moving a
targeted policy returns `409 RbacPolicyInUse` with `There are routers
attached to this network that depend on this policy for access.` while a
router of that project uses the network as its gateway and no `*` policy
remains. Deleting or moving the `*` policy returns the same error while a
gateway router belongs to a project without its own policy. After the last
`access_as_external` policy is deleted, the network becomes internal unless
a router gateway still uses it. Administrators bypass the network owner
check for both actions. See [external network RBAC handling].

The `*` policy of a network with `is_default: true` cannot be deleted or moved:
both return `409 RbacPolicyInUse` with `Default external networks must be
shared to everyone.`, as Neutron's [check before release][default external
policy] does.

[default external policy]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/external_net_db.py#L233-L240

## Errors

| Case | Response |
| --- | --- |
| `target_tenant` is `*`, or `action` is `access_as_external` | `403 PolicyNotAuthorized`. Both require an administrator. |
| Update to `*` | `403 PolicyNotAuthorized` after the policy lookup. |
| Unknown, hidden, or foreign policy ID | `404 RbacPolicyNotFound`, `RBAC policy of type unknown with ID <id> not found`. |
| Unknown or invisible network | `400 InvalidInput`, `Invalid input for operation: Network <id> could not be found.` |
| Network visible through sharing but not owned | `400 InvalidInput`, `... Only admins can manipulate policies on networks they do not own.` |
| `null`, missing, or non-string `object_type` | `500 HTTPInternalServerError`, as Neutron's [object type converter] fails on them. |
| `project_id` or `tenant_id` of an administrator that is not a string of at most 255 characters | `400 HTTPBadRequest`, `Invalid input for tenant_id. Reason: ...`, after the object and target checks. |
| Unsupported `object_type` | `400 InvalidInput`, `... '<value>' is not a valid RBAC object type.` |
| Invalid `object_id` | `400 HTTPBadRequest`, `Invalid input for object_id. Reason: '<value>' is not a valid UUID.` |
| Invalid `target_tenant` | `400 InvalidInput`, `... '<value>' is not a valid target project ID; expected a UUID or '*'.` |
| Unknown `action` | `400 InvalidActionForType`, listing `('access_as_shared', 'access_as_external')`, without looking up the network. |
| Missing required field, `id` on create, unknown field, foreign `project_id`/`tenant_id` without an `admin` token | `400 HTTPBadRequest` with Neutron's body-preparation messages. |
| Body with `rbac_policies` in place of `rbac_policy` | `400 HTTPBadRequest`, `Unable to find 'rbac_policy' in request body`, as for [other collections](network.md#create-several-resources-in-one-request). |
| Field other than `target_tenant` on update | `400 HTTPBadRequest`, `Cannot update read-only attribute <field>`. |

The `403` messages spell out the composed rule, for example
`(rule:update_rbac_policy and rule:update_rbac_policy:target_tenant) is
disallowed by policy`. See the [RBAC policy rules], [policy rule
composition], and [policy refusal message].

[object type converter]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/rbac.py#L34-L39

## Omissions

- Neutron wraps callback failures with the callback name and a
  process-specific hash. SandStack returns the inner message only.
- A create body with both `rbac_policy` and `rbac_policies` returns `400`.
  Neutron validates the first, then takes the [second as the items][RBAC
  bulk dispatch] and fails.
- Moving a policy onto an existing target reports `DuplicateRbacPolicy`.
  Neutron reports the database duplicate from its object layer instead.

## RBAC policy quota exhaustion

Use the [RBAC policy quota scenario](network-quotas.md#exercise-rbac-policy-quota-exhaustion)
to observe `409 OverQuota`, revoke an existing share to free capacity,
and retry sharing another network through Gophercloud. The default
project limit is 10; a dedicated SandStack administrator control can
override it deterministically.

## Source and verification

The baseline is Neutron `d1f42cc3c03afe83c7b58c7630abb2a3af1c682a`,
neutron-lib `230215ce9823bcc4fec68adaf4863fed831d6bb4`, and oslo.policy
`1ba12b667f931073317b6cc5f1b62ef7e6c7af3e`, the latest default-branch
commits when this scenario was added.

Gophercloud v2.15.0 tests share a network with the second fixture
project, read it from both projects, compare policy create, get, and
filtered list results, check `shared` and the shared filter, create a
port as the target project, and observe `409` on revocation, retargeting,
and network deletion until the port is gone. Raw HTTP tests check the
exact policy body, normalization, ignored pagination, filters,
`shared` from each project, the exact `RbacPolicyInUse`,
`RbacPolicyNotFound`, `PolicyNotAuthorized`, `DuplicateRbacPolicy`, and
validation errors. Application tests cover visibility, the shared flag,
wildcard coverage, retargeting, duplicates, network deletion, quota
usage, and reset. These source-backed checks run against SandStack
without a reference OpenStack deployment.

[RBAC attribute map]: https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/extensions/rbac.py#L31-L116
[RBAC bulk dispatch]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L465-L545
[RBAC controller]: https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/extensions/rbac.py#L142-L155
[RBAC create]: https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/rbac_db_mixin.py#L36-L72
[RBAC update and delete]: https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/rbac_db_mixin.py#L74-L168
[RBAC list]: https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/rbac_db_mixin.py#L133-L153
[network RBAC validation]: https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/db_base_plugin_v2.py#L244-L334
[network shared attribute]: https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/db/db_base_plugin_common.py#L343-L357
[RBAC policy rules]: https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/conf/policies/rbac.py#L28-L226
[policy rule composition]: https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/policy.py#L200-L252
[filter parsing]: https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/api/api_common.py#L77-L118
[RBAC visibility query]: https://github.com/openstack/neutron-lib/blob/230215ce9823bcc4fec68adaf4863fed831d6bb4/neutron_lib/db/model_query.py#L153-L168
[network shared filter]: https://github.com/openstack/neutron-lib/blob/230215ce9823bcc4fec68adaf4863fed831d6bb4/neutron_lib/db/model_query.py#L253-L288
[RbacPolicyInUse]: https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/extensions/rbac.py#L35-L37
[InvalidSharedSetting]: https://github.com/openstack/neutron-lib/blob/230215ce9823bcc4fec68adaf4863fed831d6bb4/neutron_lib/exceptions/__init__.py#L647-L649
[policy refusal message]: https://github.com/openstack/oslo.policy/blob/1ba12b667f931073317b6cc5f1b62ef7e6c7af3e/oslo_policy/policy.py#L298-L308
[external network RBAC handling]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/external_net_db.py#L104-L257
[Neutron field selection]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L290-L345
[address group check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/address_group_db.py#L181-L189
[subnet pool check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1466-L1472
[address scope check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/address_scope_db.py#L122-L128
[Neutron's owner check]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/attributes.py#L25-L31
