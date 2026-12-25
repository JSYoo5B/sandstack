# Use Block Storage generic volume groups

[Block Storage sandbox](volume.md)

SandStack serves Cinder's generic volume group APIs. It starts with one
group type, `default_cgsnapshot_type`, which Cinder's initial database
migration creates and reserves for [consistency
groups](#consistency-groups). An administrator creates other group types,
and project members create groups of them. The reference LVM driver
implements no group operation, and Cinder then serves every group of
another type with its own generic implementation. See the [Cinder initial
group type], the [Cinder reserved group type check], and the [Cinder
generic group manager].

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

A description with a control character or a character outside the Basic
Multilingual Plane returns `400`, and the message ends with Cinder's full
[description pattern]. Cinder builds the pattern from Python's Unicode
data; SandStack uses Unicode 16.0, as CPython 3.14 does, so the ranges
differ slightly from a Cinder on an older Python.

For an action, `POST .../action` peeks at the body first, as [attachment
actions](volume-attachments.md#complete-an-attachment) do: an empty body or
one without `Content-Type` names the action `None`, a number, boolean,
`null`, or one-element array or string returns `404`, and a body with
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
| `GET /group_types` | `200` |
| `GET /group_types/{id}` | `200` `{"group_type": {...}}` |
| `GET /group_types/default` | `404` `Default group type can not be found.` |
| `GET /group_types/{other}` | `404` `Group type <id> could not be found.` |
| `POST /group_types` | `202`, or `409` `Group Type <name> already exists.` |
| `PUT /group_types/{id}` | `200` |
| `DELETE /group_types/{id}` | `202`, or `400` while a group has the type |
| `GET`, `POST /group_types/{id}/group_specs` | `200`, `202` |
| `GET`, `PUT`, `DELETE /group_types/{id}/group_specs/{key}` | `200`, `200`, `202` |

Every change and every `group_specs` request is for administrators;
members get `403` `forbidden` `Policy doesn't allow <rule> to be
performed.` after the schema check. Members see public types only, and
`group_specs` appears in a type view only for administrators. The
reserved type's ID is a fixed SandStack UUID; Cinder generates one per
deployment, so clients should read it from the list. No default group type
is configured. See the [Cinder group types controller], [Cinder group
specs controller], [Cinder group type view], and [Cinder group type
policies].

For members the list ignores filters. Administrators see public types
unless `is_public` is `false` or `none`. It checks `limit`, `offset`, and the sort parameters with
the messages in [List queries](#list-queries), checks the sort direction
and then the sort key against the group type columns, breaks ties by
creation time and ID in the first direction, and never rejects
a `marker`: an unknown marker returns the whole list, and the type's own
ID returns an empty list. A `limit` no greater than the page length adds
`group_type_links` with a `next` link carrying the last ID as `marker`.
See the [Cinder group type list] and [Cinder group type marker lookup].

## Groups (3.13)

| Request | Response |
| --- | --- |
| `GET /groups`, `GET /groups/detail` | `200`, with `group_links` when the page fills `limit` |
| `GET /groups/{id}` | `200`, or `404` `Group <id> could not be found.` |
| `POST /groups` | `202` `{"group": {"id", "name"}}` |
| `PUT /groups/{id}` | `202` |
| `POST /groups/{id}/action` `delete` | `202` |
| `DELETE /groups/{id}` | `202` with the `delete` action body, see [Routes without a method](#routes-without-a-method) |
| `POST /groups/{id}/action` `reset_status` (3.20) | `202` for administrators |
| `POST /groups/{id}/action` replication actions (3.38) | `400`, see [Replication actions](#replication-actions) |
| `POST /groups/action` `create-from-src` (3.14) | `202` `{"group": {"id", "name"}}` |

The generic routes hide consistency groups from lists, and show, update,
and `delete` return `400` `Group_type <id> is reserved for migrating CGs
to groups. Migrated group can only be operated by CG APIs.` for one.

`POST /groups` checks the schema, the group type name, the reserved type,
the volume types, the group type, the availability zone, and the `groups`
quota in that order. The group is `available` at once. It is `error` when
no backend satisfies its volume types or the volume service is disabled.

A group view adds `group_snapshot_id` and `source_group_id` from 3.14,
`volumes` with `list_volume=true` from 3.25, `replication_status`
`disabled` from 3.38, and `project_id` for administrators from 3.58.

`add_volumes` and `remove_volumes` take comma-separated volume IDs. A
volume to add must be `available` or `in-use`, belong to the group's
project, have one of its volume types, and be in no group. A member who names
another project's volume is told that it cannot be found. A change of
volumes requires an `available` group. A change of name or description
alone also makes the group `available`.

`delete` requires `"delete-volumes": true` for a group with volumes, and
then deletes them. It returns `400` while a volume is attached or has a
snapshot. See the [Cinder groups controller], [Cinder group service], and
[Cinder group action policies].

### Group copies

`create-from-src` takes `group_snapshot_id` or `source_group_id`. It looks
the source up, refuses the reserved group type, applies `group:create`, and
then follows the table below. The new group takes the source group's type,
volume types, and availability zone, and gets one volume of the same size
and type for each member of the source. The group and its volumes are
`available` at once, and a bootable source gives a bootable volume.

| Condition | Status | Message |
| --- | --- | --- |
| The `groups` quota is used up | `400` | `Maximum number of groups allowed (<n>) exceeded` |
| The source group was never placed, or no backend can hold the copy | `400` | `Invalid Group: No valid host to create group <new id>.` The new group stays in `creating`. |
| The source has no member | `400` | `Invalid Group: Group snapshot is empty. No group will be created.` or `... Source Group is empty. ...` |
| A source snapshot is not `available` | `400` | `Invalid snapshot: Originating snapshot status must be one of 'available' values` |
| A source volume is not `available` or `in-use` | `400` | `Invalid volume: Originating source volume status must be one of 'available, in-use' values` |
| The new volumes exceed a quota | `400` | the quota message |
| A member's type is limited to other [availability zones](volume-discovery.md#limit-a-type-to-availability-zones) | `400` | the zone message |

Every refusal after `No valid host` removes the new group and its volumes,
but still adds one to the project's `groups` usage. Cinder commits that
quota first and does not return it, so repeated failures can use the quota
up. See the [Cinder group copy quota] and [Cinder group copy cleanup].

A copy from a group snapshot checks only the per-volume size limit and the
`volumes` and `volumes_<type>` quotas. As in Cinder, it reserves no
gigabytes, so it succeeds although `gigabytes` is used up
([quota reservation](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L678-L708),
[group service](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/group/api.py#L280-L330)).
The recorded `gigabytes` and `gigabytes_<type>` usage does not grow either,
in [limits](volume-limits.md) and in quota sets with `usage`. Deleting such a
volume, including when a later member of the same copy fails, still subtracts
its size, stopping at zero
([volume deletion](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L1037-L1064),
[usage commit](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L1837-L1865)).
Renaming the volume type recounts its `gigabytes_<type>` usage.

A source volume that is `in-use` passes these checks, but the copy and its
volumes end in `error`.

The `No valid host` refusal comes from the API after Cinder has recorded the
new group, and no Cinder service moves that group on. It stays `creating`
with or without `SANDSTACK_COMPLETE_VOLUME_OPERATIONS`; delete it with
`"delete-volumes": true`, or reset its status. While a copy is `creating`, its source group cannot
be deleted. See the [Cinder group service] and [Cinder volume manager].

### Replication actions

`enable_replication`, `disable_replication`, `failover_replication`, and
`list_replication_targets` look the group up, apply their own policy, and
refuse the group:

| Group | Message |
| --- | --- |
| Its type sets neither `group_replication_enabled` nor `consistent_group_replication_enabled` to `<is> True` | `Invalid group type: Group <id> is not a replication group type.` |
| A volume type lacks a true `replication_enabled` spec | `Invalid volume type: Volume type <type id> does not have 'replication_enabled' spec key set to '<is> True'.` |
| `enable` or `failover` on a group not `available` | `Invalid Group: Group <id> status must be ['available'], but current status is: <status>. Cannot <verb> replication.` |
| `disable` on a group neither `available` nor `error` | the same with `['available', 'error']` |
| `disable_replication` | `Invalid Group: Group <id> replication status must be ['enabled', 'error'], but current status is: disabled. Cannot disable replication.` |
| `failover_replication` | the same with `['enabled', 'failed-over']` and `failover` |
| `enable_replication` with a volume neither `available` nor `in-use` | `Invalid volume: Volume <volume id> status must be ['available', 'in-use'], but current status is: <status>. Cannot enable replication.` |
| `enable_replication` with any other volume | `Invalid volume: Volume <volume id> replication status must be ['disabled', 'enabled'], but current status is: None. Cannot enable replication.` |
| `enable_replication` on an empty group, or `list_replication_targets` | `SandStack does not support replication groups.` |

See the [Cinder group service] and [Cinder group action policies].

## Group snapshots (3.14)

| Request | Response |
| --- | --- |
| `GET /group_snapshots`, `GET /group_snapshots/detail` | `200`, with `group_snapshot_links` when the page fills `limit` |
| `GET /group_snapshots/{id}` | `200`, or `404` `GroupSnapshot <id> could not be found.` |
| `POST /group_snapshots` | `202` `{"group_snapshot": {"id", "name", "group_type_id"}}` |
| `DELETE /group_snapshots/{id}` | `202` |
| `POST /group_snapshots/{id}/action` `reset_status` (3.19) | `202` for administrators |

A member whose volume type is private and no longer open to the token's
project refuses a non-administrator's create with `404`
`Volume type <id> could not be found.` before any quota is checked, and
nothing is kept
([type lookup](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L4416-L4432),
[snapshot reservation](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1141-L1174)).

A group snapshot takes one snapshot of every volume in the group, attached
or not. Each carries the group snapshot's name, description, and
`group_snapshot_id`, which snapshot views report from 3.14. The group
snapshot and its snapshots are `available` at once. Detail views add
`project_id` for administrators from 3.58.

Create checks the schema, the group, the reserved type, the policy, and
then the following. Each member volume must also pass
`volume:create_snapshot` for its own project before its state is checked.
A volume transferred to another project stays in its group, so a caller
without access to that project gets `403` and no group snapshot or
snapshot is recorded. Delete checks no per-snapshot policy.

| Condition | Status | Message |
| --- | --- | --- |
| The backend is frozen | `400` | `Invalid input received: Modification operations are not allowed on frozen storage backends.` |
| The group has no volume, or is `creating` or `updating` | `400` | `Invalid Group: Source group cannot be empty or in 'creating' or 'updating' state. No group snapshot will be created.` |
| A volume is unscheduled, in `maintenance`, migrating, `error`, or `replica_*` | `400` | `Invalid volume: ...` |
| The member snapshots exceed the `snapshots` or `gigabytes` quota | `413` | the snapshot quota message |

Delete removes the member snapshots. It requires a group snapshot that is
`available` or `error` and that no `creating` group copies; otherwise it
returns `400` `Invalid GroupSnapshot: ...`. While the group snapshot
exists, a member snapshot cannot be deleted on its own, force deleted,
unmanaged, or removed by a cascading volume delete, and its group cannot
be deleted. A group snapshot of `default_cgsnapshot_type` is served only
by `/cgsnapshots`: the lists hide it, and show and delete return `400`.

The `reset_status` status must be a group snapshot status; otherwise
Cinder returns `400` `Invalid GroupSnapshot Status: ...`. See the [Cinder
group snapshots controller at this commit], [Cinder group service], and
[Cinder snapshot service].

## Routes without a method

Cinder's router also maps these requests to controllers that have no
method of that name. A body with an unsupported `Content-Type` returns
`415` first. See the [Cinder API router] and [Cinder method lookup].

| Request | Response |
| --- | --- |
| `DELETE /groups/{id}` | Runs the `delete` action: `202` with `{"delete": {...}}`, `404` below 3.13, `500` `computeFault` without a body |
| `PUT /group_snapshots/{id}` | `400` `There is no such action: update. Verify the request body and Content-Type header and try again.` |
| `POST /consistencygroups/{id}/action`, `PUT /cgsnapshots/{id}` | `404` `The resource could not be found.` |

The `400` and the last `404` do not depend on the microversion or on
whether the resource exists.

## Consistency groups

`/consistencygroups` and `/cgsnapshots` are Cinder's deprecated APIs over
groups of `default_cgsnapshot_type`. They have no minimum version. The
reference LVM driver implements no group or consistency group operation,
so a new group is placed on the backend and then reports `status`
`error`. A group whose volume types no backend satisfies, or that is
created while the volume service is disabled, is never placed. Each group
counts against the `groups` quota, default 10. See the [Cinder
consistency groups controller], [Cinder v3 consistency groups
controller], [Cinder group service], and [Cinder volume manager].

| Request | Response |
| --- | --- |
| `GET /consistencygroups`, `/detail` | `200`, with `consistencygroup_links` when the page fills `limit` |
| `GET /consistencygroups/{id}` | `200`, or `404` `Group <id> could not be found.` |
| `POST /consistencygroups` | `202` `{"consistencygroup": {"id", "name"}}` |
| `POST /consistencygroups/create_from_src` | see below |
| `PUT /consistencygroups/{id}`, `/{id}/update` | `202` or `400` |
| `DELETE /consistencygroups/{id}`, `POST /{id}/delete` | `202` |
| `GET /cgsnapshots`, `/detail` | `200` |
| `GET`, `DELETE /cgsnapshots/{id}` | `200`, `202`, or `404` `GroupSnapshot <id> could not be found.` |
| `POST /cgsnapshots` | `202` `{"cgsnapshot": {"id", "name"}}` |

Create requires `volume_types`, a comma-separated string of names or IDs.
It returns `400` `volume_types must be provided to create consistency
group <name>.` when empty, `404` for an unknown type, `400` for a zone
other than `nova`, and `413` `overLimit` `Maximum number of groups allowed
(<n>) exceeded` over quota.

Delete requires a JSON body: `null`, `{}`, or
`{"consistencygroup": {"force": <boolean>}}`. Without one it returns `500`
`computeFault`, as Cinder does. Delete removes a group that was never
placed. A placed group stays, with `status` `error`, because the driver
cannot delete it. A group with volumes needs `"force": true`; the volumes
stay too, in `error`. The group and its volumes keep counting against their
quotas. See the [Cinder group deletion].

An update that changes only `name` or `description` also sets `status`
`available`. `add_volumes` then accepts an eligible volume, fails in the
driver, and leaves both the group and that volume in `error`, without
adding the volume. `remove_volumes` fails the same way: the named volumes
end in `error` and stay in the group. From 3.6,
`PUT /consistencygroups/{id}` accepts empty strings; `/{id}/update` does
not.

`/cgsnapshots` serves the group snapshots of every group type, and names
the group as `consistencygroup_id`. Create follows the group snapshot
checks above. The list reads only `limit` and `offset`.

A cgsnapshot of a consistency group and its member snapshots stay in
`creating`: the driver raises `NotImplementedError`, and Cinder's group
snapshot code handles only its own exceptions. While it exists, the group
cannot be deleted. Deleting it returns `400` until an administrator resets
its status with `POST /group_snapshots/{id}/action`; it and its snapshots
then stay in `deleting`. See the [Cinder group snapshot creation] and
[Cinder group snapshot deletion].

`create_from_src` takes a `cgsnapshot_id` or a `source_cgid` of any group
type, looks it up, and follows the [group copy](#group-copies) table. It
answers `202` `{"consistencygroup": {"id", "name"}}`. The copy of a
consistency group and its volumes end in `error`, because the driver cannot
copy it.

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

A `marker` only gives a position in the order, so the list continues after it
even when the filters exclude it. For group snapshots it may name one of
another project.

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

`POST /volumes` with a `group_id` adds the new volume to the group. It
requires a `volume_type` the group supports and a group that is
`available` or `creating`. The refusal of another type prints the whole type,
including its extra specs, in the [notation of Cinder's object
library][oslo object text]. An unknown group returns `404` `Group <id>
could not be found.` The [check
order](volume-sources.md#check-order) lists when each is reported. A placed volume in a group cannot be deleted, retyped, or
migrated on its own; each request returns `400`. From 3.13 volume details report `group_id`, and the
`group_id` list filter matches it. See the [Cinder volume create] and
[Cinder volume create schema].

At every version `consistencygroup_id` names a group of any type in the same
way; a `group_id` wins over it. Cinder [looks up both][Cinder group lookups],
`consistencygroup_id` first, so either one can return the `404`. The volume of a consistency group reaches
`available`, and volume details report the group as `consistencygroup_id`
too. A new consistency group is in `error`, so rename it first to make it
`available`. A group that was never placed returns `400` `Invalid volume:
volume is not assigned to a host`, also for `add_volumes`. The refused create
leaves a volume in `creating` in the group, which uses no quota.

`DELETE /volumes/{id}` removes a volume that has no host at once, whatever its
status, even while it is in a group or after that group is gone. It lowers the
volume and gigabyte usage, although a refused create has already returned it.
Usage never goes below zero. See the [Cinder volume cast],
[Cinder volume entry], [Cinder volume view], and [Cinder unplaced deletion].

From 3.13 the schema requires `group_id` to be `null` or a string of at
most 255 characters. Below 3.13 the schema ignores it, so a longer string,
a number, or a boolean is looked up as it is and returns `404`, for
example `Group 5 could not be found.` or `Group True could not be found.`
See the [Cinder group lookup].

## Differences

- A group copy reaches its final status at once, and its volumes skip
  `creating`.
- A failed group copy leaves no volume and no group, except the `creating`
  group that no backend takes.
- A group snapshot reaches its final status at once, and its snapshots
  skip `creating`.
- Deleting a volume without a host still returns `400` when it has attachments.
  Cinder deletes it.
- A generic group reaches its final status at once.
- No group replicates data; see the
  [replication actions](#replication-actions).
- A consistency group reaches its final status at once, without passing
  through `creating` or `deleting`.
- Group and consistency group list filters compare modeled columns; a
  filter on another column returns nothing.
- SandStack reports a group type ID that stays the same across runs.
- Below 3.13 Cinder passes an array or object `group_id` to the database. An
  array of two or more plain values fails with `500` as in Cinder. For any
  other array or an object the answer depends on the database driver, and
  SandStack returns its volume request error. A number or boolean is never
  matched against the start of a group ID, as MySQL's type conversion can do.
- List filters and sort keys are checked against model columns only.

## Sources and verification

This scenario follows Cinder commit
`e44a02bac805e89eacaf0cf0c0837396c1d94f75`, verified as the latest
upstream commit when implemented. Group list, show, create, update, and
action policies allow project members, so every fixture token passes them.

Generic groups follow Cinder commit
`a04d1ae208d2fb1273064cce13d83e2756fc598f`. Raw HTTP tests cover group
type management and the group lifecycle with its volumes. Gophercloud
v2.15.0 has no client for these APIs.

Raw HTTP tests against the assembled server cover the generic `404`
below each route's version, the group type list, show, default lookup,
pagination, and next link, every member refusal with its schema
errors, the empty group and group snapshot lists with every row of the
query table, the group create order, the update and action schemas and
lookups, `create-from-src`, group snapshot schema and lookup errors, and
the group lookup during volume create. Application tests cover the group
create order and that a refused volume is not created. These are
source-backed checks against SandStack; no reference OpenStack deployment
was run.

Consistency groups follow Cinder commit
`a04d1ae208d2fb1273064cce13d83e2756fc598f`. Raw HTTP tests cover their
create, list, update, delete, copy, and cgsnapshot refusals, replication
refusals, the refusals for grouped volumes, group copies
from a group, a group snapshot, and a cgsnapshot, group
snapshot and cgsnapshot creation and deletion, a group that
is never placed, adding a volume, the generic group routes, the
administrator reset, and the `groups` quota.

Volumes in a consistency group, their cgsnapshots and copies, and the quota
of a failed copy follow Cinder commit
`b6b0b13f4b7d62ca15f0464160c85976522270b8`. Raw HTTP tests cover them.

The description pattern, the `group_id` checks of volume create, and the
[routes without a method](#routes-without-a-method) follow Cinder commit
`b6b0b13f4b7d62ca15f0464160c85976522270b8`. Raw HTTP tests cover them. The
pattern is compared with a digest computed by CPython 3.14.10.

[Cinder group copy quota]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/group/api.py#L250-L251
[Cinder group copy cleanup]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/group/api.py#L330-L348
[Cinder group deletion]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L3873-L3883
[Cinder group snapshot creation]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L4207-L4262
[Cinder group snapshot deletion]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L4377-L4434
[Cinder volume cast]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L824-L829
[Cinder unplaced deletion]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L429-L460
[Cinder volume entry]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L629-L642
[Cinder volume view]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/views/volumes.py#L168-L176
[description pattern]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/validation/parameter_types.py#L28-L117
[Cinder API router]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/router.py#L211-L289
[Cinder method lookup]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L852-L1010
[Cinder group lookup]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L7423-L7433
[Cinder group snapshots controller at this commit]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/group_snapshots.py
[Cinder snapshot service]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py
[Cinder generic group manager]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py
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
[Cinder consistency groups controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/consistencygroups.py
[Cinder v3 consistency groups controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/consistencygroups.py
[Cinder group service]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/group/api.py
[Cinder volume manager]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py
[oslo object text]: https://github.com/openstack/oslo.versionedobjects/blob/903ba23765c8024caa81766fe6965263c90bd09a/oslo_versionedobjects/base.py#L490-L509
[Cinder group lookups]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L421-L434
