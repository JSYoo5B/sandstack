# Use Block Storage generic volume groups

[Block Storage sandbox](volume.md)

SandStack serves Cinder's generic volume group APIs as a default Cinder
deployment presents them to a project member. That deployment has one
group type, `default_cgsnapshot_type`, which Cinder's initial database
migration creates and reserves for migrating consistency groups. Members
cannot create group types, and Cinder refuses to create a group of the
reserved type, so no group or group snapshot can exist. Lists are empty,
lookups return `404`, and a group create returns the error Cinder reports
for the requested types. See the [Cinder initial group type] and the
[Cinder reserved group type check].

Use the project token and endpoint from the [Block Storage
sandbox](volume.md) and send `OpenStack-API-Version`. Below the version
named in each section, every route returns Cinder's generic `404`
`itemNotFound` `The resource could not be found.` Gophercloud v2.15.0 has
no group, group type, or group snapshot package, and its volume
`CreateOpts` has no `group_id`; send these requests through the
`block-storage` service client with `ServiceClient.Microversion` set.

## Request bodies

Request bodies follow Cinder's JSON schemas. A body that is not JSON
returns `400` `Malformed request body`. A schema violation returns `400`
with Cinder's message, for example `Invalid input for field/attribute
volume_types. Value: []. [] should be non-empty`, or `'group' is a
required property` at the top level. The first violation in Cinder's
keyword order is reported. See the [Cinder schema validator] and the
[Cinder group schemas], [Cinder group type schemas], [Cinder group spec
schemas], and [Cinder group snapshot schemas].

For an action, `POST .../action` peeks at the body first: a body with
more than one key returns `Malformed request body`, and an unknown action
returns `400` `There is no such action: <name>. Verify the request body
and Content-Type header and try again.` at every version. A known action
then checks its version, then its schema. `create-from-src` sent to
`/groups/{id}/action`, or a group member action sent to `/groups/action`,
returns WebOb's generic `400` after the schema check, because Cinder
calls the method with the wrong arguments. See the [Cinder action
dispatch].

## Group types (3.11)

| Request | Response |
| --- | --- |
| `GET /group_types` | `200` with the one public type |
| `GET /group_types/{id}` | `200` `{"group_type": {...}}` for the listed ID |
| `GET /group_types/default` | `404` `Default group type can not be found.` |
| `GET /group_types/{other}` | `404` `Group type <id> could not be found.` |
| `POST /group_types` | schema, then `403` `group:group_types:create` |
| `PUT /group_types/{id}` | schema, then `403` `group:group_types:update` |
| `DELETE /group_types/{id}` | `403` `group:group_types:delete` |
| `GET /group_types/{id}/group_specs` | `403` `group:group_types_specs:get_all` |
| `POST /group_types/{id}/group_specs` | schema, then `403` `group:group_types_specs:create` |
| `GET /group_types/{id}/group_specs/{key}` | `403` `group:group_types_specs:get` |
| `PUT /group_types/{id}/group_specs/{key}` | schema, then `403` `group:group_types_specs:update` |
| `DELETE /group_types/{id}/group_specs/{key}` | `403` `group:group_types_specs:delete` |

The type has `name` `default_cgsnapshot_type`, `description` `Default
group type for migrating cgsnapshot`, and `is_public` `true`. Its ID is a
fixed SandStack UUID; Cinder generates one per deployment, so clients
should read it from the list. Members do not see `group_specs`, which
Cinder shows only to administrators. No default group type is
configured. A refusal is `403` `forbidden` `Policy doesn't allow <rule>
to be performed.` See the [Cinder group types controller], [Cinder group
specs controller], [Cinder group type view], and [Cinder group type
policies].

The list ignores filters, because Cinder only applies `is_public=True`
for members. It checks `limit`, `offset`, and the sort parameters with
the messages in [List queries](#list-queries), checks the sort direction
and then the sort key against the group type columns, and never rejects
a `marker`: an unknown marker returns the whole list, and the type's own
ID returns an empty list. A `limit` no greater than the page length adds
`group_type_links` with a `next` link carrying the last ID as `marker`.
See the [Cinder group type list] and [Cinder group type marker lookup].

## Groups (3.13)

| Request | Response |
| --- | --- |
| `GET /groups`, `GET /groups/detail` | `200` `{"groups": []}` |
| `GET /groups/{id}` | `404` `Group <id> could not be found.` |
| `POST /groups` | see below |
| `PUT /groups/{id}` | schema, then `404` for the group |
| `POST /groups/{id}/action` `delete` | schema, then `404` for the group |
| `POST /groups/{id}/action` `reset_status` (3.20) | schema, then `404` for the group |
| `POST /groups/{id}/action` `enable_replication`, `disable_replication`, `failover_replication`, `list_replication_targets` (3.38) | schema, then `404` for the group |
| `POST /groups/action` `create-from-src` (3.14) | schema, then `404` for the source |

`reset_status` accepts a status Cinder lists for group snapshots, so
`in-use` returns `400` `Invalid Group Status: Group status: in-use is
invalid, valid status are: (...)`. `create-from-src` looks up
`group_snapshot_id` with `404` `GroupSnapshot <id> could not be found.`,
or `source_group_id` with the group `404`. The group administrator rule
for `reset_status` is never reached, because the lookup fails first. See
the [Cinder groups controller] and [Cinder group action policies].

`POST /groups` checks the schema and then follows Cinder's order:

| Order | Condition | Status | Message |
| --- | --- | --- | --- |
| 1 | `group_type` is not UUID-like and names no type | `404` | `Group type with name <name> could not be found.` |
| 2 | The type is `default_cgsnapshot_type`, by name or ID | `400` | `Group_type <id> is reserved for migrating CGs to groups. Migrated group can only be operated by CG APIs.` |
| 3 | A volume type name is unknown | `404` | `Volume type with name <name> could not be found.` |
| 3 | A UUID-like volume type is unknown | `404` | `Volume type <id> could not be found.` |
| 4 | The UUID-like group type is unknown | `404` | `Group type <id> could not be found.` |

A request that passes row 2 names a type other than the reserved one, and
no such type exists, so every create ends at row 3 or 4 before Cinder
reads the availability zone or reserves quota. See the [Cinder group
create] and [Cinder group type lookup].

From 3.25 a group view can include volumes with `list_volume=true`. No
group exists, so the parameter only matters to the list query, where it
is removed before filters are checked.

## Group snapshots (3.14)

| Request | Response |
| --- | --- |
| `GET /group_snapshots`, `GET /group_snapshots/detail` | `200` `{"group_snapshots": []}` |
| `GET /group_snapshots/{id}`, `DELETE /group_snapshots/{id}` | `404` `GroupSnapshot <id> could not be found.` |
| `POST /group_snapshots` | schema, then `404` `Group <group_id> could not be found.` |
| `POST /group_snapshots/{id}/action` `reset_status` (3.19) | schema, then `404` for the group snapshot |

The `reset_status` status must be a group snapshot status; otherwise
Cinder returns `400` `Invalid GroupSnapshot Status: ...`. See the [Cinder
group snapshots controller].

## List queries

Group lists check the query in Cinder's order and return the first
error. Group snapshot lists ignore the query below 3.29.

| Order | Condition | Status | Message |
| --- | --- | --- | --- |
| 1 | `limit` is not an integer or is negative | `400` | `limit param must be an integer` or `limit param must be positive` |
| 2 | `offset` is not an integer, is negative, or exceeds 2147483647 | `400` | `offset must be an integer`, `offset must be >= 0`, or `offset must be <= 2147483647` |
| 3 | `sort` together with `sort_key` or `sort_dir` | `400` | `The 'sort_key' and 'sort_dir' parameters are deprecated and cannot be used with the 'sort' parameter.` |
| 4 | From 3.31, a non-ASCII filter key | `400` | `Filter keys can only contain ASCII characters.` |
| 4 | From 3.31, a filter not configured for `group` (`name`) or `group_snapshot` (`name`, `status`, `group_id`) | `400` | `Invalid filters <keys> are found in query options.` |
| 5 | A sort direction other than `asc` or `desc` | `400` | `Invalid input received: Unknown sort direction, must be 'desc' or 'asc'.` |
| 6 | A `marker` is present | `404` | `Group <marker> could not be found.` or `GroupSnapshot <marker> could not be found.` |
| 7 | A sort key that is not a column | `400` | `Invalid input received: Invalid sort key` |

`all_tenants` is dropped from 3.31, `with_count` is a filter and is
rejected, and `key~` filters stay rejected at 3.34 because none are
configured. Before 3.31, a filter that is not a column, or a `metadata`
filter, returns the empty list: for groups after row 5 and before row 6,
for group snapshots before row 5. Before 3.31, groups also treat `host`
and `backend_match_level` as valid filters. See the [Cinder pagination parameters], [Cinder
sort parameters], [Cinder filter rejection], [Cinder default resource
filters], [Cinder group list query], [Cinder group snapshot list query],
[Cinder model filter check], [Cinder sort direction check], and [Cinder
sort key check].

## Volumes in a group

`POST /volumes` with a non-null `group_id`, or a `consistencygroup_id`,
looks the group up after the volume type, `snapshot_id`, and
`source_volid` lookups and returns `404` `Group <id> could not be found.`
`consistencygroup_id` is looked up first. Cinder reads `group_id` at
every version, so the lookup also runs below 3.13; the size, image, and
availability zone checks come later and are not reached. From 3.13 volume
details report `group_id` as `null`; see [Volume changes by
microversion](volume-microversion-changes.md). See the [Cinder volume
create] and [Cinder volume create schema].

## Differences

- SandStack reports a group type ID that stays the same across runs.
- SandStack does not check Cinder's description character pattern, so a
  description with non-printable characters is accepted by the schema
  step.
- A `group_id` longer than 255 characters at 3.13 or later, or a
  non-string `group_id` below 3.13, returns SandStack's volume request
  error instead of Cinder's.
- List filters and sort keys are checked against model columns only.
- Route-level operations that Cinder dispatches to a missing method, such
  as `DELETE /groups/{id}` and `PUT /group_snapshots/{id}`, are not served.
- Show, mutation, and action routes require an empty query string, as
  other SandStack Block Storage member operations do.

## Sources and verification

This scenario follows Cinder commit
`e44a02bac805e89eacaf0cf0c0837396c1d94f75`, verified as the latest
upstream commit when implemented. Group list, show, create, update, and
action policies allow project members, so every fixture token passes them.

Raw HTTP tests against the assembled server cover the generic `404`
below each route's version, the group type list, show, default lookup,
pagination, and next link, every administrator refusal with its schema
errors, the empty group and group snapshot lists with every row of the
query table, the group create order, the update and action schemas and
lookups, `create-from-src`, group snapshot create and `reset_status`, and
the group lookup during volume create. Application tests cover the group
type fixture, the create order, and that no volume is created. These are
source-backed checks against SandStack; no reference OpenStack deployment
was run, and Gophercloud v2.15.0 has no client for these APIs.

[Cinder initial group type]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/migrations/versions/921e1a36b076_initial.py#L1031-L1059
[Cinder reserved group type check]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/group_types.py#L141-L164
[Cinder schema validator]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L439-L458
[Cinder group schemas]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/groups.py#L23-L173
[Cinder group type schemas]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/group_types.py#L23-L61
[Cinder group spec schemas]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/group_specs.py#L18-L43
[Cinder group snapshot schemas]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/group_snapshots.py#L23-L59
[Cinder action dispatch]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L852-L1010
[Cinder group types controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/group_types.py#L54-L221
[Cinder group specs controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/group_specs.py#L48-L128
[Cinder group type view]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/group_types.py#L22-L42
[Cinder group type policies]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/group_types.py#L22-L155
[Cinder group type list]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L4664-L4726
[Cinder group type marker lookup]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L4773-L4785
[Cinder groups controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/groups.py#L55-L421
[Cinder group action policies]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/group_actions.py#L56-L118
[Cinder group create]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/group/api.py#L109-L131
[Cinder group type lookup]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L4922-L4970
[Cinder group snapshots controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/group_snapshots.py#L55-L221
[Cinder pagination parameters]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L63-L118
[Cinder sort parameters]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L141-L188
[Cinder filter rejection]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L455-L504
[Cinder default resource filters]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/etc/cinder/resource_filters.json
[Cinder group list query]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L7452-L7508
[Cinder group snapshot list query]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L7983-L8075
[Cinder model filter check]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L7807-L7830
[Cinder sort direction check]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L3158-L3229
[Cinder sort key check]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/common/sqlalchemyutils.py#L115-L128
[Cinder volume create]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L350-L431
[Cinder volume create schema]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volumes.py#L24-L77
