# Availability zones in the Networking sandbox

[Networking sandbox](network.md)

Use the project token from the [Identity fixture](identity.md) to list the
Neutron availability zones and to place networks and routers in them. This
guide follows Neutron at commit `b30db8579b9d89d961c5c76e61026dea7a60c576`
and neutron-lib at commit `e80ebb3510605e7f703abffad23f2b7a8d0a9c1b`.

## Zone model

Neutron derives its zones from agents. A DHCP agent contributes a `network`
zone and an L3 agent, or a gateway chassis under ML2/OVN, contributes a
`router` zone. Each agent reports the `[AGENT] availability_zone` option,
which defaults to `nova`. A zone is `available` while any of its agents is administratively up. See the [Neutron
zone collection] and [Neutron agent zone option].

SandStack models the single-host deployment that its other services use: one
DHCP agent and one OVN gateway agent, both up, in the default `nova` zone.
This matches the single `nova` zone in the [Compute sandbox](compute-availability-zones.md).
Administrators can change these [agents](network-agents.md). A zone reports
`unavailable` while its agent is disabled, and still accepts hints. Deleting
the agent removes its zone, so a hint for that resource then returns
`404 AvailabilityZoneNotFound` until a [reset](reset.md). See the [agent zone
check].

## List availability zones

Send `GET /network/v2.0/availability_zones`. Neutron's default
`get_availability_zone` rule requires the `reader` role, which the fixture's
`member` role implies. SandStack returns `200` with:

```json
{"availability_zones":[{"name":"nova","resource":"network","state":"available"},{"name":"nova","resource":"router","state":"available"}]}
```

Filter by `name`, `resource`, or `state`. A repeated key matches any of its
values, and different keys must all match. Unmatched filters return
`{"availability_zones":[]}`. Any other filter key returns `400` with the
`HTTPBadRequest` type and a message such as
`['host'] is invalid attribute for filtering`. See the [Neutron availability
zone definition], [Neutron filter validation], and [Neutron availability
zone policy].

Gophercloud v2.15.0 has no Neutron availability zone package. Read the list
with `client.Get(ctx, client.ServiceURL("availability_zones"), &body, nil)`
on the client from `openstack.NewNetworkV2`.

## Create a network or router with hints

Set `AvailabilityZoneHints` in `networks.CreateOpts` or `routers.CreateOpts`,
or send `availability_zone_hints` in the `network` or `router` object. Each
hint must name a zone listed for that resource, so SandStack accepts only
`nova`. Neutron validates the hints before it stores them:

| Request | Response |
| --- | --- |
| A value that is not a list | `400` `HTTPBadRequest`: `Invalid input for availability_zone_hints. Reason: 'nova' is not a list.` |
| A repeated hint | `400` `HTTPBadRequest`: `Invalid input for availability_zone_hints. Reason: Duplicate items in the list: 'nova'.` |
| A hint that is not a string | `400` `HTTPBadRequest`: `Invalid input for availability_zone_hints. Reason: '1' is not a valid string.` |
| Hints longer than 255 characters as JSON | `400` `InvalidInput`: `Invalid input for operation: Too many availability_zone_hints specified.` |
| An unknown zone | `404` `AvailabilityZoneNotFound`: `AvailabilityZone zone-a could not be found.` |

Neutron sorts the hints before it checks them. With several unknown zones,
SandStack reports the first in sorted order, while Neutron reports an
arbitrary one. A rejected request creates nothing. See the [Neutron network
zone definition], [Neutron router zone definition], [Neutron hint validator],
[Neutron hint sorting], [Neutron network hint storage], [Neutron router hint
storage], and [Neutron zone check].

## Read zone fields

Networks and routers report `availability_zone_hints`, the stored hints or
`[]`, and `availability_zones`. SandStack reports the stored hints as the
zones, as the ML2/OVN mechanism driver and OVN L3 plugin do: they read the
hints back from the OVN logical switch or router instead of asking agents.
An unhinted network or router therefore reports `[]`, and a network hinted
with `nova` reports `["nova"]`. The `default_availability_zones` option is
empty by default, so unhinted resources keep `[]` hints. Gophercloud
extracts the hints into `AvailabilityZoneHints` but does not extract
`availability_zones`. See the [OVN network zones], [OVN router zones], and
[Neutron default zone hints].
With the ML2/OVS agents Neutron would instead report the zones of the hosting
agents, so the [agent bindings](network-agents.md) do not change these values
here.

## Update hints

Router hints are writable, as the `router-availability-zone-hints-writable`
extension [definition][writable hints] declares. A `PUT` replaces them, an
empty list clears them, and changed hints are checked like those of a create.
Network hints are read-only after creation. A network `PUT` that includes
`availability_zone_hints` returns `400` with the `HTTPBadRequest` type and
`Cannot update read-only attribute availability_zone_hints`. A `POST` or
`PUT` that includes `availability_zones` returns `400`.

## Omissions

- The list ignores `sort_key`, `sort_dir`, `limit`, `marker`, and
  `page_reverse`, because Neutron registers this resource without sorting or
  pagination. `fields` keeps only the named attributes of each zone.
- Agents report no zone other than `nova`.
- The zone list follows the agent-based model with one `nova` zone for each
  resource. ML2/OVN lists only `router` zones taken from gateway chassis
  options, so a deployment without configured chassis zones lists none and
  rejects every hint.

## Verification

Run `go test ./...`. Unit tests check the listed zones and filters, that
known hints are stored, and that an unknown hint rejects network and router
creation without recording either. A Gophercloud test lists the zones,
creates a network and a router with hints, and checks the `404` for unknown
hints. A raw HTTP test checks the exact list bodies, filter errors, network
and router bodies with the new fields, hint validation errors, and
read-only updates against the pinned Neutron source.

A DevStack reference run with ML2/OVN, recorded in the [Networking
verification](network.md#reference-run), reported `availability_zones` as
`[]` for unhinted networks and routers and listed no zones, because its
chassis have no zone configured. SandStack keeps its `nova` zone so that
hints remain usable.

[agent zone check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/agent.py
[Neutron zone collection]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/agents_db.py#L87-L177
[Neutron agent zone option]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/conf/agent/common.py#L143-L148
[Neutron availability zone definition]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/availability_zone.py#L37-L48
[Neutron filter validation]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/api/api_common.py#L95-L118
[Neutron availability zone policy]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/conf/policies/availability_zone.py#L21-L43
[Neutron network zone definition]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/network_availability_zone.py#L31-L44
[Neutron router zone definition]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/router_availability_zone.py#L32-L44
[Neutron hint validator]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/validators/availability_zone.py#L40-L48
[Neutron hint sorting]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/common/utils.py#L1034-L1037
[Neutron network hint storage]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/plugins/ml2/plugin.py#L1274-L1279
[Neutron router hint storage]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/availability_zone/router.py#L43-L52
[Neutron zone check]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/agents_db.py#L161-L177
[OVN network zones]: https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/plugins/ml2/drivers/ovn/mech_driver/mech_driver.py#L1752-L1758
[OVN router zones]: https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/services/ovn_l3/plugin.py#L501-L506
[Neutron default zone hints]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/conf/common.py#L50-L59
[writable hints]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/router_availability_zone_hints_writable.py
