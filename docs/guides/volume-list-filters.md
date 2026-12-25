# Microversioned list filters in the Block Storage sandbox

[Block Storage sandbox](volume.md)

The volume detail list, both snapshot lists, and both backup lists apply
Cinder's filter rules for the requested `OpenStack-API-Version`. This page describes
the rules for project members. An admin token skips the filter allowlist
and can list every project with `all_tenants`; see [lists across
projects](volume-administration.md#lists-across-projects). Request a microversion with the `volume` header entry; in
Gophercloud v2.15.0, set `ServiceClient.Microversion`.

## Filters before API 3.31

Below 3.31, each list keeps only the filters enabled for its resource and
version and silently drops every other query key, including
`all_tenants`, `project_id`, and misspelled keys. Pagination and sort
parameters are read first and keep their own validation.

| Resource | Filters kept |
|---|---|
| Volume | `name`, `status`, `metadata`, `bootable`, `migration_status`, `availability_zone`, `size`, `consumes_quota`; `group_id` from 3.10 |
| Snapshot | `name`, `status`, `volume_id`; `metadata` from 3.22 |
| Backup | `name`, `status`, `volume_id` |

The volume `created_at` and `updated_at` filters are dropped below 3.31.
A volume `consumes_quota` filter below 3.31 reaches the database
unconverted and selects no volumes, as in Cinder.

## Filters that name no column

A filter key that names no database column, a dictionary filter whose value is
not a dictionary, and the repeated `name` or `consumes_quota` below select
nothing before Cinder reads the marker or the sort key. The list returns `200`
and empty even with an unknown `marker` or `sort`. Other filters that select
nothing, such as `cluster_name`, still check both. See the [pagination query].

A marker must name a resource the request can read: any project's for an
administrator, and the token's project for a member, except that a volume
marker may name any project's volume.

[pagination query]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2960-L3016

## Filters from API 3.31

From 3.31, every query key other than `marker`, `limit`, `offset`, `sort`,
`sort_key`, and `sort_dir` is a filter. A key outside the resource's
configured list returns `400` with
`Invalid filters <keys> are found in query options.`, listing the keys in
query order. `all_tenants` is ignored. A key with non-ASCII characters
returns `400` with `Filter keys can only contain ASCII characters.`.
Before 3.45, `with_count` is an ordinary filter key and is rejected.
From 3.45, the volume, snapshot, and backup lists read it as described in
[List counts](volume-microversion-changes.md#list-counts).

| Resource | Configured filters |
|---|---|
| Volume | `name`, `status`, `metadata`, `bootable`, `migration_status`, `availability_zone`, `group_id`, `size`, `created_at`, `updated_at`, `consumes_quota` |
| Snapshot | `name`, `status`, `volume_id`, `metadata`, `availability_zone`, `consumes_quota` |
| Backup | `name`, `status`, `volume_id` |

These lists match Cinder's default `resource_filters.json`. API 3.34 adds
`key~` filters only when the deployment configures them; the default file
configures none, so SandStack adds nothing for 3.34.

## Filter values

`name` matches exactly without conversion. Other volume filter values are
evaluated as Python literals when they parse: `'available'` matches
`available`, `2` and `2.0` match a size of 2, and `None` matches an unset
field. Text that does not parse is used as is. Each SandStack volume is in
zone `nova` and consumes quota. `group_id` matches the volume's
[group](volume-groups.md), and `group_id=None` selects the volumes
outside a group. `migration_status=None` selects the volumes without a
migration status, which includes one reset to `none`. Another value
selects the volumes that hold it: `starting`, `success`, or `error` after a
[migration](volume-administration.md#migration), or any value that `os-reset_status`
set. A project member can use the filter although only an administrator's
view shows the field. See the [Cinder status reset] and the [Cinder volume
filters].

A list, tuple, or set literal of strings, numbers, booleans, or `None`
selects the volumes whose value it contains, as in
`availability_zone=['nova','other']`. `None` inside it and an empty one match
no volume. `size` also takes digits in quotes, as in `size='2'`.
Dictionaries and nested literals also select nothing; Cinder's answer to
them depends on the database. Text in
brackets that is not a Python literal, such as `[draft]`, is used as is. The
admin column filters below accept the same literals. On `host` and
`cluster_name`, `None`, `False`, a zero, and an empty container restrict
nothing, and any other value that is not text returns [`400`][Cinder type
errors]. See the [Cinder filter values].

[Cinder type errors]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L606-L608
[Cinder filter values]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L3147-L3150
[Cinder status reset]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/admin_actions.py#L70-L85
[Cinder volume filters]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L3038-L3158

From API 3.2, `bootable` accepts `1`, `t`, `true`, `on`, `y`, `yes`, `0`,
`f`, `false`, `off`, `n`, or `no`, in any case and with surrounding
whitespace. Other values return `400` with
`Invalid input received: 'bootable = <value>'`. Below 3.2, see the
[bootable filter](volume-bootable-filter.md).

`created_at` and `updated_at` take comma-separated `<operator>:<time>`
units with operators `gt`, `gte`, `eq`, `neq`, `lt`, and `lte`. A volume
matches when any unit holds, and an unset `updated_at` never matches. An
unknown operator returns `400` with `Invalid <operator> operator`; a time
that is not ISO 8601 returns `400` with `Invalid <time> value`. As in
oslo.utils, a time may leave out its month, day or clock, or use the compact
form. A time without an offset is UTC. Comparisons use the microsecond
precision shown in the list.

An offset other than UTC is converted before the comparison. Cinder leaves
that to its database: PostgreSQL converts it, while SQLite and MySQL drivers
drop the offset.

`consumes_quota` accepts the same boolean words as `bootable`, but without
whitespace trimming. Other values return `400` with
`Value '<value>' for 'use_quota' is not a boolean.`. `true` selects every
volume or snapshot and `false` selects none.

Snapshot `metadata` is a string dictionary such as `{'tier':'gold'}` and
matches user metadata. A value that is not a dictionary selects no
snapshots; `{}` selects every snapshot. Snapshot `availability_zone`
compares the source volume's zone, and an empty value is ignored. Snapshot
and backup filter values are compared without literal evaluation.

## Repeated parameters

Volume, snapshot, and backup lists accept a repeated key, following Cinder's
handling of the query as an ordered multiple-value dictionary:

- `limit`, `offset`, `marker`, `sort`, `sort_key`, `sort_dir`, and from API
  3.45 `with_count` take their first occurrence. A later one is a filter:
  a project member gets `400` from 3.31 and has it ignored below, and an
  admin list matches nothing. `with_count` still parses its last value.
- A filter takes its last value. A second `name` or `consumes_quota`
  matches nothing.
- On volume lists, a value Cinder cannot read as a literal does not replace
  an earlier one it could, and from API 3.2 every `bootable` value is
  checked.
- Volume `all_tenants` uses the last value. A second `all_tenants` on an
  admin snapshot or backup list matches nothing.
- Below 3.31, a filter newer than the requested version loses only its first
  occurrence. A project member who repeats a key that Cinder removes gets
  `500`, as Cinder fails to delete it twice.

The volume type list takes the first paging and sorting values and the last
`is_public` and `extra_specs`. For a project member, other repeated keys are
`400` from 3.52 and `500` below it. An admin's repeated type column, such as
`name`, returns `500`. An `extra_specs` value that is empty, `{}`, or not a
dictionary returns `500` for an admin and, from 3.52, for a member; so does
this SandStack parser for a dictionary with non-string keys or nested values.
See the [list parameters], [filter removal], and
[type list controller].

[list parameters]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L92-L139
[filter removal]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/api_utils.py#L69-L84
[type list controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/types.py#L76-L123

## Image metadata filter

`glance_metadata` is a string dictionary such as `{'os_distro':'cirros'}`
on the volume lists from API 3.4, parsed like the
[metadata filter](volume-metadata-filter.md#query-representation). A volume
matches when its image metadata holds every pair; `{}` adds no restriction
and a value that is not a dictionary selects nothing. The last repeated
value wins. Cinder's default filter file does not configure the key, so it
takes effect for an admin token only: a project member's filter is ignored
below 3.31 and returns `400` from 3.31. Below 3.4 it is ignored for admins
too. See the [image metadata filter version], [version gating], and
[image metadata matching].

## Administrator column and substring filters

An admin token may also filter by these database columns:

| Resource | Columns |
|---|---|
| Volume | `id`, `user_id`, `volume_type_id`, `display_name`, `display_description`, `snapshot_id`, `source_volid`, `encryption_key_id`, `host`, `cluster_name` |
| Snapshot | `id`, `user_id`, `display_name`, `display_description`, `progress`, `volume_size` |
| Backup | `id`, `user_id`, `display_name`, `display_description`, `container`, `snapshot_id`, `parent_id`, `size`, `availability_zone`, `fail_reason`, `restore_volume_id` |

A volume `host` with a pool matches exactly. `host@backend` also matches its
pools, and a bare host also matches its backends. `cluster_name` matches no
volume. An empty value or `None` restricts nothing. When either key repeats,
the first value matches as above and the last of the others must match
exactly too; a value read as a literal replaces every value of its key. See
the [host filter] and [volume filter processing].

[host filter]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L699-L742
[volume filter processing]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L3036-L3178

`<column>~` matches a substring, also for `status`. From 3.31, `name~` and
`description~` mean `display_name~` and `display_description~`; below it,
`name~` restricts nothing, as in Cinder. The substring is matched with case
and without `%` or `_` wildcards, unlike a database `LIKE`. Any other key
matches nothing, where Cinder fails with `500` for an unknown `~` column.
A project member's `~` filter is ignored below 3.31 and returns `400` from
3.31, because the default filter file configures none. See the
[substring filters] and [attribute conversion].

## Sorting and offsets

The volume, snapshot, and backup lists take `sort=<key>[:<dir>],...` or the
single pair `sort_key` and `sort_dir`; using both forms returns `400` with
`The 'sort_key' and 'sort_dir' parameters are deprecated and cannot be used
with the 'sort' parameter.`. The default is `created_at` descending.
Cinder appends `created_at` and `id` in the first direction when they are
absent. A direction other than `asc` or `desc` returns `400` with
`Invalid input received: Unknown sort direction, must be 'desc' or 'asc'.`.

Keys are database column names, so a volume sorts by `size` and a snapshot
by `volume_size`. `name` means `display_name` on volume lists, on snapshot
lists from 3.30, and on backup lists from 3.37. Any other key returns `400`
with `Invalid input received: Invalid sort key`. Columns SandStack does not
model, such as `attach_status` or `launched_at`, are accepted and compare
equal. A volume `host` is unset only when no backend accepted the volume.
Unset values sort first in ascending order, and text compares by code
point, not by a database collation. See the [sort parser],
[default sort keys], and [sort key validation].

When several parameters are wrong, a volume or backup list reports `limit`,
then `offset`, then the mix of both sort forms. A snapshot list reports the
mix first. See the [volume list parameters] and [snapshot list parameters].

Snapshot and backup lists accept `offset` with the
[volume offset rules](volume-offset.md).

## List the configured filters

From API 3.33, `GET /resource_filters` on the project endpoint returns
`{"resource_filters":[{"resource":...,"filters":[...]}]}` for every
resource in Cinder's default file, in file order. Add `?resource=<name>`
to select one resource; an unknown name returns an empty list, and an
empty value returns all resources. Earlier versions return `404` with
`The resource could not be found.`. Gophercloud v2.15.0 has no call for
this endpoint; use a raw request.

## Sources and verification

The baseline is Cinder `e44a02bac805e89eacaf0cf0c0837396c1d94f75`. The
[volume controller] strips filters by version and parses time filters;
[non-administrator stripping] drops unknown keys below 3.31; the
[general filter framework] rejects them from 3.31; the [volume API]
converts values and validates `bootable`; the [volume database filters]
and [snapshot database filters] match them; [boolean parameters] validate
`consumes_quota`; the [snapshot controller] and [backup controller] gate
name sorting; [sort key validation] rejects earlier name sorting; and the
[resource filter controller] serves the [default filter file].

Gophercloud tests list volumes, snapshots, and backups with metadata,
bootable, project, and name-sort options across microversions. Raw HTTP
tests check kept, dropped, and rejected filters, error messages, value
conversion, name sorting, offsets, and the resource filter listing across
versions. Application tests check the filter, sort, and offset matching.
Run `go test ./...` to execute these source-backed checks against
SandStack. No reference Cinder deployment was run for this scenario.

[image metadata filter version]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/microversions.py#L48
[version gating]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L44-L53
[image metadata matching]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L3139-L3143
[substring filters]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2290-L2328
[attribute conversion]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L55-L58
[volume list parameters]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L160-L162
[snapshot list parameters]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/snapshots.py#L123-L124
[sort parser]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L141-L195
[default sort keys]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2960-L3016
[volume controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L44-L189
[non-administrator stripping]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/api_utils.py#L69-L84
[general filter framework]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L455-L526
[volume API]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L2345-L2414
[volume database filters]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L3036-L3150
[snapshot database filters]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L3868-L3937
[boolean parameters]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/utils.py#L571-L580
[snapshot controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/snapshots.py#L77-L181
[backup controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/backups.py#L109-L111
[sort key validation]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/common/sqlalchemyutils.py#L116-L128
[resource filter controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/resource_filters.py#L21-L41
[default filter file]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/etc/cinder/resource_filters.json
