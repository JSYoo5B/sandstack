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
is hidden. SandStack models one enabled compute host in the
`default_availability_zone`, `nova`, and no aggregates, so the list
holds that single zone. Query parameters are ignored, as Nova's v2.1
query schema allows. See the [Nova availability zone controller], [Nova
zone collection], [Nova availability zone options], and [Gophercloud
availability zones].

## List zones with hosts

`availabilityzones.ListDetail` sends `GET /os-availability-zone/detail`.
Nova's default rule for `os_compute_api:os-availability-zone:detail`
requires the admin role. SandStack fixture tokens carry no admin role,
so it returns `403` with:

```json
{"forbidden":{"code":403,"message":"Policy doesn't allow os_compute_api:os-availability-zone:detail to be performed."}}
```

See the [Nova availability zone policies].

## Boot in an availability zone

Set `servers.CreateOpts.AvailabilityZone` to a listed zone name. Nova
validates `availability_zone` as a name of 1 to 255 characters without
leading or trailing spaces. After the flavor lookup and before image,
network, and key pair checks, it rejects a zone that holds no enabled
compute service with `400`:

```json
{"badRequest":{"code":400,"message":"The requested availability zone is not available"}}
```

SandStack accepts `nova` and boots the server as if no zone was given.
Any other name, including `internal`, returns that `400`. See the [Nova
create zone parsing] and [Nova create zone check].

## Omissions

- The `zone:host`, `zone:host:node`, and `zone::node` forms force a host
  and need the admin-only `os_compute_api:servers:create:forced_host`
  rule in Nova. SandStack returns `400` for any zone that contains `:`
  instead of Nova's `403`.
- Server detail does not report `OS-EXT-AZ:availability_zone`.
- Aggregates, disabled services, and unavailable zones are not modeled.

## Verification

Run `go test ./...`. A unit test checks the listed zone. Others check
that a server boots in `nova` and that an unknown zone is rejected after
the flavor lookup and before the image check, without recording a
server. A Gophercloud test lists the zones, boots a server in the listed
zone, and checks the `400` for an unknown zone and the `403` for the
detail list. Raw HTTP tests check the exact list and detail bodies on the
projectless and project-scoped URLs and the boot responses for unknown,
blank, forced-host, and listed zones against the pinned Nova source. No
reference deployment was observed.

[Nova availability zone controller]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/availability_zone.py#L37-L128
[Nova zone collection]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/availability_zones.py#L108-L158
[Nova availability zone options]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/conf/availability_zone.py#L20-L44
[Nova availability zone policies]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/policies/availability_zone.py#L24-L49
[Nova create zone parsing]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/servers.py#L766-L798
[Nova create zone check]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/compute/api.py#L2286-L2291
[Gophercloud availability zones]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/availabilityzones/requests.go#L1-L20
