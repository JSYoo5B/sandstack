# Read Block Storage limits

[Block Storage sandbox](volume.md)

Use the project token and endpoint from the [Block Storage
sandbox](volume.md). Gophercloud v2.15.0's `limits.Get` sends
`GET /limits` on the `block-storage` endpoint and returns the `rate` and
`absolute` limits. SandStack serves the Cinder v3.0 behavior. See the
[Cinder limits controller] and [Gophercloud limits].

## Absolute limits

The response is `200` with a `limits` object. `rate` is always an empty
array. `absolute` has exactly these keys.

| Key | Value |
|---|---|
| `maxTotalVolumes` | 10 |
| `maxTotalSnapshots` | 10 |
| `maxTotalVolumeGigabytes` | 1000 |
| `maxTotalBackups` | 10 |
| `maxTotalBackupGigabytes` | 1000 |
| `totalVolumesUsed` | Volumes of the project |
| `totalGigabytesUsed` | GiB of the project's volumes and snapshots |
| `totalSnapshotsUsed` | Snapshots of the project |
| `totalBackupsUsed` | Backups of the project |
| `totalBackupGigabytesUsed` | GiB of the project's backups |

The maximums are the defaults of Cinder's quota options. Cinder maps
each quota to its `maxTotal*` key and adds the `total*Used` keys for a
project reader. Cinder has no `maxTotal*` key for its group and per-volume
size quotas, so neither appears. See the [Cinder quota options], the
[Cinder limits view], the [Cinder used limits], and the [Cinder limits
policy].

## Usage

Usage covers only the token's project. A project sees its own volumes,
snapshots, and backups, whatever their status, until they are deleted.
`totalGigabytesUsed` adds each snapshot's source volume size to the volume
sizes, as Cinder does when `no_snapshot_gb_quota` keeps its default of
`false`. A pending extension leaves the original size counted until it
completes. A [transfer](volume-transfers.md) moves the volume and its
snapshots into the accepting project's usage. Backups stay with the
project that created them. See the [Cinder usage counts], the [Cinder
snapshot gigabytes], and [Block Storage projects](volume.md#projects).

Cinder ignores the `project_id` and `tenant_id` query parameters before
microversion 3.39 and for any non-admin token. SandStack serves only
v3.0 and project tokens, so it ignores every query parameter and reports
the token's project. See the [Cinder microversion history].

## Quota sets

`GET /os-quota-sets/{project_id}` returns `200` with a `quota_set` object
for the token's own project. It has one key per Cinder quota resource and
`id`, the project ID from the URL:

| Key | Value |
|---|---|
| `volumes`, `snapshots`, `backups`, `groups` | 10 |
| `gigabytes`, `backup_gigabytes` | 1000 |
| `per_volume_gigabytes` | -1 |
| `volumes_<type>`, `gigabytes_<type>`, `snapshots_<type>` | -1 for each volume type, `standard` and `__DEFAULT__` |

With `usage` set to a true boolean word, each value becomes an object
with `limit`, `in_use`, and `reserved`. `in_use` uses the same counts as
the limits above, split by volume type for the per-type keys, and
`reserved` is 0. A `usage` value that is not a boolean word returns `400`
`Value '<value>' for 'usage' is not a boolean.`
`GET /os-quota-sets/{project_id}/defaults` returns the same keys with the
default values.

Cinder's default policy lets a project reader show only its own project.
Any other project ID returns `403` `Policy doesn't allow
volume_extension:quotas:show to be performed.` An admin token can show
the quota set and defaults of any project. `PUT` is limited to
administrators: Cinder validates the body first, so a missing or empty
`quota_set` returns the schema `400`, an unknown key returns `Invalid
input received: Bad key(s) in quota set: <keys>`, and a value that is not
an integer from -1 to 2147483647 returns `<key> must be an integer`,
`<key> must be >= -1`, or `<key> must be <= 2147483647`. A valid body
returns `403` for `volume_extension:quotas:update`. `DELETE` returns `403`
for `volume_extension:quotas:delete`. SandStack stores no quota changes, so
an admin token receives the same refusals. See the [Cinder quota sets
controller], [Cinder quota resources], [Cinder quota set validator], and
[Cinder quota policies].

## Enforcement

SandStack reports the limits but does not enforce them. Creating a
volume, snapshot, or backup beyond a maximum succeeds, and the usage can
exceed the reported limit. The limits cannot be changed.

## Verification

The application tests count each project's volumes, snapshots, backups,
and their sizes, release usage on deletion, and create past a limit. A
Gophercloud test reads the usage of a second project after it creates a
volume, snapshot, and backup, and checks that the primary project's usage
is unchanged. An HTTP test checks the exact key set and that a
`project_id` query parameter does not change the project. Quota set
HTTP tests compare the exact default set, usage objects after a volume
and snapshot are created, the defaults, and the `400` and `403` faults.

[Cinder limits controller]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/v3/limits.py#L27-L49
[Cinder limits view]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/views/limits.py#L35-L54
[Cinder used limits]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/contrib/used_limits.py#L27-L58
[Cinder limits policy]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/policies/limits.py#L28-L41
[Cinder quota options]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/quota.py#L35-L55
[Cinder usage counts]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/db/api.py#L579-L668
[Cinder snapshot gigabytes]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/common/config.py#L127-L131
[Cinder microversion history]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/microversions.py#L116-L118
[Cinder quota sets controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/quotas.py#L56-L160
[Cinder quota resources]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/quota.py#L851-L922
[Cinder quota set validator]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L241-L261
[Cinder quota policies]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/quotas.py#L20-L70
[Gophercloud limits]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/limits/requests.go
