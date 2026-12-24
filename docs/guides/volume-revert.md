# Revert a volume to its latest snapshot

[Block Storage sandbox](volume.md)

Use the project token and endpoint from the [Block Storage
sandbox](volume.md) to revert a volume to its most recent snapshot. The
`revert` action is a `POST /volumes/{volume_id}/action` with the body
`{"revert": {"snapshot_id": "{snapshot_id}"}}` and returns `202` with an
empty body. It requires microversion 3.40 or later. Behavior follows Cinder
`e44a02bac805e89eacaf0cf0c0837396c1d94f75`, the latest upstream commit
when this was added. See the [Cinder revert controller], [Cinder revert
schema], and [Cinder 3.40 history].

Gophercloud v2.15.0 has no revert helper. Set `ServiceClient.Microversion`
to `"3.40"` or later and send the body with [`ServiceClient.Post`] and
`OkCodes` `202`:

```go
storage.Microversion = "3.40"
body := map[string]any{"revert": map[string]any{"snapshot_id": snapshotID}}
_, err := storage.Post(ctx, storage.ServiceURL("volumes", volumeID, "action"), body, nil,
	&gophercloud.RequestOpts{OkCodes: []int{http.StatusAccepted}})
```

Below 3.40 the action returns `404` `itemNotFound` with `The resource
could not be found.`, before the body is validated. See the [Cinder
version dispatch].

## Latest snapshot

Only the volume's latest snapshot can be the revert target. Cinder picks
the snapshot of the volume in the token's project with the newest
`created_at`, in any status. SandStack breaks a `created_at` tie by the
greatest snapshot ID, as in its descending `created_at` ordering; Cinder
leaves the tie order to the database. Deleted snapshots do not count. See
the [Cinder latest snapshot query].

## Result

A successful revert completes immediately. Volume detail shows the volume
`available` again and the snapshot stays `available`. The transient
Cinder states `reverting` and `restoring` are not observable after
success. Both `updated_at` values change. The volume keeps its size,
metadata, bootable flag, and image metadata, because the Cinder volume
manager only copies data. SandStack does not model volume contents. See
the [Cinder revert state checks] and [Cinder revert completion].

The revert policy `volume:revert_to_snapshot` allows project members and
administrators. A token with only the `reader` role gets the
[policy `403`](volume-policy.md). See the [Cinder revert policy].

## Errors

Checks run in this order and stop at the first failure.

| Condition | Status | Message |
| --- | --- | --- |
| `revert` is not an object | `400` `badRequest` | `Invalid input for field/attribute revert. Value: {value}. {repr} is not of type 'object'` |
| `snapshot_id` is neither a string nor `null` | `400` `badRequest` | `Invalid input for field/attribute snapshot_id. Value: {value}. {repr} is not of type 'string', 'null'` |
| Unknown volume or another project's volume | `404` `itemNotFound` | `Volume {volume_id} could not be found.` |
| The volume has no snapshots | `400` `badRequest` | `Volume {volume_id} doesn't have any snapshots.` |
| `snapshot_id` is missing, `null`, or not the latest snapshot | `400` `badRequest` | `Specified snapshot {snapshot_id} is None or not the latest one of volume {volume_id}.` |
| The volume size differs from the snapshot's `size` | `400` `badRequest` | `Can't revert volume {volume_id} to its latest snapshot {snapshot_id}. The volume size must be equal to the snapshot size.` |
| The volume is not `available` | `409` `conflictingRequest` | `Invalid volume: Can't revert volume {volume_id} to its latest snapshot {snapshot_id}. Volume's status must be 'available'.` |
| The snapshot is not `available` | `409` `conflictingRequest` | `Invalid snapshot: Can't revert volume {volume_id} to its latest snapshot {snapshot_id}. Snapshot's status must be 'available'.` |

A missing or `null` `snapshot_id` appears as `None`. Other fields in
`revert` are ignored. Validation messages follow the [Cinder schema
error format]. The `409` messages come from the [Cinder invalid volume
and snapshot errors] and the [Cinder fault names].

Cinder sets the volume to `reverting` before it checks the snapshot. When
the latest snapshot is still `creating` or is `error`, the revert returns
the snapshot `409` and the volume stays `reverting`. SandStack keeps this
state: later reverts return the volume `409`, the volume cannot be
deleted or snapshotted, and the [volume fault
control](volume.md#inject-and-clear-a-volume-fault) does not change it.

Two controls apply the outcome that Cinder's volume manager would record.
Send `PUT` with `X-SandStack-Admin-Token` to one of them under
`/_sandstack/volume/volumes/{volume_id}`:

| Control | Volume status |
| --- | --- |
| `complete-revert` | `available` |
| `fail-revert` | `error` |

Each returns `204` and leaves the snapshot unchanged, `409` for a volume that
is not `reverting`, and `404` for an unknown volume. The fault control
releases the volume from `error`. An administrator's [status
reset](volume-administration.md#volume-status-reset) or a [sandbox
reset](reset.md) also ends `reverting`. See the [Cinder revert outcomes].

A volume in `error` from the volume fault control returns the volume
`409`. After a completed [extension](volume.md#extend-an-available-volume)
the volume is larger than its snapshots, so the revert returns the size
`400`.

## Verification

Application tests cover the success transition and timestamps, every
error in check order without state changes, the `reverting` state left by
a pending or failed snapshot, the tie order, and snapshots of other
volumes. Gophercloud tests at microversion 3.40 revert the fixture volume
and check the `404` below 3.40, the `400` for an older snapshot, the
`409` from the volume fault control, and the `reverting` state. Raw HTTP
tests check every message above, the version headers, and the empty `202`
body. These checks are derived from the Cinder source above and run
against SandStack without a reference OpenStack deployment.

[Cinder revert controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L247-L279
[Cinder revert schema]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volumes.py#L126-L141
[Cinder 3.40 history]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/rest_api_version_history.rst#L345-L347
[`ServiceClient.Post`]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/service_client.go#L73-L80
[Cinder version dispatch]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1000-L1010
[Cinder latest snapshot query]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L3947-L3961
[Cinder revert state checks]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L390-L415
[Cinder revert completion]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/manager.py#L1158-L1241
[Cinder revert outcomes]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L1201-L1239
[Cinder revert policy]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/volume_actions.py#L139-L150
[Cinder schema error format]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L439-L453
[Cinder invalid volume and snapshot errors]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L181-L220
[Cinder fault names]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1310-L1320
