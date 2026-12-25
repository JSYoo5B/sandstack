# Volume changes by microversion

[Block Storage sandbox](volume.md)

These behaviors apply when a request selects their
[microversion](volume.md#microversions). Set
`ServiceClient.Microversion` in Gophercloud v2.15.0 or send
`OpenStack-API-Version: volume X.Y` in a raw request. Lower
microversions keep the 3.0 behavior described in the
[volume guide](volume.md).

## Group field in volume details

At microversion 3.13 or later, the volume detail view contains
`group_id`, the volume's [group](volume-groups.md) or `null`. The detail view is used by the create (`202`), show, update, and
detailed list responses. Below 3.13, `group_id` is absent. See the
[Cinder volume v3 view], [Cinder volume show], [Cinder volume create
response], and [Cinder volume update response].

The Gophercloud v2.15.0 `volumes.Volume` has no group field. Decode
`group_id` with `volumes.GetResult.ExtractInto` and a struct of your own,
or use a raw request. See the [Gophercloud volume result].

## Volume metadata ETags

At microversion 3.15 or later, `GET /volumes/{volume_id}/metadata`
returns the metadata document with an `Etag` header. The body is the
output of Python's `json.dumps` for `{"metadata": {...}}`: `", "` and
`": "` separators, and every character outside printable ASCII escaped as
`\uXXXX`. The response `Content-Type` is `text/html; charset=UTF-8`, as
WebOb sets for a raw response. The `Etag` value is the lowercase
hexadecimal MD5 of the body, without quotes. See the [Cinder volume
metadata ETag] and [WebOb response defaults].

SandStack writes metadata keys in ascending order. Cinder builds the map
from database rows read without an `ORDER BY`, so its key order, and
therefore its ETag, depends on the database. Treat the ETag as an opaque
value and read it from a `GET` before a conditional update.

`PUT /volumes/{volume_id}/metadata` and
`PUT /volumes/{volume_id}/metadata/{key}` accept an `If-Match` header at
3.15 or later. Each request validates its body first. With a present
`If-Match` header, it reads the volume's metadata, and a missing volume
returns `404`. If the current ETag is not in the header, the response is
`412` with an empty body and `Content-Type: text/html; charset=UTF-8`,
and the metadata is unchanged. For a single key, the ETag check runs
before the `Request body and URI mismatch` check. See the [Cinder volume
metadata updates].

`If-Match` follows WebOb's parsing. A missing or empty header, or one
that is exactly `*`, skips the check. Quoted tags preceded by the start
of the header or whitespace are compared, and weak `W/"..."` tags are
ignored. A header without any quoted tag is compared as a single raw
value, so the unquoted `Etag` value matches. `POST
/volumes/{volume_id}/metadata` and `DELETE` of a key do not check
`If-Match`. Snapshot metadata has no ETags. See [WebOb If-Match] and
[WebOb ETag pattern].

Gophercloud v2.15.0 has no volume metadata helper. Read the ETag from the
response header of `ServiceClient.Get` and send it with
`RequestOpts.MoreHeaders`.

```go
client.Microversion = "3.15"
var current struct {
    Metadata map[string]string `json:"metadata"`
}
url := client.ServiceURL("volumes", volumeID, "metadata")
response, err := client.Get(ctx, url, &current, nil)
etag := response.Header.Get("Etag")
_, err = client.Put(ctx, url, map[string]any{"metadata": map[string]string{"stage": "ready"}}, nil,
    &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}, MoreHeaders: map[string]string{"If-Match": etag}})
stale := gophercloud.ResponseCodeIs(err, http.StatusPreconditionFailed)
```

When `stale` is true, read the metadata and its ETag again before retrying.

## Forced volume deletion

At microversion 3.23 or later, `DELETE /volumes/{volume_id}` accepts a
`force` query parameter. The parameter is parsed before the volume is
looked up. Cinder accepts `1`, `t`, `true`, `on`, `y`, `yes`, `0`, `f`,
`false`, `off`, `n`, and `no` in any letter case. Any other value,
including an empty one, returns `400` with `Value '<value>' for 'force' is
not a boolean.` A repeated parameter uses its last value. See the
[Cinder volume delete], [Cinder boolean parameter], and [oslo.utils
boolean strings].

A false `force` deletes the volume as a request without the parameter
does. A true `force` looks up the volume, returns `404` if it is missing,
and then checks `volume:force_delete` and `volume:delete`. Cinder's
default policy limits `volume:force_delete` to administrators, so a
project member receives `403` with `Policy doesn't allow
volume:force_delete to be performed.` and the volume stays unchanged. An
admin token finds the volume in any project and deletes it whatever its
status, returning `202` with an empty `text/html` body, as
[`os-force_delete`](volume-administration.md#admin-actions) does. With
`cascade=true` it also deletes every snapshot of the volume. See the
[Cinder force delete policy] and the [Cinder forced deletion].

Below 3.23, `force` is ignored, as are query parameters other than
`force` and `cascade`. Cinder reads `cascade` at every microversion: a
value that is not a boolean word returns `400` with `Value '<value>' for
'cascade' is not a boolean.` before `force` is read, and `cascade=true`
also deletes the volume's snapshots when each is `available` or `error`
and belongs to the volume's project. Otherwise the volume and its
snapshots stay unchanged and the usual deletion `400` is returned. See
the [Cinder volume delete checks](https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L476-L536).

Gophercloud v2.15.0 `volumes.DeleteOpts` has only `Cascade`. Pass your
own `volumes.DeleteOptsBuilder` whose `ToVolumeDeleteQuery` returns
`?force=true` or `?force=false`. See the [Gophercloud volume delete].

## List counts

At microversion 3.45 or later, `GET /volumes`, `/volumes/detail`,
`/snapshots`, `/snapshots/detail`, `/backups`, and `/backups/detail`
accept `with_count`. A true value adds `count` to the list body: the
number of resources that match the list's project scope and filters,
whatever the `marker`, `limit`, and `offset`. A false value omits
`count`. The value is one of Cinder's boolean words in any letter case.
Any other value, including an empty one, returns `400` with `Value
'<value>' for 'with_count' is not a boolean.`, after the `limit` and
`offset` checks and before the filter checks. When `with_count` is
repeated, its last value is parsed and its first occurrence is removed,
so the others are checked as filters. See the [Cinder volume list count],
[Cinder snapshot list count], [Cinder backup list count], and [Cinder
boolean parameter].

With `count` present, the `next` link uses the count in place of the
page length. It appears when the page is not empty and `limit`, or 1000
without one, is at most `count`. A short last page therefore carries a
`next` link, and the page it points to is empty and has none. See the
[Cinder count links].

An administrator's `all_tenants` counts every project. Without it, the
count covers the token's project and ignores a `project_id` filter,
because Cinder's count replaces that filter with the token's project.
Below 3.45, `with_count` is a filter, as described in [microversioned
list filters](volume-list-filters.md#filters-from-api-331). Group, group
snapshot, message, and attachment lists treat it as a filter at every
microversion.

Gophercloud v2.15.0 sends `with_count` from
`backups.ListDetailOpts.WithCount`. For volumes and snapshots, pass your
own `ListOptsBuilder` that adds `with_count=true`. Read `count` with the
page's `ExtractInto`. The pager stops at the empty page after a short
last page. See the [Gophercloud backup list options].

## Volumes from Compute snapshot images

At microversion 3.46 or later, `POST /volumes` with `imageRef` or
`image_id` reads the image's `block_device_mapping` property, which
Compute's `createImage` writes for a volume-backed server. When that JSON
list holds an entry whose `source_type` is `snapshot` and whose
`boot_index` is 0, the first such entry's `snapshot_id` replaces the
image as the source. The volume then follows the [snapshot source
rules](volume-sources.md#create-a-volume-from-a-snapshot): `size`
defaults to the snapshot size, the create and detail responses carry
`snapshot_id`, and the policy check is `volume:create` instead of
`volume:create_from_image`. The image's status is not checked. A
`snapshot_id` in the same request is looked up first and then replaced,
while a `source_volid` still returns the exclusive-sources `400`. See the
[Cinder Compute snapshot image] and [Cinder image source selection].

If the entry's snapshot is not in the project, the response is `404`
`itemNotFound` with `Nova specific image is found, but boot volume
snapshot id:<snapshot_id> not found.`. An entry without `snapshot_id`
gives the same response with `None` as the ID. A `block_device_mapping`
that is not valid JSON returns `400` `Invalid image identifier or unable
to access requested image.`, because Cinder decodes the property while
it looks up the image. Other images remain ordinary image sources. An
`imageRef` without `size` looks up the image before the missing size
returns `400`. See the [Cinder image property decoding] and
[Cinder image reference lookup].

Below 3.46, the image is an ordinary image source, but the mapping is
still read, so a missing snapshot returns the `404` above. With Gophercloud v2.15.0,
set `ServiceClient.Microversion` to `3.46` and pass the image ID in
`volumes.CreateOpts.ImageID`. See the [Gophercloud volume create
options].

## Volumes from backups

At microversion 3.47 or later, the `volume` object of `POST /volumes`
accepts `backup_id`, a UUID or `null`. A value that is not a UUID returns
`400` with the schema message. A backup that is missing or belongs to
another project returns `404` `Backup <backup_id> could not be found.`
after the snapshot, source volume, and image lookups. Naming another
source returns the exclusive-sources `400`. The policy checks are
`backup:get` and `volume:create`. See the [Cinder volume create schema
3.47] and [Cinder backup source lookup].

The backup must be `available`. Otherwise the response is `400` `Invalid
backup: Originating backup status must be one of 'available' values`.
`size` defaults to the backup size. A smaller size returns `400`
`Invalid input received: Volume size <size>GB cannot be smaller than the
backup size <backup_size>GB. It must be >= backup size.`. The volume
type is the requested type or the default type. See the [Cinder backup
source checks].

The response is `202` with the volume in `creating`, and the backup
moves to `restoring`. The backup's [restore
controls](volume-backups.md#restore-a-backup) drive the outcome.
`complete-restore` makes the volume `available` and applies the restore
metadata rules, including `src_backup_id`. `fail-restore` moves the
volume to `error_restoring`. Both return the backup to `available`. The
volume's own `complete-create` control finishes the restore as well. See
the [Cinder create from backup] and [Cinder backup restore].

Below 3.47 the schema does not check `backup_id`, but Cinder still reads
it, so the volume is created from the backup in the same way. A value that
is not a UUID then returns the `404`, and an empty one such as `""`, `0`,
or `false` names no backup. An array of two or
more plain values returns `500`. Any other nonempty array or object returns
SandStack's volume request error, where Cinder's answer depends on the
database driver. Set the backup in Gophercloud v2.15.0 with
`volumes.CreateOpts.BackupID`.

## Volume service fields

At microversion 3.48 or later, the volume detail view contains
`shared_targets` and `service_uuid`. SandStack emulates a single volume
service that hosts every volume, so `shared_targets` is always `false`
and `service_uuid` is always `5a9d4c3e-7b1f-4e2a-9c6d-3f8b2e1a0d47`. The
detail view is used by the create (`202`), show, update, and detailed
list responses. The summary list and requests below 3.48 omit both
fields. See the [Cinder volume service fields].

From microversion 3.69, Cinder may report `shared_targets` as `null` to
force host-side locking, and below 3.69 it reports such a value as `true`.
SandStack deliberately keeps `shared_targets` `false` at every
microversion from 3.48, including 3.69 and later, because the emulated
service shares no targets. See the [Cinder shared targets] and [Cinder
shared targets values].

Gophercloud v2.15.0 `volumes.Volume` has neither field. Decode them with
`volumes.GetResult.ExtractInto` and a struct of your own.

## Backup availability zones

At microversion 3.51 or later, `POST /backups` accepts
`availability_zone`, a string of up to 255 characters or `null`. Below
3.51 the field returns `400`. The emulated backup service runs in the
`nova` zone. A missing, `null`, empty, or `nova` zone creates the backup
as before. Any other zone has no backup service: the request returns
`202`, the backup is created in `error` with `fail_reason` `Service not
found for creating backup.`, and its volume returns to its earlier status.
A backup created from a snapshot leaves the snapshot `backing-up`. The
backup detail shows the requested zone. See the [Cinder backup zone
schema], [Cinder backup create], and [Cinder backup scheduling].

With Gophercloud v2.15.0, set `ServiceClient.Microversion` to `3.51` and
use `backups.CreateOpts.AvailabilityZone`.

## Volume type list filters

At microversion 3.52 or later, a project member may filter
`GET /types` with `is_public` and `extra_specs`, the configured
`volume_type` resource filters. `all_tenants` is ignored. Any other
filter key returns `400` with `Invalid filters <keys> are found in query
options.`, and a key with non-ASCII characters returns `400` with
`Filter keys can only contain ASCII characters.`. A member still lists
only public types and its accessible private types. `extra_specs` is a
Python dictionary literal. A dictionary whose keys are all user-visible
(`RESKEY:availability_zones`, `multiattach`, and `replication_enabled`)
selects the types with matching values. A dictionary with any other key,
an empty dictionary, or a value that does not parse returns an empty
list. Below 3.52 a member's filters other than the paging and sorting
parameters are ignored. Administrator filtering is unchanged. See the
[Cinder volume type list] and [Cinder filter validation].

## Strict volume create and update schemas

At microversion 3.53 or later, volume create rejects `volume` fields that
its schema does not list, returning `400` with `Invalid input for
field/attribute volume. Value: <body>. Additional properties are not
allowed ('<field>' was unexpected)`. Volume update requires at least one
of `name`, `description`, `display_name`, `display_description`, and
`metadata`; an empty `volume` object returns `400` with `Invalid input
for field/attribute volume. Value: {}. {} is not valid under any of the
given schemas`. Below 3.53, create ignores unknown fields and an empty
update succeeds. See the [Cinder volume schemas 3.53] and the [Cinder
volume update schema 3.53].

## Attachment mode

At microversion 3.54 or later, `POST /attachments` accepts `mode`, either
`rw` or `ro`. Another string returns `400` with `Invalid input for
field/attribute mode. Value: <mode>. '<mode>' is not one of ['rw',
'ro']`, and below 3.54 the field is an unexpected property. The
attachment's `attach_mode` takes the requested mode, and a later
connector update uses it instead of the connector's `mode`. A volume
whose `readonly` admin metadata is set keeps `attach_mode` `ro` whatever
the request names. Without `mode`, `attach_mode` is `null` as before. See
the [Cinder attachment mode schema] and [Cinder attachment create].

With Gophercloud v2.15.0, set `ServiceClient.Microversion` to `3.54` and
use `attachments.CreateOpts.Mode`.

## Transfers without snapshots

At microversion 3.55 or later, `POST /volume-transfers` accepts
`no_snapshots`, a Cinder boolean. Below 3.55, and on `/os-volume-transfer`
at every version, the field is an unexpected property. A transfer always moves the volume's snapshots unless
`no_snapshots` is true. With `no_snapshots` true, creation and acceptance
skip the snapshot status checks and the snapshot quota, and the
snapshots stay in the donor project. The create response, show, and
detailed list include `no_snapshots` from 3.55. See the [Cinder transfer
schema 3.55], [Cinder transfer create], and [Cinder transfer views].

Gophercloud v2.15.0 `transfers.CreateOpts` has no `no_snapshots` field.
Send the body with `ServiceClient.Post` or a raw request.

## Backup user IDs

At microversion 3.56 or later, the backup detail and detailed list add
`user_id`, the user who created the backup, when
`backup:backup_project_attribute` allows it. Cinder's default policy
limits that rule to administrators, so a project member does not see the
field. See the [Cinder backup user attribute].

## Transfer history fields

At microversion 3.57 or later, the transfer create response, show, and
detailed list add `source_project_id`, the project that owns the volume,
`destination_project_id`, and `accepted`. An accepted transfer is no
longer readable, so `destination_project_id` is always `null` and
`accepted` is always `false`. See the [Cinder transfer views].

## Transfer list paging

At microversion 3.59 or later, `GET /volume-transfers` and
`GET /volume-transfers/detail` read `marker`, `limit`, `offset`, and
either `sort` or `sort_key` and `sort_dir` instead of treating them as
filters. The default order is `created_at` descending, then ID
descending. `sort` takes comma-separated `<key>[:<dir>]` entries whose
direction defaults to `desc`; `created_at` and `id` are appended in the
first entry's direction when missing. The other query keys remain exact
transfer filters as described in [read and list
transfers](volume-transfers.md#read-and-list-transfers). See the [Cinder
transfer list], [Cinder pagination parameters], and [Cinder sort
defaults].

| Request | Result |
| --- | --- |
| Non-integer or negative `limit`, or invalid `offset` | `400` with the volume list messages, before the policy check |
| `sort` together with `sort_key` or `sort_dir` | `400` `The 'sort_key' and 'sort_dir' parameters are deprecated and cannot be used with the 'sort' parameter.` |
| A direction other than `asc` or `desc` | `400` `Invalid input received: Unknown sort direction, must be 'desc' or 'asc'.` |
| A filter key that is not a transfer column | `200` with an empty list |
| A `marker` that is not one of the project's transfers | `404` `Transfer <marker> could not be found.` |
| A sort key that is not a transfer column, such as `name` | `400` `Invalid input received: Invalid sort key` |

The checks run in that order. Sort keys are the transfer columns: `id`,
`volume_id`, `display_name`, `created_at`, `no_snapshots`,
`source_project_id`, and the columns that are constant for a readable
transfer. SandStack compares text by byte value and puts a missing name
first. `salt` and `crypt_hash` hold random values and return `400` with
`the transfer list cannot sort by salt or crypt_hash`.

A `marker` selects the transfers after it in the sort order. Cinder then
applies `offset` and `limit` in the database query and applies both
again to the returned rows. With `offset=1&limit=2` and three
transfers, the query returns the second and third and the response
keeps only the third. A `limit` of 0 returns an empty list.

`transfers_links` holds a `next` link when the page is not empty and the
`limit`, or 1000 without one, is at most the number of rows the query
returned. As in Cinder, the link points to `/os-volume-transfer` for
both lists and repeats the query with `marker` set to the last
transfer's ID. See the [Cinder collection links] and [Cinder transfer
list view].

The `/os-volume-transfer` lists never sort or page: they keep the [exact
filter behavior](volume-transfers.md#read-and-list-transfers) at every
version, so following a `next` link returns an empty list. See the
[Cinder legacy transfer list].

Gophercloud v2.15.0 `transfers.List` calls `/os-volume-transfer`, so
setting `Sort`, `Limit`, `Offset`, or `Marker` in `transfers.ListOpts`
returns an empty list. Send `/volume-transfers` paging requests with
`ServiceClient.Get`.

## Cluster names for administrators

At microversion 3.61 or later, the volume detail view adds
`cluster_name` for an administrator. SandStack's single volume service
is not clustered, so the value is `null`. Project members do not see the
field. See the [Cinder volume detail fields].

## Project default volume types

From microversion 3.62, an administrator can set the volume type that a
project uses when a volume request names none. The routes are on the
project endpoint and return `404` `The resource could not be found.`
below 3.62. Each needs the administrator rule from Cinder's default
policy. See the [Cinder default types controller], [Cinder default type
policies], and [Cinder default type view].

| Request | Policy | Response |
| --- | --- | --- |
| `PUT /default-types/{project_id}` with `{"default_type":{"volume_type":<name or ID>}}` | `volume_extension:default_set_or_update` | `200` with `default_type` |
| `GET /default-types/{project_id}` | `volume_extension:default_get` | `200` with `default_type` |
| `GET /default-types` | `volume_extension:default_get_all` | `200` with `default_types` |
| `DELETE /default-types/{project_id}` | `volume_extension:default_unset` | `204` |

A `default_type` object has `project_id` and `volume_type_id`. The list
holds every project's default in project ID order. The `volume_type`
value follows Cinder's name schema. A UUID-like value is looked up as a
type ID and then as a name, and a missing type returns `400` `Volume type
<value> could not be found.`. Another value is looked up as a name, and
a missing type returns `400` `Volume type with name <value> could not be
found.`. Private types can be selected. A body without `default_type`
returns `500`. A project without a default returns `404` `Default type for
project <project_id> not found.`.

Cinder looks up `{project_id}` in Keystone with the caller's token before
it checks the policy. A missing project returns `404` `Project with id
<project_id> not found.`. Keystone refuses a non-administrator's lookup
of another project, and Cinder returns `500`. A refused policy returns
`403` `You are not authorized to perform this operation.`. `DELETE`
removes the default of a missing project without a policy check. The
list checks only its policy. See the [Cinder project validation].

A project's default replaces `standard` for blank, image, and backup
volume creation without a type, and `GET /types/default` returns it to
that project. A default private type that the project cannot access
returns `404` there. A type that is any project's default cannot be
deleted, as with the deployment default. [Resetting the
sandbox](reset.md) removes every project default. See the [Cinder
default type lookup] and [Cinder type deletion]. Gophercloud v2.15.0 has
no default type calls; use raw requests.

## Volume type IDs in volume details

At microversion 3.63 or later, the volume detail view adds
`volume_type_id`, the ID of the type that `volume_type` names. See the
[Cinder volume detail fields].

## Quota consumption fields

At microversion 3.65 or later, the volume detail view and the snapshot
create, show, update, and detailed list responses add `consumes_quota`.
Every SandStack volume and snapshot counts against quota, so the value is
`true`. The `consumes_quota` list filter is accepted from 3.31 as
described in [filter values](volume-list-filters.md#filter-values). See
the [Cinder volume detail fields] and [Cinder snapshot detail fields].
Gophercloud v2.15.0 reads the snapshot field as
`snapshots.Snapshot.ConsumesQuota`.

## Snapshots of in-use volumes

At microversion 3.66 or later, `POST /snapshots` accepts an `in-use`
source volume without `force`, and the state error lists `available,
in-use`. A `force` that evaluates to true is ignored. A `force` that
evaluates to false returns `400` with `Since microversion 3.66 the
'force' flag is invalid for this request.  For backward compatability,
however, when the 'force' flag is passed with a value evaluating to
True, it is silently ignored.`, after the source volume lookup and before
the `volume:create_snapshot` check. Below 3.66, see [snapshot a volume in
use](volume-snapshots.md#snapshot-a-volume-in-use). See the [Cinder
snapshot create 3.66] and [Cinder snapshot state checks]. With
Gophercloud v2.15.0, set `ServiceClient.Microversion` to `3.66` and
leave `snapshots.CreateOpts.Force` unset.

## Paths without a project ID

Every Block Storage route under `/volume/v3/{project_id}` is also served
at the same path without the project ID segment, for example
`GET /volume/v3/volumes/detail`. Cinder registers both forms at every
microversion, and 3.67 announces the shorter form. SandStack does the
same, so the shorter form works at any negotiated microversion. The
token's project is the policy target and the owner of created resources in
both forms. Only the shorter form accepts [domain- and system-scoped
tokens](volume-policy.md#domain--and-system-scoped-tokens). See the
[Cinder project-optional routes].

Resource `self` and `bookmark` links and `next` links include the project
ID only when the request URL included it, as Cinder's view builder does.
Links always name the token's project, not the resource owner's. See the
[Cinder link builder].

With Gophercloud v2.15.0, set the Block Storage client's `Endpoint` to
`/volume/v3/` to send requests without the project ID.

## Volume re-imaging

At microversion 3.68 or later, the `os-reimage` volume action writes a
Glance image to an existing volume. Below 3.68 it returns `404` with
`The resource could not be found.`. The body is
`{"os-reimage": {"image_id": "<uuid>", "reimage_reserved": <boolean>}}`;
`image_id` is required and `reimage_reserved` defaults to false. Schema
faults return `400` as for the other volume actions. See the [Cinder
reimage action] and [Cinder reimage schema].

The request is checked in Cinder's order:

1. The volume is looked up with `volume:get`.
2. An image the project cannot see returns `404` with `Image <id> could
   not be found.`.
3. When the image's `block_device_mapping` property names a boot
   snapshot, as a Compute snapshot image does, a `volume_size` larger
   than the volume returns `400` with `Volume size must be greater than
   the image size. (Image: <image_size>, Volume: <volume_size>).`, and a
   missing snapshot returns `404` with `Nova specific image is found, but
   boot volume snapshot id:<id> not found.`. A mapping that cannot be
   decoded, or a boot mapping without a numeric `volume_size`, returns
   `500`.
4. `volume:reimage` applies, or `volume:reimage_reserved` when the volume
   is `reserved`. Both allow project members.
5. The volume must be `available` or `error`, or also `reserved` when
   `reimage_reserved` is true. Otherwise the action returns `400` with
   `Invalid volume: Volume <id> status must be available or error, but
   current status is <status>.`, or `available or error or reserved`.
6. The image must be `active`, its size rounded up to GiB and its
   `min_disk` must fit the volume, and its `virtual_size`, when set, must
   fit the volume. A failure returns `400` with Cinder's
   `Invalid input received: ...` or `Image <id> is unacceptable: ...`
   message and leaves the volume status unchanged.

On success the action returns `202` with an empty body and the volume
shows `downloading` until a test drives the outcome, as for
[extension](volume.md#extend-an-available-volume). Send `PUT` with the
dedicated admin token to `complete-reimage` or `fail-reimage` under
`/_sandstack/volume/volumes/<volume_id>/`. `complete-reimage` restores the
earlier status, marks the volume bootable, and replaces
`volume_image_metadata` with the new image. `fail-reimage` enters `error`
and keeps the earlier image metadata. Both return `204` for a pending
re-image and `409` otherwise. SandStack does not send the Compute
`reimage_volume` event that Cinder sends for a `reserved` volume. See the
[Cinder reimage checks] and [Cinder reimage manager].

With Gophercloud v2.15.0, set `ServiceClient.Microversion` to `3.68` and
call `volumes.ReImage`.

## Extension completion

Cinder announces the `os-extend_volume_completion` volume action at
microversion 3.71, but registers it without a microversion check, so
SandStack serves it at every microversion. The body is
`{"os-extend_volume_completion": {"error": <value>}}`, where the optional
`error` is a string, boolean, or `null`; other types and keys return
`400` schema faults. See the [Cinder extension completion action] and
[Cinder extension completion schema].

After the schema, the volume is looked up with `volume:get`, and an
unknown volume returns `404`. Then
`volume_extension:volume_admin_actions:extend_volume_completion` applies,
which allows administrators only. See the [Cinder extension completion
policy].

A volume that is not `extending` returns `400` with `Invalid volume:
Volume is not being extended.`. An `extending` volume returns `400` with
`Invalid volume: Required volume admin metadata is malformed or
missing.`, because Cinder at the pinned commit writes no
`extend_new_size` or `extend_reservations` admin metadata for the action
to read. The volume stays `extending`; drive the outcome with
[`complete-extend` or `fail-extend`](volume.md#extend-an-available-volume).
See the [Cinder extension completion checks].

Gophercloud v2.15.0 has no request for this action. Send a raw `POST` to
`/volumes/{volume_id}/action`.

## Verification

Gophercloud tests set `ServiceClient.Microversion`. They read a metadata
ETag at 3.15, update a key with it, receive `412` for a replacement with the now
stale ETag, and compare the result through `volumes.Get`. They delete a
completed volume with `force=false` at 3.23, receive `404` for an
ignored invalid `force` at 3.22, `400` for an invalid value at 3.23, and
`403` for a member's `force=true` while
the fixture volume remains. An HTTP test deletes a volume and its
snapshot with an admin token, `force=true`, and `cascade=true`. They read `group_id` through
`volumes.GetResult.ExtractInto` at 3.12, 3.13, and `latest`.

Raw HTTP checks compare the exact metadata document, `Content-Type`,
`Etag`, and version headers at 3.14 and 3.15. They cover `412` bodies and
headers, stale, weak, and comma-joined tags, schema errors before the ETag
check, the ETag check before the URI mismatch, missing volumes, the
wildcard, unconditional `POST`, and ignored `If-Match` below 3.15. Each
rejected update leaves the metadata unchanged. Deletion checks cover
`force` and `cascade` below and at 3.23, invalid and empty values before
the volume lookup, the last repeated value, `404`, the policy refusal,
and state checks for unforced deletion. Group checks compare the create,
show, update, and detailed list bodies at 3.0, 3.12, 3.13, and `latest`.
API package tests compare the metadata document and its MD5 with output
from Python's `json.dumps` and check WebOb's `If-Match` tag parsing.

These checks follow Cinder `e44a02bac805e89eacaf0cf0c0837396c1d94f75`,
verified as the latest upstream commit when added, WebOb 1.8.11, and
oslo.utils 10.3.0. They run against SandStack without a reference
OpenStack deployment.

List count checks compare volume, snapshot, and backup lists below and
at 3.45: the count and its absence, filtered totals, `next` links with
and without the count, boolean parsing, repeated keys, check order, and
`with_count` as a filter on group, message, and attachment lists.
Gophercloud reads volume and backup counts across pages. Creation checks
cover Compute snapshot images and backups below and at their
microversions: schema and lookup faults, exclusive sources, size
defaults and limits, backup state, both restore outcomes, and volumes
created through Gophercloud from a backup and from a Compute
`createImage` image. These checks follow Cinder
`a04d1ae208d2fb1273064cce13d83e2756fc598f` and run against SandStack
without a reference OpenStack deployment.

Raw HTTP checks compare each change from 3.48 to 3.57 below and at its
microversion: the volume service fields in every detail response, backup
zones with and without a backup service, member type filters, strict
volume create and update schemas, attachment modes, transfer
`no_snapshots` and history fields, and backup `user_id` for
administrators and members. Gophercloud reads the volume service fields,
creates backups in both zones, and creates a read-only attachment. These
checks follow Cinder `a04d1ae208d2fb1273064cce13d83e2756fc598f` and run
against SandStack without a reference OpenStack deployment.

Raw HTTP checks compare each change from 3.59 to 3.66 below and at its
microversion: transfer order, filters, markers, the repeated offset,
next links, and each list fault; `cluster_name` for administrators and
members; `volume_type_id` and `consumes_quota` in volume and snapshot
details; and snapshot creation from an `in-use` volume with and without
`force`. Default type checks cover each route for administrators and
members, schema, type, and project faults, the default type read, volume
creation, and type deletion. Gophercloud lists transfers and
snapshots an `in-use` volume. Application tests cover transfer sorting
and paging and project default types. These checks follow Cinder
`a04d1ae208d2fb1273064cce13d83e2756fc598f` and run against SandStack
without a reference OpenStack deployment.

Raw HTTP checks for 3.67 compare volume `self` and `bookmark` links with
and without the project ID at 3.0, 3.66, and 3.67, the `next` link of a
paged list without it, and project-less volume, snapshot, metadata, type,
and limit reads, a missing volume, and token faults. Gophercloud creates,
reads, and lists volumes through an endpoint without the project ID.
These checks follow Cinder `a04d1ae208d2fb1273064cce13d83e2756fc598f`
and run against SandStack without a reference OpenStack deployment.

Raw HTTP checks for 3.68 compare the `os-reimage` faults below 3.68, for
the schema, image, boot snapshot, state, and image checks, and for the
`volume:reimage` and `volume:reimage_reserved` refusals, then complete
and fail a re-image through the controls. Gophercloud re-images a volume
at 3.67 and 3.68. Application tests cover the check order, the state kept
after an image fault, and both outcomes. These checks follow Cinder
`a04d1ae208d2fb1273064cce13d83e2756fc598f` and run against SandStack
without a reference OpenStack deployment.

Raw HTTP checks read `shared_targets` as `false` at 3.69 and 3.70 in the
volume detail and the detailed list. These checks follow Cinder
`a04d1ae208d2fb1273064cce13d83e2756fc598f` and run against SandStack
without a reference OpenStack deployment.

Raw HTTP checks for 3.71 compare the extension completion schema fault,
an unknown volume, the member refusal, and both state faults at 3.0 and
3.71, and that the volume stays `extending`. Application tests cover the
completion checks. These checks follow Cinder
`a04d1ae208d2fb1273064cce13d83e2756fc598f` and run against SandStack
without a reference OpenStack deployment.

[Cinder volume v3 view]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/volumes.py#L180-L187
[Cinder volume show]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L97-L107
[Cinder volume create response]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L475
[Cinder volume update response]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L513
[Gophercloud volume result]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/results.go#L41-L89
[Cinder volume metadata ETag]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_metadata.py#L51-L73
[Cinder volume metadata updates]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_metadata.py#L106-L144
[WebOb response defaults]: https://github.com/Pylons/webob/blob/1.8.11/src/webob/response.py#L154-L155
[WebOb If-Match]: https://github.com/Pylons/webob/blob/1.8.11/src/webob/etag.py#L17-L113
[WebOb ETag pattern]: https://github.com/Pylons/webob/blob/1.8.11/src/webob/descriptors.py#L213
[Cinder volume delete]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L68-L95
[Cinder boolean parameter]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/utils.py#L571-L580
[oslo.utils boolean strings]: https://github.com/openstack/oslo.utils/blob/10.3.0/oslo_utils/strutils.py#L63-L64
[Cinder force delete policy]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/volumes.py#L159-L169
[Cinder forced deletion]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L417-L519
[Gophercloud volume delete]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L169-L201
[Cinder volume list count]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L154-L213
[Cinder snapshot list count]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/snapshots.py#L122-L173
[Cinder backup list count]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/backups.py#L101-L141
[Cinder count links]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L297-L332
[Gophercloud backup list options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/backups/requests.go#L156-L175
[Cinder Compute snapshot image]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L325-L348
[Cinder image source selection]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L432-L455
[Cinder image property decoding]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/image/glance.py#L709-L741
[Cinder image reference lookup]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L282-L323
[Gophercloud volume create options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L108-L135
[Cinder volume create schema 3.47]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volumes.py#L79-L81
[Cinder backup source lookup]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L443-L446
[Cinder backup source checks]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L155-L223
[Cinder create from backup]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/manager/create_volume.py#L1163-L1210
[Cinder backup restore]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/manager.py#L645-L768
[Cinder shared targets]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/volumes.py#L195-L207
[Cinder shared targets values]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L864-L906
[Cinder volume service fields]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/volumes.py#L195-L207
[Cinder backup zone schema]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/backups.py#L54-L56
[Cinder backup create]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/backups.py#L147-L202
[Cinder backup scheduling]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py#L637-L661
[Cinder volume type list]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/types.py#L76-L123
[Cinder filter validation]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L455-L501
[Cinder volume schemas 3.53]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volumes.py#L83-L84
[Cinder volume update schema 3.53]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volumes.py#L117-L123
[Cinder attachment mode schema]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/attachments.py#L61-L63
[Cinder attachment create]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/attachments.py#L108-L211
[Cinder transfer schema 3.55]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volume_transfer.py#L61-L79
[Cinder transfer create]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/transfer/api.py#L131-L197
[Cinder transfer views]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/views/transfers.py#L52-L100
[Cinder backup user attribute]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/backups.py#L63-L107
[Cinder legacy transfer list]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_transfer.py#L52-L84
[Cinder transfer list]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volume_transfer.py#L34-L69
[Cinder pagination parameters]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L63-L187
[Cinder sort defaults]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L3158-L3228
[Cinder collection links]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L258-L350
[Cinder transfer list view]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/views/transfers.py#L100-L113
[Cinder volume detail fields]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/volumes.py#L209-L225
[Cinder default types controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/default_types.py#L42-L111
[Cinder default type policies]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/default_types.py#L20-L93
[Cinder default type view]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/default_types.py
[Cinder project validation]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/api_utils.py#L238-L266
[Cinder default type lookup]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_types.py#L214-L240
[Cinder type deletion]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_types.py#L110-L145
[Cinder snapshot detail fields]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/snapshots.py#L24-L37
[Cinder project-optional routes]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/router.py#L57-L97
[Cinder link builder]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L242-L300
[Cinder snapshot create 3.66]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/snapshots.py#L183-L233
[Cinder snapshot state checks]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L983-L1010
[Cinder reimage action]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_actions.py#L335-L391
[Cinder reimage schema]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volume_actions.py#L244-L259
[Cinder reimage checks]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2699-L2751
[Cinder reimage manager]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L5398-L5462
[Cinder extension completion action]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L202-L213
[Cinder extension completion schema]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/admin_actions.py#L134-L147
[Cinder extension completion policy]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/volume_actions.py#L129-L138
[Cinder extension completion checks]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1684-L1702
