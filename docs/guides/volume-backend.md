# Read the Block Storage backend

[Block Storage sandbox](volume.md)

An admin token reads the pools, driver capabilities, and services of the
single emulated backend. Other tokens receive `403`.

## Services

Gophercloud v2.15.0's `services.List` sends `GET /os-services`. The services
are `cinder-scheduler` and `cinder-backup` on `sandstack` and `cinder-volume`
on `sandstack@sandstack`, all `up`. `binary` matches exactly. `host` accepts a
host name, which also matches its backends, or a backend name. Entries add
`cluster` from microversion 3.7, and the volume service adds `backend_state`
from 3.49. See the [Cinder services controller].

Each action is a `PUT` under `/os-services` with `host` and, for the first
three, `binary` or `service`:

| Action | Result |
| --- | --- |
| `disable-log-reason` | Disables the service and stores `disabled_reason` |
| `enable`, `disable` | `200`, but the service is not changed, as in Cinder |
| `freeze` | `200` with an empty body; disables the volume service with reason `frozen` |
| `thaw` | `200` with an empty body; enables it and clears the reason |
| `failover_host` | `400`, because the backend does not replicate |

From 3.26, `freeze`, `thaw`, and `failover_host` accept exactly one of `host`
and `cluster`; no cluster exists. Repeating `freeze` or `thaw` returns `400`.
See the [Cinder replication checks] and [Cinder backend freeze].

A disabled or frozen volume service leaves the pool list empty and reports a
`null` `backend_state`. Cinder's scheduler then finds no backend, as in
[Cinder backend selection]:

- A new volume, including one that a restore creates, ends in `error`.
- An extension keeps the size and status, and a retype keeps the type.
- A snapshot is accepted and ends in `error`.
- Migration returns `400` `Invalid host: No available service named '<host>'`.

A frozen volume service also refuses snapshot creation and volume and snapshot
deletion, including cascade and force deletion, with `400` `Invalid input
received: Modification operations are not allowed on frozen storage
backends.` Unmanaging and deleting a volume that was never scheduled still
succeed. Compute's `createImage` for a volume-backed server returns `400`, and
server deletion keeps volumes marked to be deleted with it. See the [Cinder
frozen check]. [Reset](reset.md) enables every service.

## Pools

Gophercloud v2.15.0's `schedulerstats.List` sends
`GET /scheduler-stats/get_pools`. The only pool is
`sandstack@sandstack#sandstack`. With `detail=true` it reports 10240 GiB of
thick-provisioned capacity. `allocated_capacity_gb` is the total size of all
volumes, `provisioned_capacity_gb` adds all snapshots, `free_capacity_gb`
is the remainder and never negative, and `total_volumes` counts volumes and
snapshots. Backups use no pool capacity. See the [Cinder pool controller].

A new volume larger than the free capacity is accepted and then ends in
`error` like [an unschedulable type](volume.md#volume-types-the-backend-cannot-host),
as in the [Cinder capacity filter]. The pool is thick-provisioned with no
reserved share. An [extension](volume.md#extend-an-available-volume) checks only the added
size, and a retype needs no new space. A snapshot larger than the free
capacity is accepted, ends in `error`, and uses no pool capacity, as in
[Cinder snapshot scheduling].

Filters follow the microversion, as in [Cinder pool filtering]:

| Microversion | Accepted filters |
| --- | --- |
| Below 3.28 | All filters are ignored |
| 3.28 to 3.30 | `name` and any capability, compared as text |
| 3.31 and later | `name`; `all_tenants` is dropped and other keys return `400` |
| 3.35 and later | Also `volume_type`, by name or ID |

An unknown `volume_type` returns `404`. For a known type, Cinder runs its
scheduler filters on the listed pools without a requested size, and the
[Cinder capacity filter] fails on it: the request returns `500`
`computeFault`. It returns `200` with no pools when the other filters or a
disabled volume service leave none. See the [Cinder pool type filter].

Scheduling keeps a volume type's pool when its capabilities satisfy the
type's extra specs, using the [Cinder capabilities filter] and its [extra
spec operators].

## Capabilities

`GET /capabilities/{host}` accepts `sandstack@sandstack` or `sandstack`
and returns the driver description and standard boolean properties. Other
names, including the pool name, return `404`. See the
[Cinder capabilities controller].

## Hosts

`GET /os-hosts` lists the enabled [services](#services), all available. `zone` other than `nova` returns an empty list.
`GET /os-hosts/{host}` accepts the same names as capabilities and returns
volume and snapshot totals, followed by one entry for each project that owns
a volume. It returns `404` while the volume service is disabled.

`PUT /os-hosts/{host}` validates the listed host name and the body. An empty
object returns `200`. A valid `status` returns `500`, because Cinder does
not implement enabling or disabling a host through this API. See the
[Cinder hosts controller].

[Cinder pool controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/scheduler_stats.py#L41-L63
[Cinder pool filtering]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L455-L527
[Cinder capacity filter]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/filters/capacity_filter.py
[Cinder pool type filter]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/host_manager.py#L778-L797
[Cinder backend selection]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/host_manager.py#L684-L690
[Cinder frozen check]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/objects/base.py#L530-L535
[Cinder snapshot scheduling]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py#L232-L254
[Cinder capabilities filter]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/filters/capabilities_filter.py
[extra spec operators]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/filters/extra_specs_ops.py
[Cinder capabilities controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/capabilities.py#L39-L55
[Cinder hosts controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/hosts.py
[Cinder services controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/services.py#L43-L325
[Cinder replication checks]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2228-L2343
[Cinder backend freeze]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L4709-L4766
