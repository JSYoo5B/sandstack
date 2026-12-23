# Update backups and backup metadata

[Block Storage sandbox](volume.md)

Use the project token and endpoint from the [Block Storage
sandbox](volume.md). From microversion 3.9, `PUT /backups/{backup_id}`
changes a backup's name and description. From 3.43, backups also carry
their own user metadata: create and update accept `metadata`, and backup
detail shows it. Behavior follows Cinder
`e44a02bac805e89eacaf0cf0c0837396c1d94f75`, the latest upstream commit
when this was added. See the [Cinder 3.9 history] and [Cinder 3.43
history].

## Update a backup

Send `{"backup": {...}}` with any of these fields:

| Field | From | Accepts |
| --- | --- | --- |
| `name` | 3.9 | A string of up to 255 characters, or `null` |
| `description` | 3.9 | A string of up to 255 printable characters, or `null` |
| `metadata` | 3.43 | An object of string values up to 255 characters, with keys of 1 to 255 ASCII letters, digits, spaces, or `-_:./` |

The response is `200` with the backup summary `id`, `name`, and `links`.
SandStack trims surrounding whitespace from a string name and description
after validation. A supplied `metadata` object replaces the whole set, so
`{}` clears it. Fields left out keep their values. The update does not
check the backup status, so a `creating` or `restoring` backup can be
renamed. Any supplied field sets `updated_at`; an empty `backup` object
changes nothing. See the [Cinder backup update controller], [Cinder
backup update schema], [Cinder backup update], and [Cinder backup save].

The update policy `backup:update` allows project members. Every fixture
token is a member, so SandStack has no policy refusal for this request.
See the [Cinder backup policies].

Gophercloud v2.15.0 `backups.Update` sends the `UpdateOpts` fields
without the `backup` envelope, so Cinder and SandStack reject it with
`'backup' is a required property`. Pass an options builder that wraps
the same fields under `backup`. See [Gophercloud backup update].

```go
type backupUpdate backups.UpdateOpts

func (opts backupUpdate) ToBackupUpdateMap() (map[string]any, error) {
	return gophercloud.BuildRequestBody(backups.UpdateOpts(opts), "backup")
}

storage.Microversion = "3.43"
name := "weekly"
updated, err := backups.Update(ctx, storage, backupID, backupUpdate{
	Name: &name, Metadata: map[string]string{"tier": "gold"},
}).Extract()
```

Below 3.9 the request returns `404` `itemNotFound` with `The resource
could not be found.` before the body is read. See the [Cinder version
dispatch].

### Update errors

Checks run in this order and stop at the first failure. `{value}` is the
rejected value as Python prints it and `{repr}` is its Python
representation.

| Condition | Status | Message |
| --- | --- | --- |
| The body is not JSON | `400` `badRequest` | `Malformed request body` |
| The body is not an object | `400` `badRequest` | `{repr} is not of type 'object'` |
| `backup` is missing | `400` `badRequest` | `'backup' is a required property` |
| `backup` is not an object or `null` | `400` `badRequest` | `Invalid input for field/attribute backup. Value: {value}. {repr} is not of type 'object', 'null'` |
| `name` or `description` is not a string or `null` | `400` `badRequest` | `Invalid input for field/attribute {field}. Value: {value}. {repr} is not of type 'string', 'null'` |
| `name` or `description` is longer than 255 characters | `400` `badRequest` | `Invalid input for field/attribute {field}. Value: {value}. {repr} is too long` |
| `metadata` is not an object | `400` `badRequest` | `Invalid input for field/attribute metadata. Value: {value}. {repr} is not of type 'object'` |
| A metadata value is not a string | `400` `badRequest` | `Invalid input for field/attribute {key}. Value: {value}. {repr} is not of type 'string'` |
| A metadata value is longer than 255 characters | `400` `badRequest` | `Invalid input for field/attribute {key}. Value: {value}. {repr} is too long` |
| A metadata key does not match the key pattern | `400` `badRequest` | `Invalid input for field/attribute metadata. Value: {value}. {keys} does not match any of the regexes: '^[a-zA-Z0-9-_:. /]{1,255}$'` |
| `backup` has another field, including `metadata` before 3.43 | `400` `badRequest` | `Invalid input for field/attribute backup. Value: {value}. Additional properties are not allowed ({keys} was unexpected)` |
| The body has a field besides `backup` | `400` `badRequest` | `Additional properties are not allowed ({keys} was unexpected)` |
| Unknown backup or another project's backup | `404` `itemNotFound` | `Backup {backup_id} could not be found.` |

`{keys}` lists the unexpected keys in sorted order, quoted as Python
strings, and uses `were` for more than one. Messages follow the [Cinder
schema error format], the [Cinder malformed body response], and the
[Cinder backup not found error]. `{"backup": null}` passes the Cinder
schema and then fails in the controller, so SandStack returns `500`
`computeFault` with the generic server error, as Cinder does.

A description with a control character, a non-space separator, or a
character outside the Basic Multilingual Plane also returns `400` with
the description prefix. Cinder's message ends with its full printable
character pattern; SandStack ends it with `does not match the printable
character pattern` instead. See the [Cinder description pattern].

## Create a backup with metadata

From 3.43, `POST /backups` also accepts `metadata`, with the same key and
value rules as an update. `null` creates the backup with empty metadata.
Before 3.43 the field returns `400`, as described in [Create a
backup](volume-backups.md#create-a-backup). With Gophercloud, set
`backups.CreateOpts.Metadata` and `ServiceClient.Microversion` to
`"3.43"` or later. See the [Cinder backup create controller], [Cinder
backup create schema], [Cinder metadata parameter types], and [Cinder
backup create].

## Read backup metadata

At 3.43 or later, `GET /backups/{backup_id}` and `GET /backups/detail`
add `metadata` to each backup, `{}` when the backup has none. The summary
list, the create response, and the update response do not include it, and
earlier microversions omit it. Gophercloud decodes it into
`backups.Backup.Metadata`, which stays `nil` below 3.43. See the [Cinder
3.43 backup view] and the [Cinder backup list view].

Backup metadata belongs to the backup record. A restore does not copy it
to the target volume: the restored volume receives the source volume's
metadata as described in [Restore a
backup](volume-backups.md#restore-a-backup). Backups of a snapshot accept
metadata the same way as volume backups.

## Verification

Application tests cover update replacement, cleared fields, `updated_at`,
updates in `creating`, project scope, and metadata that stays on the
backup across a restore. Gophercloud tests at microversions 3.8, 3.42,
and 3.43 create a backup with metadata, show that `backups.Update`
without the envelope fails with `400`, update through a wrapping builder,
read metadata from show and the detail list, and check the `404` below
3.9 and the `400` for metadata before 3.43. Raw HTTP tests check the
version headers and every update message above except the description
pattern, the `500` for a `null` backup, the summary response fields,
metadata on show and the detail list but not the summary list, and create
metadata validation and `null` handling. These checks are derived from
the Cinder source above and run against SandStack without a reference
OpenStack deployment.

[Cinder 3.9 history]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/rest_api_version_history.rst#L159-L172
[Cinder 3.43 history]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/rest_api_version_history.rst#L368-L370
[Cinder backup update controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/backups.py#L37-L61
[Cinder backup update schema]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/backups.py#L59-L78
[Cinder backup update]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/backup/api.py#L644-L652
[Cinder backup save]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/objects/backup.py#L181-L192
[Cinder backup policies]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/backups.py#L114-L125
[Gophercloud backup update]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/backups/requests.go#L199-L240
[Cinder version dispatch]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1000-L1010
[Cinder schema error format]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L439-L453
[Cinder malformed body response]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L882-L892
[Cinder backup not found error]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L779-L780
[Cinder description pattern]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/parameter_types.py#L27-L134
[Cinder backup create controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/backups.py#L145-L202
[Cinder backup create schema]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/backups.py#L25-L51
[Cinder metadata parameter types]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/parameter_types.py#L150-L202
[Cinder backup create]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/backup/api.py#L330-L346
[Cinder 3.43 backup view]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/backups.py#L24-L40
[Cinder backup list view]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/views/backups.py#L28-L100
