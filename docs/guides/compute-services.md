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
`default_availability_zone` `nova` without aggregates, and every other
service in `internal_service_availability_zone`, `internal`. See the
[Nova service list] and [Nova service zones].

Every service is `enabled` and `up`, with `disabled_reason` `null`.
Nova reports a service `up` while its last state report is recent.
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
| 2.11 | Each service adds `forced_down`, `false` here |
| 2.53 | `id` is the service UUID instead of the integer ID |

2.69 changes the views only for services in an unreachable cell, and
SandStack's one cell is always reachable. See the [Nova service views].

## Not served

`PUT /os-services/{action}` below 2.53, `PUT /os-services/{id}` from
2.53, and `DELETE /os-services/{id}` return `404`. SandStack does not
model disabling, forcing down, or deleting a service, or the effect of
that on scheduling and availability zones.

[Nova service policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/services.py#L38-L75
[Nova service list]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L54-L78
[Nova service zones]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/availability_zones.py#L67-L86
[Nova service group driver]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/servicegroup/drivers/db.py
[Nova service query schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/services.py#L71-L82
[Nova service views]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L84-L125
