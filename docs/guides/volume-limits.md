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
`project_id` query parameter does not change the project.

[Cinder limits controller]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/v3/limits.py#L27-L49
[Cinder limits view]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/views/limits.py#L35-L54
[Cinder used limits]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/contrib/used_limits.py#L27-L58
[Cinder limits policy]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/policies/limits.py#L28-L41
[Cinder quota options]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/quota.py#L35-L55
[Cinder usage counts]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/db/api.py#L579-L668
[Cinder snapshot gigabytes]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/common/config.py#L127-L131
[Cinder microversion history]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/microversions.py#L116-L118
[Gophercloud limits]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/limits/requests.go
