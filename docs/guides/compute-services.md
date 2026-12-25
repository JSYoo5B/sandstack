# Compute services in the Compute sandbox

[Compute sandbox](compute.md)

`GET /os-services` lists Nova's service records. Use
`services.List` in Gophercloud v2.15.0, which reads `binary`, `host`,
`zone`, `state`, `status`, `forced_down`, and `disabled_reason`, and
decodes `id` and `updated_at`.

## Policy

`os_compute_api:os-services:list` requires the `admin` role on a
project-scoped token. Other tokens get `403`. See [Compute
policy](compute-policy.md#route-rules) and the [Nova service policies].

## Services

SandStack is one all-in-one host named `sandstack` in a single cell, so
it lists one record for each RPC service on that host:

| `id` below 2.53 | `id` from 2.53 | `binary` | `zone` |
| --- | --- | --- | --- |
| `1` | `8a4b6c2d-9e1f-4a3b-b5c7-d8e9f0a1b2c3` | `nova-compute` | `nova` |
| `2` | `1f0b9a3c-6c1e-4f43-9b1e-6a1c0b6f3a02` | `nova-scheduler` | `internal` |
| `3` | `1f0b9a3c-6c1e-4f43-9b1e-6a1c0b6f3a03` | `nova-conductor` | `internal` |

The `nova-compute` record is the `service` of the [hypervisor](compute-hypervisors.md).

Nova leaves out `nova-osapi_compute` and `nova-metadata` because they
report no state. It places `nova-compute` in its host's zone,
`default_availability_zone` `nova` unless an [aggregate](compute-aggregates.md) sets it, and every other
service in `internal_service_availability_zone`, `internal`. See the
[Nova service list] and [Nova service zones].

`status` is `disabled` while the service is disabled and `enabled`
otherwise; `disabled_reason` is the recorded reason or `null`. Nova
reports a service `down` while it is forced down and otherwise `up` while
its last state report is recent, which SandStack treats as always.
`updated_at` is the time of that report, and services report every few
seconds. SandStack reports at the sandbox clock on each read, formatted
like `2026-12-20T01:02:03.000000`. See the [Nova service group driver].

## Filters

`host` and `binary` keep the services whose field equals the value.
With repeated parameters the last value applies, and an empty value does
not filter. Below 2.75 other parameters are ignored; from 2.75 they
return `400`. See [API cleanups](compute-microversion-changes.md#api-cleanups)
and the [Nova service query schema].

## Microversions

| Microversion | Change |
| --- | --- |
| 2.11 | Each service adds `forced_down`; the `force-down` action |
| 2.53 | `id` is the service UUID instead of the integer ID; `PUT /os-services/{service_id}` replaces the actions |

2.69 changes the views only for services in an unreachable cell, and
SandStack's one cell is always reachable. See the [Nova service views].

## Update the compute service

`os_compute_api:os-services:update` requires the `admin` role, and Nova
checks it after the body schema. Only the `nova-compute` service can be
updated; another binary returns `400` `Updating a {binary} service is
not supported. Only nova-compute services can be updated.`.

Below 2.53, send `PUT /os-services/{action}` with `host` and `binary`,
plus optional `disabled_reason` and, from 2.11, `forced_down`:

| Action | Effect | Response `service` |
| --- | --- | --- |
| `enable` | Enables the service and clears the reason | `host`, `binary`, `status` |
| `disable` | Disables the service without a reason | `host`, `binary`, `status` |
| `disable-log-reason` | Disables the service with `disabled_reason`, or `400` `Missing disabled reason field` | `host`, `binary`, `status`, `disabled_reason` |
| `force-down`, from 2.11 | Sets `forced_down`, or `400` `Missing forced_down field` | `host`, `binary`, `forced_down` |

Another action returns `404` `Unknown action`. A `host` other than
`sandstack` returns `404` `Host '{host}' is not mapped to any cell`.
See the [Nova service actions].

From 2.53, send `PUT /os-services/{service_id}` with the service UUID and
at least one of `status` (`enabled` or `disabled`) and `forced_down`;
`disabled_reason` applies with `disabled`. Nova answers `200` with the
full service view:

| Request | Response |
| --- | --- |
| ID that is not a UUID | `400` `Invalid uuid {id}` |
| Unknown UUID | `404` `Service {id} could not be found.` |
| `enabled` with `disabled_reason` | `400` `Specifying 'disabled_reason' with status 'enabled' is invalid.` |
| No `status` or `forced_down` | `400` `No updates were requested. Fields 'status' or 'forced_down' should be specified.` |

See the [Nova service update].

## Effects on scheduling

While the compute service is disabled, Nova syncs the
`COMPUTE_STATUS_DISABLED` trait to Placement, which then returns no
allocation candidates. A new server goes to `ERROR` with the fault `No
valid host was found. `, the [availability zone
list](compute-availability-zones.md#list-availability-zones) reports
`nova` as not available, a create naming `nova` returns `400`, the
[hypervisor](compute-hypervisors.md) reports `disabled`, and its
statistics count no node. While the service is forced down but enabled,
the scheduler's ComputeFilter rejects the host, so a new server goes to
`ERROR` with `No valid host was found. There are not enough hosts
available.`, the hypervisor reports `down`, and its uptime returns
`400` `Compute service of sandstack is unavailable at this time.`. See the [Nova status
filter], [Nova placement failure], and [Nova compute filter].

A [forced host](compute-availability-zones.md) passes [no scheduler
filter](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/host_manager.py#L589-L612),
so an administrator's server for `nova:sandstack` boots while the service is
forced down. A disabled service still refuses it, because Placement offers no
candidate.

A resize with the service disabled answers `202`, fails in the scheduler,
and leaves the server unchanged with an `error` migration. Unshelving an
offloaded server while the service is disabled or forced down answers `202`
and leaves it `SHELVED_OFFLOADED`.

## Actions on a forced-down host

Nova refuses a resize, a resize confirmation, and a volume detach with `409`
`Service is unavailable at this time.` in every microversion. A cold
migration gets the same answer, and live migration and evacuation are
described in [migrations](compute-migrations.md). A revert is not refused.

Other server actions complete as they do while the service is up. See the
[Nova host check] and [Nova resize confirmation].

## Delete a service

`DELETE /os-services/{service_id}` needs
`os_compute_api:os-services:delete`, the `admin` role, and answers `204`.
The ID is the integer below 2.53, where another value gets `400`
`Invalid input received: id must be an integer`, and the UUID from 2.53,
where another value gets `400` `Invalid uuid {id}`. An unknown service
gets `404` `Service {id} not found.`. The record stays deleted until the
sandbox resets.

Deleting `nova-compute` gets `409` while the host has a server, and then
while a resize or cold migration waits to be confirmed or reverted: `Unable
to delete compute service that has in-progress migrations. Complete the
migrations or delete the instances first.` A shelved-offloaded server is not
on the host, but its unconfirmed migration still counts until the server is
deleted. Otherwise
it also takes `sandstack` out of every aggregate and unmaps it: hosts
calls, service updates, and aggregate host actions answer `404`, no
hypervisor or availability zone is listed, and a new server finds no
valid host, including an offloaded server that is unshelved.
Deleting the scheduler or conductor record only removes it from the
lists. A running `nova-compute` does not recreate a deleted record, so only
a reset brings it back. See the [Nova service delete] and the
[Nova state report].

[Nova host check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L215-L245
[Nova resize confirmation]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4256-L4282
[Nova service delete]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L242-L366
[Nova state report]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/servicegroup/drivers/db.py#L90-L127
[Nova service actions]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L133-L221
[Nova service update]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L427-L504
[Nova status filter]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/request_filter.py#L248-L260
[Nova placement failure]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/manager.py#L277-L283
[Nova compute filter]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/filters/compute_filter.py#L35-L48

[Nova service policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/services.py#L38-L75
[Nova service list]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L54-L78
[Nova service zones]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/availability_zones.py#L67-L86
[Nova service group driver]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/servicegroup/drivers/db.py
[Nova service query schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/services.py#L71-L82
[Nova service views]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L84-L125
