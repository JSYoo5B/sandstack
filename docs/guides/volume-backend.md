# Read the Block Storage backend

[Block Storage sandbox](volume.md)

An admin token reads the pools, driver capabilities, and service hosts of
the single emulated backend. Other tokens receive `403`.

## Pools

Gophercloud v2.15.0's `schedulerstats.List` sends
`GET /scheduler-stats/get_pools`. The only pool is
`sandstack@sandstack#sandstack`. With `detail=true` it reports 10240 GiB of
thick-provisioned capacity. `allocated_capacity_gb` is the total size of all
volumes, `provisioned_capacity_gb` adds all snapshots, `free_capacity_gb`
is the remainder and never negative, and `total_volumes` counts volumes and
snapshots. Backups use no pool capacity. Capacity does not limit creation;
[quotas](volume-limits.md#quota-sets) do. See the [Cinder pool controller].

Filters follow the microversion, as in [Cinder pool filtering]:

| Microversion | Accepted filters |
| --- | --- |
| Below 3.28 | All filters are ignored |
| 3.28 to 3.32 | `name` and any capability, compared as text |
| 3.33 and later | `name`; other keys return `400` |
| 3.35 and later | Also `volume_type`, by name or ID |

`volume_type` keeps the pool when its capabilities satisfy the type's extra
specs, using the [Cinder capabilities filter] and its [extra spec operators].
An unknown type returns `404`.

## Capabilities

`GET /capabilities/{host}` accepts `sandstack@sandstack` or `sandstack`
and returns the driver description and standard boolean properties. Other
names, including the pool name, return `404`. See the
[Cinder capabilities controller].

## Hosts

`GET /os-hosts` lists the scheduler, volume, and backup services, all
enabled and available. `zone` other than `nova` returns an empty list.
`GET /os-hosts/{host}` accepts the same names as capabilities and returns
volume and snapshot totals, followed by one entry for each project that owns
a volume.

`PUT /os-hosts/{host}` validates the listed host name and the body. An empty
object returns `200`. A valid `status` returns `500`, because Cinder does
not implement enabling or disabling a host through this API. See the
[Cinder hosts controller].

[Cinder pool controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/scheduler_stats.py#L41-L63
[Cinder pool filtering]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L455-L527
[Cinder capabilities filter]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/filters/capabilities_filter.py
[extra spec operators]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/filters/extra_specs_ops.py
[Cinder capabilities controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/capabilities.py#L39-L55
[Cinder hosts controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/hosts.py
