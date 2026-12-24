# Read Block Storage limits

[Block Storage sandbox](volume.md)

Use the project token and endpoint from the [Block Storage
sandbox](volume.md). Gophercloud v2.15.0's `limits.Get` sends
`GET /limits` on the `block-storage` endpoint and returns the `rate` and
`absolute` limits. See the
[Cinder limits controller] and [Gophercloud limits].

## Absolute limits

The response is `200` with a `limits` object. `rate` is always an empty
array. For a token with `reader`, `absolute` has exactly these keys.

| Key | Value |
|---|---|
| `maxTotalVolumes` | `volumes` limit, 10 by default |
| `maxTotalSnapshots` | `snapshots` limit, 10 by default |
| `maxTotalVolumeGigabytes` | `gigabytes` limit, 1000 by default |
| `maxTotalBackups` | `backups` limit, 10 by default |
| `maxTotalBackupGigabytes` | `backup_gigabytes` limit, 1000 by default |
| `totalVolumesUsed` | Volumes of the project |
| `totalGigabytesUsed` | GiB of the project's volumes and snapshots |
| `totalSnapshotsUsed` | Snapshots of the project |
| `totalBackupsUsed` | Backups of the project |
| `totalBackupGigabytesUsed` | GiB of the project's backups |

The maximums are the project's [quota set](#quota-sets) limits, which
start at the defaults of Cinder's quota options. Cinder maps
each quota to its `maxTotal*` key and adds the `total*Used` keys for a
project reader. Cinder has no `maxTotal*` key for its group and per-volume
size quotas, so neither appears. See the [Cinder quota options], the
[Cinder limits view], the [Cinder used limits], and the [Cinder limits
policy].

## Usage

Usage covers the same project as the limits. A token that fails
`limits_extension:used_limits`, such as one without `reader`, receives only
the `maxTotal*` keys. A project sees its own volumes,
snapshots, and backups, whatever their status, until they are deleted.
`totalGigabytesUsed` adds each snapshot's source volume size to the volume
sizes, as Cinder does when `no_snapshot_gb_quota` keeps its default of
`false`. A pending extension leaves the original size counted until it
completes. A [transfer](volume-transfers.md) moves the volume and its
snapshots into the accepting project's usage. Backups stay with the
project that created them. See the [Cinder usage counts], the [Cinder
snapshot gigabytes], and [Block Storage projects](volume.md#projects).

From microversion 3.39 an admin token reads another project's limits and
usage with the `project_id` query parameter, or with `tenant_id` when
`project_id` is absent. Before 3.39, and for any other token, Cinder ignores
both and reports the token's project. The project is not looked up, so an
unknown ID returns the default limits without usage. Gophercloud v2.15.0's
`limits.Get` takes no options and cannot send the parameter. See the [Cinder
limits project filter] and the [Cinder microversion history].

## Quota sets

`GET /os-quota-sets/{project_id}` returns `200` with a `quota_set` object.
It has one key per Cinder quota resource and `id`, the project ID from the
URL. A project without changes has the defaults:

| Key | Default |
|---|---|
| `volumes`, `snapshots`, `backups`, `groups` | 10 |
| `gigabytes`, `backup_gigabytes` | 1000 |
| `per_volume_gigabytes` | -1 |
| `volumes_<type>`, `gigabytes_<type>`, `snapshots_<type>` | -1 for each volume type |

The per-type keys follow the global keys, one group of three for each
volume type, newest type first, and `groups` comes last. A [volume
type](volume-administration.md#volume-types) created at runtime adds its
three keys. Renaming a type moves its stored limits to the new key names.

With `usage` set to a true boolean word, each value becomes an object
with `limit`, `in_use`, and `reserved`. `in_use` uses the same counts as
the limits above, split by volume type for the per-type keys.
`reserved` is the size increase of pending extensions in `gigabytes` and
the volume type's `gigabytes_<type>`, and 0 elsewhere. Creates, limit
changes, and quota errors count `in_use` plus `reserved`. See the [Cinder
extend reservation] and [Cinder consumed usage]. A `usage` value that is not a boolean word returns `400`
`Value '<value>' for 'usage' is not a boolean.`
`GET /os-quota-sets/{project_id}/defaults` returns the default values.

Cinder's default policy lets a project reader show only its own project.
Any other project ID returns `403` `Policy doesn't allow
volume_extension:quotas:show to be performed.` An admin token can show
the quota set and defaults of any project. See the [Cinder quota sets
controller], [Cinder quota resources], [Cinder quota set validator], and
[Cinder quota policies].

### Change a quota set

`PUT /os-quota-sets/{project_id}` takes a `quota_set` object with one or
more quota keys. Cinder validates the body before the policy check:

- A missing or empty `quota_set` returns the schema `400`. A `quota_set`
  that is not an object returns `500` `computeFault`, because Cinder's
  format check fails on it.
- An unknown key returns `400` `Invalid input received: Bad key(s) in
  quota set: <keys>`. `tenant_id` and `id` are accepted and ignored.
- A value that is not an integer from -1 to 2147483647 returns `400`
  `<key> must be an integer`, `<key> must be >= -1`, or
  `<key> must be <= 2147483647`. Integer strings such as `"5"` are
  accepted.

The body then needs `volume_extension:quotas:update`, which only an admin
token passes. A project ID longer than 255 characters returns `400`
`Invalid input received: quota_set_name has <n> characters, more than
255.` When the project already has a stored limit for a key, a new limit
other than -1 must be at least the current usage. Otherwise the request
returns `400` `Quota <key> limit must be equal or greater than existing
resources. Current usage is <n> and the requested limit is <m>.`
`per_volume_gigabytes` skips this check. The first change to a key is not
checked against usage, as in Cinder. The request either stores every key or
none.

The response is `200` with the project's `quota_set` limits and no `id`
key. In Gophercloud v2.15.0, use `quotasets.Update` from
`openstack/blockstorage/v3/quotasets`, and pass per-type keys in
`UpdateOpts.Extra`.

`DELETE /os-quota-sets/{project_id}` needs `volume_extension:quotas:delete`.
It removes the project's stored limits, so every key returns to its
default, and returns `200` with an empty body. Use `quotasets.Delete`.
[Reset the sandbox](reset.md) removes every stored quota change. See the
[Cinder quota update].

## Quota classes

`GET` and `PUT /os-quota-class-sets/{class}` read and change a quota class
with an admin token; other tokens receive `403`. `GET` returns a
`quota_class_set` with every quota resource and the class name as `id`.
`PUT` takes a `quota_class_set` of integer or digit-string limits, stores
them, and returns the class without `id`. Unknown keys return `400`. A
resource the class does not set shows the default class value. See the
[Cinder quota class controller] and [Cinder quota class validator].

The `default` class supplies the default quotas. Changing it changes the
quota set defaults, and at once the limits of every project that has no
limit of its own for that resource. Other classes are stored and readable
but apply to no project. [Reset](reset.md) restores the original defaults.
See [Cinder default quota lookup].

## Enforcement

Volume, snapshot, and backup creation check the project's limits before
the resource is stored. A limit of -1 is unlimited. A refused create
returns `413` with a `Retry-After: 0` header:

```json
{"overLimit": {"code": 413, "message": "VolumeLimitExceeded: Maximum number of volumes allowed (1) exceeded for quota 'volumes'.", "retryAfter": "0"}}
```

| Create | Checks and message prefix |
|---|---|
| Volume | `per_volume_gigabytes` first: `VolumeSizeExceedsLimit: Requested volume size <n>G is larger than maximum allowed limit <m>G.` Then `volumes`, `gigabytes`, and the type's `volumes_<type>` and `gigabytes_<type>`: `VolumeSizeExceedsAvailableQuota` for a size key and `VolumeLimitExceeded` for a count key. |
| Snapshot | `snapshots`, `gigabytes`, and the source volume type's `snapshots_<type>` and `gigabytes_<type>`: `VolumeSizeExceedsAvailableQuota` or `SnapshotLimitExceeded`. |
| Backup | `backups` and `backup_gigabytes`: `VolumeBackupSizeExceedsAvailableQuota` or `BackupLimitExceeded`. |

The size messages read `Requested volume or snapshot exceeds allowed
<key> quota. Requested <n>G, quota is <m>G and <u>G has been consumed.`
for volumes and snapshots, and `Requested backup exceeds allowed Backup
gigabytes quota. Requested <n>G, quota is <m>G and <u>G has been
consumed.` for backups. Exceeded keys are read in sorted order: the first
size key or count key of the requested resource is reported, and keys
that match neither, such as `snapshots_<type>` while a volume is
reserved, are reported together as `UnexpectedOverQuota: Unexpected over
quota on <keys>.` A key whose usage already exceeds its limit is
exceeded even by a reservation of zero. A volume created with an
unresolved type counts against `standard`. Snapshot gigabytes add to the
`gigabytes` usage. See the [Cinder quota reservation], [Cinder over-quota
messages], and the [Cinder create quota task].

A reservation that would take the usage of a resource past 2147483647
returns `413` `QuotaUsageOverflow: Quota usage would overflow for resources:
['<key>', ...]. The requested operation would exceed the maximum allowed
value (2147483647) for quota tracking.`, even with a limit of -1
([Cinder usage overflow check](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L1710-L1734)).

Snapshot creation, `os-extend`, transfer acceptance, and `os-retype`
look the volume type up as the requester to build its quota keys. A member
who cannot see a private type gets `404` `Volume type <id> could not be
found.`; for `os-retype` the same applies to the new type, and a hidden old
type returns `500`
([quota type options](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/quota.py#L816-L842),
[retype](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1936-L1956)).

A volume copied from a group snapshot reserves no gigabytes, as described
in [Group copies](volume-groups.md#group-copies), so usage omits its size and
deleting it lowers `gigabytes` by that size.

### Other reservations

The checks below run under the same lock as the change they guard, so a
refused request changes no volume, snapshot, backup, or transfer.

| Request | Checks |
|---|---|
| `os-extend` | After the size and status checks: the token project's `per_volume_gigabytes` against the new size, then the increase against the owner's `gigabytes` and `gigabytes_<type>`. Any size failure reports the global `gigabytes` limit and usage with the increase as the requested size. |
| `os-retype` | After the new type is found and before the status check: `volumes_<new type>` plus one, `gigabytes_<new type>` plus the size of the volume and its snapshots, and `snapshots_<new type>` plus the snapshot count when there are snapshots. Messages use the volume size. Usage of the old type is released when the type changes. |
| Transfer acceptance | After the auth key check: the accepting project's `per_volume_gigabytes`, then `volumes`, `gigabytes`, and their per-type keys for the volume, then `snapshots`, `gigabytes`, and their per-type keys for the volume's snapshots counted on top of the volume. Usage moves to the accepting project on success. |
| Backup restore without `volume_id` | The volume create checks for a `standard` volume of the backup size, after the backup status check. |

`os-extend` and `os-retype` use the prefixed message above. Transfer
acceptance returns `VolumeSizeExceedsAvailableQuota` without its prefix,
and backup restore returns both `VolumeSizeExceedsAvailableQuota` and
`VolumeLimitExceeded` without it, because those controllers convert the
exception into a plain `413`:

```json
{"overLimit": {"code": 413, "message": "Maximum number of volumes allowed (1) exceeded for quota 'volumes'.", "retryAfter": "0"}}
```

A pending extension holds its increase as `reserved` gigabytes until it
finishes. See the [Cinder extend], [Cinder retype],
[Cinder transfer acceptance], [Cinder restore], [Cinder restore
controller], [Cinder transfer controller], and [Cinder fault body].

## Verification

The application tests count each project's volumes, snapshots, backups,
and their sizes, release usage on deletion, and report stored limits.
Quota update tests cover the usage check, -1, `per_volume_gigabytes`,
deletion, type renames, enforcement on each create, and the extension,
retype, transfer acceptance, and restore checks with the unchanged state
after a refusal. A Gophercloud test
updates a quota set with an admin token, reads it back, receives `413` on
a project create, and deletes it. HTTP tests compare the quota update and
over-limit bodies for create, extension, retype, restore, and transfer
acceptance, member refusals for update and delete, and reset. HTTP and
Gophercloud tests read another project's limits with an admin token.

[Cinder limits controller]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/v3/limits.py#L27-L49
[Cinder limits project filter]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/limits.py#L26-L50
[Cinder limits view]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/views/limits.py#L35-L54
[Cinder used limits]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/contrib/used_limits.py#L27-L58
[Cinder limits policy]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/policies/limits.py#L28-L41
[Cinder quota options]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/quota.py#L35-L55
[Cinder usage counts]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/db/api.py#L579-L668
[Cinder snapshot gigabytes]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/common/config.py#L127-L131
[Cinder microversion history]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/microversions.py#L116-L118
[Cinder quota sets controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/quotas.py#L56-L160
[Cinder quota update]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/quotas.py#L43-L160
[Cinder quota reservation]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/quota_utils.py#L27-L88
[Cinder over-quota messages]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/quota_utils.py#L90-L150
[Cinder create quota task]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L657-L710
[Cinder quota resources]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/quota.py#L851-L922
[Cinder quota set validator]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L241-L261
[Cinder quota policies]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/quotas.py#L20-L70
[Cinder extend]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1554-L1663
[Cinder retype]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1883-L2004
[Cinder transfer acceptance]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/transfer/api.py#L199-L351
[Cinder restore]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/api.py#L371-L446
[Cinder restore controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/backups.py#L206-L237
[Cinder transfer controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_transfer.py#L112-L135
[Cinder fault body]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/openstack/wsgi.py#L1310-L1344
[Gophercloud limits]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/limits/requests.go
[Cinder quota class controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/quota_classes.py#L37-L76
[Cinder quota class validator]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/validation/validators.py#L264-L275
[Cinder default quota lookup]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/quota.py#L107-L232
[Cinder extend reservation]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py
[Cinder consumed usage]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/quota_utils.py
