# Back up and restore a volume

[Block Storage sandbox](volume.md)

Use the project token and endpoint from the [Block Storage
sandbox](volume.md). Backups live under `/backups` on the same
`block-storage` endpoint, so Gophercloud's `NewBlockStorageV3` client
reaches them without another catalog entry. SandStack serves the Cinder
v3.0 behavior.

Backup detail, restore, and deletion decode the backup ID in the URL
once. An equivalent encoded UUID targets the same backup; double-encoded
text retains its literal percent sequence and returns `404`. The
`restore.volume_id` JSON field still requires a UUID and is not URI
decoded. Names in JSON remain literal. See [URI equivalence] and
[URI decoding].

## Create a backup

Use `backups.Create` in Gophercloud v2.15.0 for `POST /backups`. The
`backup` object needs the source `volume_id`. It also accepts `name`,
`description`, `container`, `incremental`, `force`, and `snapshot_id`.
Each string may contain up to 255 characters or be `null`. SandStack trims
surrounding whitespace from the name and description. The `incremental`
and `force` flags accept a JSON boolean or a Cinder boolean string such as
`"true"` or `"no"`. Other fields return `400`, including `metadata` and
`availability_zone` below microversions 3.43 and 3.51. See [backup
availability zones](volume-microversion-changes.md#backup-availability-zones)
for the zone at 3.51 and the
[Cinder backup create schema], [Cinder backup create controller], and
[Gophercloud backup create options].

These refusals carry Cinder's text: `Invalid volume: Volume to be backed up
must be available or in-use, but the current status is "<status>".`,
`Invalid volume: Backing up an in-use volume must use the force flag.`,
`Invalid snapshot: Snapshot to be backed up must be available, but the current
status is "<status>".`, `Invalid volume: Volume <volume id> does not match with
snapshot.volume_id <id>.`, and, for an incremental backup without a parent,
`Invalid backup: No backups available to do an incremental backup.`
([Cinder checks](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/api.py#L218-L314)).

The response is `202` with a `backup` object that contains only `id`,
`name`, and `self` and `bookmark` links. The new backup is in `creating`
status and the source volume moves to `backing-up`. See the [Cinder backup
views] and [Cinder backup create request].

| Source | Result |
| --- | --- |
| `available` volume | Accepted |
| `in-use` volume with `force` set to true | Accepted. The attachment remains in place |
| `in-use` volume without `force`, or a volume in any other state | `400` |
| `snapshot_id` of an `available` snapshot of the same volume | Accepted. The snapshot moves to `backing-up` and the volume keeps its status |
| Snapshot of another volume, or a snapshot that is not `available` | `400` |
| Unknown volume or snapshot | `404` |

While a volume is `backing-up`, it cannot be deleted, attached, extended,
retyped, snapshotted, or backed up again. Nova returns `400` if you try
to detach it, and deleting the server releases it as `available`. The volume fault control also returns `409`.

Take the backup ID from the create response and drive the outcome with
the dedicated admin token.

```sh
backup_url="http://127.0.0.1:8080/_sandstack/volume/backups/${backup_id}"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$backup_url/complete-create"
```

`complete-create` moves the backup to `available`. `fail-create` moves it
to `error` with a `fail_reason`. Either outcome returns the volume to its
previous status, such as `available` or `in-use`, or returns the snapshot
to `available`. Each control returns `204` the first time and on repeats
of the same outcome. Requesting the other outcome afterwards returns
`409`. A [status reset](volume-administration.md#volume-status-reset) of the
backup or its volume does not finish the creation, and the outcome replaces
both statuses. See the [Cinder backup completion] and [Cinder backup failure
handling].

When an administrator force deletes the volume of a backup in `creating`,
`complete-create` returns `409`, because Cinder [reads the volume
again](https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/manager.py#L488-L605) before it finishes a backup.
`fail-create` still moves the backup to `error`.

With `SANDSTACK_COMPLETE_VOLUME_OPERATIONS=true`, backups and restores
[finish without a control](../../README.md#held-states). The create response
still reports the accepted backup, and the next read shows the backup, its
source and a restore target in their final status.

The creation and restore outcome control URLs decode the backup ID once.
Escaped unreserved characters select the same backup; a double-escaped
or unknown ID returns `404`. Missing, incorrect, or repeated admin token
headers receive `401`. Rejected controls leave the backup and its source
or restore target volume unchanged.

### Create an incremental backup

Set `Incremental: true` to chain a backup to the most recent `available`
or `restoring` backup of the same volume, ranked by `data_timestamp` and
then `created_at`. A backup that is still `creating` or in `error` cannot
be a parent. Without a parent, the request returns `400`. For a snapshot
backup, the parent must have a `data_timestamp` earlier than the
snapshot's creation time. See the [Cinder incremental parent query].

The new backup reports `is_incremental: true`. After the incremental
backup completes, its parent reports `has_dependent_backups: true`.

## Read and list backups

Use `backups.Get` for `GET /backups/{backup_id}`. The detail contains
`id`, `status`, `size`, `object_count`, `availability_zone`, `container`,
`created_at`, `updated_at`, `name`, `description`, `fail_reason`,
`volume_id`, `links`, `is_incremental`, `has_dependent_backups`,
`snapshot_id`, and `data_timestamp`. See the [Cinder backup views].

- `size` is the source volume size in GiB.
- `availability_zone` is the backup service zone, `nova`, or the zone
  requested at microversion 3.51 or later.
- From microversion 3.56, administrators also see `user_id`; see [backup
  user IDs](volume-microversion-changes.md#backup-user-ids).
- `container` keeps the requested value or stays `null`, since SandStack
  has no backup driver. For the same reason, `object_count` stays `0`.
- `data_timestamp` is the backup creation time, or the snapshot creation
  time for a snapshot backup.
- `updated_at` is set when Cinder saves the data timestamp of a volume
  backup and changes with each status transition.

Use `backups.List` for `GET /backups` to get summaries with `id`, `name`,
and `links`. Use `backups.ListDetail` for `GET /backups/detail` to get full
details. Both lists include only the token's project and accept the
`name`, `status`, and `volume_id` filters. Each filter must match exactly.
They also accept `limit`, `marker`, and explicit `sort=id:asc`,
`sort=created_at:desc`, or [oldest-first `sort=created_at:asc`](volume-backup-oldest.md). Both list forms default to creation time descending,
with ID descending for equal-time ties. A full page includes a `next` link in `backups_links`
that `AllPages` follows. An unknown marker returns `404`. See
[repeated parameters](volume-list-filters.md#repeated-parameters); unknown filter keys follow [microversioned list filters](volume-list-filters.md). Use `ListOpts` for filters. Use
`ListDetailOpts` for paging. See the [Cinder backup list controller] and
[Gophercloud backup list options].

Markers identify a readable backup, any project's for an administrator, even
when current filters exclude it;
the next page starts strictly after that backup in the selected tuple.
Next links retain the list mode and query fields. An omitted sort stays
omitted and uses the same newest-first default on the next request.
List ordering uses `created_at`, while incremental-parent selection
continues to use the separate data timestamp rules above. Name sorting
from API 3.37 and offsets are described in [microversioned list filters](volume-list-filters.md). Other and
multiple keys follow the [sort keys](volume-list-filters.md#sorting-and-offsets) rules.

This default follows [Cinder backup tuple ordering] and [Cinder backup
unique keys] at `e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified as
the latest default-branch commit for this scenario. Summary fields remain
`id`, `name`, and `links`; detailed lists retain their broader projection.

## Request validation

The create and restore bodies are validated against Cinder's schemas before
policy and lookup, and a violation returns `400` with the schema message, such
as `'backup' is a required property` or `Invalid input for
field/attribute volume_id. Value: x. 'x' is not a 'uuid'`. `metadata` is
accepted from 3.43 and `availability_zone` from 3.51. A `null` `restore`
object returns `500`, as Cinder's controller reads fields from it. See the
[Cinder backup schemas].

[Cinder backup schemas]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/backups.py

## Restore a backup

Use `backups.RestoreFromBackup` for `POST /backups/{backup_id}/restore`.
The `restore` object accepts an optional `volume_id` and `name`. The
backup must be `available`. The response is `202` with a `restore` object
that contains `backup_id`, `volume_id`, and `volume_name`. See the [Cinder
backup restore controller], [Cinder backup restore schema], and
[Gophercloud backup restore options].

Without `volume_id`, Cinder creates a volume of the backup size with the
default type and waits until it leaves `creating`. SandStack creates the
volume immediately, with the same scheduling checks as [volume
creation](volume.md#volume-types-the-backend-cannot-host). When the backend
cannot host it, the restore returns `400` `Invalid volume: Error while
creating volume <id> for restoring backup <backup_id>.`, the backup stays
`available`, and the volume remains in `error` with a [user
message](volume-messages.md) for the restore request. Its name is the requested `name` or
`restore_backup_<backup_id>`. Its description is
`auto-created_from_restore_from_backup`. With `volume_id`, the target must be
an `available` volume at least as large as the backup, and `name` is
ignored. An unknown volume returns `404`. A target in another state or
smaller than the backup returns `400`: `Invalid volume: Volume to be restored
to must be available` or `Invalid volume: volume size <n> is too small to
restore backup of size <m>.` A backup that is not `available` returns
`Invalid backup: Backup status must be available`. See the [Cinder backup
restore request]. The backup keeps the last target as its
`restore_volume_id`, which list filters and exported records show.

The backup moves to `restoring` and the target volume moves to
`restoring-backup`. From microversion 3.47, a volume created with
`backup_id` is also a restore target while it is `creating`; see
[Volumes from backups](volume-microversion-changes.md#volumes-from-backups).
Drive the outcome with the admin token.

```sh
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$backup_url/complete-restore"
```

`complete-restore` returns the backup and the target volume to
`available`. It also applies the source volume data that Cinder saves
with the backup. See the [Cinder restore completion] and [Cinder backup
metadata restore].

- If the source had a name and the target has no name or a name starting
  with `restore_backup_`, the target takes the source name and description.
- Nonempty source user metadata replaces the target metadata.
- Source image metadata replaces the target image metadata and makes the
  target bootable.
- When restoring to a volume other than the source, the target metadata
  receives `src_backup_id` with the backup ID. This also happens when the
  restored metadata names a different backup.

`fail-restore` moves the target volume to `error_restoring` and returns
the backup to `available`. A volume in `error_restoring` can be deleted.
Both controls return `204` for a pending restore and `409` otherwise.

When an administrator force deletes the target of a pending restore, both
return `409` and the backup stays in `restoring`, because Cinder
[updates the volume first](https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/manager.py#L726-L762).
An administrator can still reset its status.

A pending restore outlives `os-reset_status` on the volume or the backup. Cinder
writes both final statuses without reading the current ones, so either control
still finishes the restore and replaces the status that was set. When the reset
let more restores of the backup start, each call finishes the oldest one.

## Delete a backup

Use `backups.Delete` for `DELETE /backups/{backup_id}`. An `available` or
`error` backup is removed and the response is `202` with an empty body. A
backup in another status returns `400` `Invalid backup: Backup status must be
available or error`. A backup with an incremental child in the token's
project returns `400` `Invalid backup: Incremental backups exist for this
backup.` until that child is deleted. An administrator's token for another
project does not see the owner's children, so the delete succeeds and leaves
them. The dependent count of an imported record does not refuse a delete.
Deleting a completed child clears its parent's `has_dependent_backups`. See
the [Cinder backup delete request] and [dependent lookup](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/api.py#L107-L118).

Cinder allows deleting a source volume that has backups. Its backups
remain available for restore. [Reset the sandbox](reset.md) to discard
all backups and pending outcomes.

## Disabled backup service

While `cinder-backup` is disabled through
[`disable-log-reason`](volume-backend.md#services), restore, delete, force
delete, and `os-reset_status` return `404`
`Service cinder-backup could not be found.` after their own checks, and a new
backup ends in `error`. A restore without `volume_id` still leaves the volume
it created. `os-reset_status` accepts, and leaves unchanged, a backup made by
another backup driver. See the [Cinder backup service selection].

## Export and import backup records

An admin token moves a backup's record with `backups.Export`
(`GET /backups/{backup_id}/export_record`) and `backups.Import`
(`POST /backups/import_record`). See the [Cinder backup record controller],
[Cinder backup record checks], and [Cinder backup record import].

Export returns `200` with a `backup-record` of `backup_service`,
`cinder.backup.drivers.sandstack.SandStackBackupDriver`, and `backup_url`,
base64 JSON of the backup's fields. `service_metadata` holds the volume
metadata a restore uses. A backup that is not `available` returns `400`,
and `404` means no enabled [backup service](volume-backend.md#services) can
export it.

Import needs both fields. It returns `201` with the backup summary under the
record's ID, in the importing project, and counts against that project's
backup [quotas](volume-limits.md#quota-sets).

| Request | Result |
| --- | --- |
| `backup_url` with wrong base64 padding | `500`, as in Cinder |
| No enabled backup service | `503` |
| Undecodable record, no `id` or `size`, or a `size` that is not a number | `400` |
| The `id` still exists | `400`; delete the backup first |
| Over quota | `413` |

The record is applied at once. A `backup_service` that is not a prefix of
the driver name, or a record missing `display_name`, `display_description`,
`container`, `size`, `service_metadata`, `object_count`, or `id`, leaves an
`error` backup with the reason in `fail_reason`. An empty `backup_service`
is accepted. Otherwise the backup is `available` with the record's volume ID,
names, metadata, incremental parent, and creation time. A record time takes
any ISO 8601 form that oslo.utils reads and is UTC without an offset. As in
Cinder, a `created_at`, `updated_at`, or `data_timestamp` that cannot be read
leaves the backup `creating`. `created_at` and `data_timestamp` are `null` when
the record has none.

Other fields are read as Cinder's backup object reads them, and a value it
cannot take leaves the backup `creating` too. Text fields and identifiers take
strings, numbers, and booleans as text. `object_count` and
`num_dependent_backups` also take numeric strings and drop fractions. `metadata`
takes an object without `null` values. A record that sets `is_incremental` or
`has_dependent_backups` stays `creating`, because Cinder derives both. The
project, user, status, host, and availability zone of the record are ignored.

## Omissions

See [Update backups and backup metadata](volume-backup-updates.md) for
microversions 3.9 and 3.43. Restores do not copy volume data. See
[Encrypted volumes](volume-administration.md#encrypted-volumes) for backups of
them.

## Verification

Default-order SDK tests compare both list forms with reverse known
creation order, explicit creation sorting and explicit ID sorting.
They preserve each view's fields and leave an existing source-volume
[detail failure](volume.md#fail-the-next-volume-detail-read) pending for
one failed GET followed by an unchanged retry. Raw HTTP checks cover
summary/detail projections, omitted-sort links and excluded-filter tuple
markers. Application tests inject equal timestamps and nonmonotonic IDs
to verify ties, strict markers, scope and detached metadata. These are
source-backed checks against SandStack; no reference Cinder deployment
was run for the default-order scenario.

The application tests cover the source state rules, the backing-up and
restoring transitions, parent selection for volume and snapshot backups,
dependent tracking, restore metadata, list filters, and reset. The
Gophercloud test creates full, incremental, and forced backups. It lists,
restores to a new and an existing volume, and deletes them. Raw HTTP tests
check request validation, the summary and detail fields, links, errors,
controls, paging, volume deletion with backups, and reset.

Encoded completion-control tests drive successful and failed creation
and restore outcomes and observe the full backup and associated volume
through Gophercloud. They check creation retry idempotency, opposite
creation conflicts, restore retry conflicts, restored metadata, and
pending state preservation after rejected admin headers or double-escaped
IDs. These checks exercise SandStack's own controls without a reference
OpenStack deployment.

Encoded-path regressions exercise backup detail, provisioning, restore,
and deletion through Gophercloud and raw HTTP. They check canonical
identity and links, state guards, restore-body validation, authorization,
double encoding, and independent volume detail failures. These checks
follow Cinder `e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified as the
latest upstream commit when added. They run against SandStack without a
reference OpenStack deployment. See the [Cinder backup read and delete controller].

[Cinder backup create schema]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/schemas/backups.py#L25-L56
[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Cinder backup read and delete controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/backups.py#L51-L75
[Cinder backup create controller]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/contrib/backups.py#L147-L202
[Cinder backup create request]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/backup/api.py#L218-L369
[Cinder backup views]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/views/backups.py#L37-L82
[Cinder backup completion]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/backup/manager.py#L585-L620
[Cinder backup failure handling]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/backup/manager.py#L557-L568
[Cinder incremental parent query]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/db/api.py#L6543-L6578
[Cinder backup list controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/backups.py#L76-L141
[Cinder backup restore controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/backups.py#L204-L237
[Cinder backup restore schema]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/schemas/backups.py#L80-L95
[Cinder backup restore request]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/backup/api.py#L371-L451
[Cinder restore completion]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/backup/manager.py#L645-L768
[Cinder backup metadata restore]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/backup/driver.py#L175-L305
[Cinder backup delete request]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/backup/api.py#L83-L118
[Gophercloud backup create options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/backups/requests.go#L19-L71
[Gophercloud backup list options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/backups/requests.go#L94-L197
[Gophercloud backup restore options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/backups/requests.go#L249-L277
[Cinder backup tuple ordering]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L6392-L6417
[Cinder backup unique keys]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3158-L3229
[Cinder backup record controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/backups.py#L239-L280
[Cinder backup record checks]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/api.py#L477-L640
[Cinder backup record import]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/manager.py#L976-L1124
[Cinder backup service selection]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/api.py#L191-L232
