# Availability zones in the Networking sandbox

[Networking sandbox](network.md)

Use the project token from the [Identity fixture](identity.md) to list the
Neutron availability zones and to place networks and routers in them. This
guide follows Neutron at commit `b30db8579b9d89d961c5c76e61026dea7a60c576`
and neutron-lib at commit `e80ebb3510605e7f703abffad23f2b7a8d0a9c1b`.

## Zone model

Neutron derives its zones from agents. A DHCP agent contributes a `network`
zone and an L3 agent contributes a `router` zone. Each agent reports the
`[AGENT] availability_zone` option, which defaults to `nova`. A zone is
`available` while any of its agents is administratively up. See the [Neutron
zone collection] and [Neutron agent zone option].

SandStack models the single-host deployment that its other services use: one
DHCP agent and one L3 agent, both up, in the default `nova` zone. This matches
the single `nova` zone in the [Compute sandbox](compute-availability-zones.md).
A deployment without agents would list no zones and reject every hint, which
no SandStack fixture represents.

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
`[]`, and `availability_zones`, the zones of the agents that host the
resource. SandStack treats every network and router as hosted by its single
agent and reports `["nova"]`. The `default_availability_zones` option is
empty by default, so unhinted resources keep `[]` hints. Gophercloud
extracts the hints into `AvailabilityZoneHints` but does not extract
`availability_zones`. See the [Neutron network zones], [Neutron router
zones], and [Neutron default zone hints].

## Update hints

Both attributes are read-only after creation. A `PUT` that includes
`availability_zone_hints` returns `400` with the `HTTPBadRequest` type and
`Cannot update read-only attribute availability_zone_hints`. A `POST` or
`PUT` that includes `availability_zones` returns `400`.

## Omissions

- The list returns `400` for `fields`, `sort_key`, `sort_dir`, `limit`,
  `marker`, and `page_reverse` instead of selecting columns or pages.
- Agents, unavailable zones, and the agent API are not modeled.
- Networks report `["nova"]` before any DHCP-enabled subnet exists, where an
  agent-based Neutron reports `[]` until it schedules the network.
- The ML2/OVN driver derives zones from chassis options instead of agents.
  SandStack follows the agent-based derivation.

## Verification

Run `go test ./...`. Unit tests check the listed zones and filters, that
known hints are stored, and that an unknown hint rejects network and router
creation without recording either. A Gophercloud test lists the zones,
creates a network and a router with hints, and checks the `404` for unknown
hints. A raw HTTP test checks the exact list bodies, filter errors, network
and router bodies with the new fields, hint validation errors, and
read-only updates against the pinned Neutron source. No reference
deployment was observed.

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
[Neutron network zones]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/agentschedulers_db.py#L518-L520
[Neutron router zones]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/l3_agentschedulers_db.py#L543-L544
[Neutron default zone hints]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/conf/common.py#L50-L59
