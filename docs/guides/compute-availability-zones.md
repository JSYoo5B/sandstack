# Availability zones in the Compute sandbox

[Compute sandbox](compute.md)

Use the project token from the [Identity fixture](identity.md) to list
the Nova availability zones and to boot a server in one of them. This
guide follows Nova at commit `6c8054c4143b4f4821295d74c90f23cc473142a7`.

## List availability zones

Use `availabilityzones.List` in Gophercloud v2.15.0. It sends
`GET /os-availability-zone` under the Compute endpoint. Every project
token is allowed, and SandStack returns `200` with:

```json
{"availabilityZoneInfo":[{"zoneName":"nova","zoneState":{"available":true},"hosts":null}]}
```

Nova builds the summary list from the zones of its compute services and
always sets `hosts` to `null`. A zone appears only while a service is in
it, and the `internal_service_availability_zone`, `internal` by default,
is hidden. SandStack models one compute host, so the list holds its
single zone: the zone of its [host aggregates](compute-aggregates.md), or
the `default_availability_zone`, `nova`, without one. While its `nova-compute` service is
[disabled](compute-services.md#update-the-compute-service), Nova lists
the zone with `"available": false`. Below microversion 2.102, query parameters are ignored, as Nova's v2.1
query schema allows. See the [Nova availability zone controller], [Nova
zone collection], [Nova availability zone options], and [Gophercloud
availability zones].

## List zones with hosts

`availabilityzones.ListDetail` sends `GET /os-availability-zone/detail`.
Nova's default rule for `os_compute_api:os-availability-zone:detail`
requires the admin role. Other tokens get `403` with:

```json
{"forbidden":{"code":403,"message":"Policy doesn't allow os_compute_api:os-availability-zone:detail to be performed."}}
```

An administrator gets every zone, including `internal`. A zone with an
enabled service is available and lists each host's enabled services with
`available`, `active`, and `updated_at`. `internal` holds `nova-scheduler`
and `nova-conductor`, and the compute host's zone holds `nova-compute`. A
zone without an enabled service is unavailable and reports `"hosts": null`.
See the [detailed view] and the [Nova availability zone policies].

[detailed view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/availability_zone.py#L63-L113

## Boot in an availability zone

Set `servers.CreateOpts.AvailabilityZone` to a listed zone name. Nova
validates `availability_zone` as a name of 1 to 255 characters without
leading or trailing spaces. After the flavor lookup and before image,
network, and key pair checks, it rejects a zone that holds no enabled
compute service with `400`:

```json
{"badRequest":{"code":400,"message":"The requested availability zone is not available"}}
```

SandStack accepts `nova` while the compute service is enabled and
records it on the server as Nova does.
Any other name, including `internal`, returns that `400`. See the [Nova
create zone parsing] and [Nova create zone check].

## Force a host or node

`availability_zone` also accepts `zone:host`, `zone:host:node`, and
`zone::node`. More than two `:` returns `400` `Invalid input received:
Unable to parse availability_zone`. A named host or node needs
`os_compute_api:servers:create:forced_host`, which defaults to
`context_is_admin`. From 2.74 it cannot be combined with `host` or
`hypervisor_hostname`, which returns `400`.

The API keeps the requested zone only when it matches the zone of the
forced host, or `nova` for an unknown host or a node alone, and drops it
otherwise. A dropped zone is neither checked nor pinned. A kept zone is
checked against the listed zones only when no host position is given, as
in `zone::node`.

Unlike the [2.74 fields](compute-microversion-changes.md), which return
`400` for an unknown destination, a forced destination is not validated.
The server is accepted and reaches `ERROR` with `No valid host was found. `.
The host name matches without regard to case; the node name is exact. A
forced server takes the same scheduling failures from a disabled compute
service. See the [Nova zone parsing], [Nova forced zone], and [Nova forced
hosts].

## Show the server zone

Server show and `GET /servers/detail` include
`OS-EXT-AZ:availability_zone` for every project token at v2.1. Nova
applies no policy to the field. The summary list, `GET /servers`, does
not include it. In Gophercloud v2.15.0, read
`servers.Server.AvailabilityZone`.

Nova reports the zone of the server's host once the scheduler picks one,
and stores that zone on the server at that point. Before that, it reports
the zone given at boot, or `""` when none was given, because
`default_schedule_zone` is unset. SandStack therefore reports:

| Server | `OS-EXT-AZ:availability_zone` |
| --- | --- |
| Scheduled, including a build that fails on the host | `nova` |
| Held in `BUILD`, or `ERROR` without a valid host, booted without a zone | `""` |
| Held in `BUILD`, or `ERROR` without a valid host, booted in `nova` | `nova` |

A server reaches `ERROR` without a valid host through
[`fail-create`](compute-servers.md#wait-for-the-server) or an occupied
[anti-affinity group](compute-server-groups.md#scheduling-on-one-host).
The fixture server runs on the host and reports `nova`. Create responses
omit the field. Rebuild and update responses omit it at v2.1, as in Nova
before microversion 2.75. See the [Nova server view], [Nova summary
view], [Nova server zone lookup], [Nova scheduled zone], and [Nova
update and rebuild views].

## Omissions

- Nova reports `UNKNOWN` for a server in a down cell. SandStack has no
  cells.
- A forced-down compute service fails a forced server as it fails any
  other. Nova skips its service filter for a forced destination.
- A forced server that exceeds an anti-affinity group fails with the
  scheduler's message. Nova fails it later, on the compute host.

## Verification

Run `go test ./...`. A unit test checks the listed zone. Others check
that a server boots in `nova` and that an unknown zone is rejected after
the flavor lookup and before the image check, without recording a
server. A Gophercloud test lists the zones, boots a server in the listed
zone, and checks the `400` for an unknown zone and the `403` for the
detail list. Raw HTTP tests check the exact list and detail bodies on the
projectless and project-scoped URLs and the boot responses for unknown,
blank, forced-host, and listed zones against the pinned Nova source.

Unit tests check the server zone of scheduled, unscheduled, and held
servers with and without a requested zone. A Gophercloud test reads the
zone from server show and the detail list. A raw HTTP test checks the
field on show and the detail list, its absence from the summary list,
and `""` for an `ERROR` server without a valid host. No reference
deployment was observed.

[Nova availability zone controller]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/availability_zone.py#L37-L128
[Nova zone collection]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/availability_zones.py#L108-L158
[Nova availability zone options]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/conf/availability_zone.py#L20-L44
[Nova availability zone policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/availability_zone.py#L24-L49
[Nova create zone parsing]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/servers.py#L766-L798
[Nova create zone check]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/compute/api.py#L2286-L2291
[Nova server view]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/views/servers.py#L263-L335
[Nova summary view]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/views/servers.py#L102-L131
[Nova server zone lookup]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/availability_zones.py#L181-L212
[Nova scheduled zone]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/conductor/manager.py#L1751-L1756
[Nova update and rebuild views]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/servers.py#L1046-L1051
[Gophercloud availability zones]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/availabilityzones/requests.go#L1-L20

[Nova zone parsing]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L653-L681
[Nova forced zone]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L592-L668
[Nova forced hosts]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/host_manager.py#L511-L542
