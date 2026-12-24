# Address groups in the Networking sandbox

[Networking sandbox](network.md)

The `address-group` extension stores named lists of IP subnets. Gophercloud
v2.15.0 serves it through
`openstack/networking/v2/extensions/security/addressgroups`. The behavior
follows the [definition], the [database mixin], and the [policy rules].

| Request | Result |
| --- | --- |
| `GET /network/v2.0/address-groups` | Lists the visible groups. |
| `POST /network/v2.0/address-groups` | Creates a group and returns `201`. |
| `GET /network/v2.0/address-groups/{id}` | Shows one group. |
| `PUT /network/v2.0/address-groups/{id}` | Changes `name` or `description`. |
| `DELETE /network/v2.0/address-groups/{id}` | Deletes the group and returns `204`. |
| `PUT /network/v2.0/address-groups/{id}/add_addresses` | Adds addresses and returns the group. |
| `PUT /network/v2.0/address-groups/{id}/remove_addresses` | Removes addresses and returns the group. |

A group reports `id`, `name`, `description`, `project_id`, `tenant_id`,
`addresses`, `created_at`, `updated_at`, and `revision_number`. `name` holds
up to 255 characters and `description` up to 1024. `created_at`,
`updated_at`, and `revision_number` are read-only: a create or update that
names one returns `400`.

## Addresses

Addresses given on create must be distinct subnets with a prefix length. The
two address actions take `{"addresses": [...]}` and also accept a bare
address. Every address is stored as its network, such as `10.0.1.0/24` for
`10.0.1.2/24` or `192.0.2.1/32` for `192.0.2.1`, and the list is returned in
text order. Netmask and abbreviated address forms are not accepted.

| Case | Response |
| --- | --- |
| An added address is already in the group | `400 AddressesAlreadyExist` |
| A removed address is not in the group | `404 AddressesNotFound` |
| An entry is not an address | `400 AddrFormatError` |
| The action has no body or no `addresses` list | `500 HTTPInternalServerError` |

A refused action changes nothing. Both actions also report `shared`, whether a
policy shares the group with the caller's project, and an integer
`standard_attr_id`. No other response carries them. See the
[action response].

Each address added or removed raises `revision_number` by one, so a group
created with three addresses starts at `3`. Repeated spellings of one subnet
count once. See the [address transactions].

## Use in security group rules

A rule names a group with `remote_address_group_id`; see
[security group rules](network-security.md#rule-remote-address-groups).
Deleting a group that any rule names returns `409 AddressGroupInUse`.

## Lists

Lists accept `id`, `name`, `description`, `project_id`, `tenant_id`,
`fields`, `limit`, `marker`, `page_reverse`, and
[sort pairs](network.md#sort-a-list). Other parameters return `400`.

## Access

A project sees its own groups and groups shared with it. `admin` and
`service` see every project's groups. Creating, changing, and deleting a group, including both address
actions, needs the `member` role in the owning project or `admin`, as the
[policy rules] declare. See [Networking policy](network-policy.md).

## Sharing

Create an [RBAC policy](network-rbac.md) with `object_type: "address_group"`,
`action: "access_as_shared"`, and the target project; `*` needs `admin`.
Only the owner or `admin` can share a group. Projects it is shared with can
read it and name it in their security group rules, but a change or delete
returns `403`. Only the [address actions](#addresses) report `shared`. Deleting a group removes
its policies. SandStack advertises `rbac-address-group`.

A policy cannot be deleted or moved while its target project has a rule that
names the group, unless a `*` policy still covers it. Removing a `*` policy
needs a policy for every project with such a rule, the owner included. The
response is `409 RbacPolicyInUse` with `project_id=<target>`. See the
[sharing checks].

[action response]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L224-L269
[address transactions]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/address_group_db.py#L84-L149
[sharing checks]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/rbac_db.py#L152-L263
[definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/address_group.py#L27-L69
[database mixin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/address_group_db.py#L31-L172
[policy rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/address_group.py
