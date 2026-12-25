# Agents in the Networking sandbox

[Networking sandbox](network.md)

Use an administrator token to manage the sandbox's agents and to choose which
agent hosts a network or a router. A member receives an empty agent list and `404
HTTPNotFound` for one agent.

## Agents

SandStack models one DHCP agent and one `OVN Controller Gateway agent` on the
single `sandstack` host, both enabled, alive, and in the `nova` zone. `GET /v2.0/agents` and
`GET /v2.0/agents/{id}` show them. `PUT` changes `admin_state_up` and
`description`, and `DELETE` removes an agent until a [reset](reset.md). Use
`List`, `Get`, `Update`, and `Delete` in Gophercloud's [agents package]. The
agents also decide the [availability zones](network-availability-zones.md).
See the [Neutron agent plugin], the [OVN agents], and the [agent policy rules].

## Schedule networks on the DHCP agent

The `dhcp_agent_scheduler` extension records which DHCP agent hosts a network.

| Request | Result |
| --- | --- |
| `GET /v2.0/agents/{agent_id}/dhcp-networks` | `200` with the hosted `networks` |
| `POST /v2.0/agents/{agent_id}/dhcp-networks` with `{"network_id": ...}` | `201` with `null` |
| `DELETE /v2.0/agents/{agent_id}/dhcp-networks/{network_id}` | `204` |
| `GET /v2.0/networks/{network_id}/dhcp-agents` | `200` with the hosting `agents` |

Gophercloud's `ListDHCPNetworks`, `ScheduleDHCPNetwork`, and
`RemoveDHCPNetwork` send the first three. All four require the administrator
role; another caller receives `403 PolicyNotAuthorized`. The hosting agents
also carry `resource_versions`, `resources_synced`, and
`ha_chassis_priority`, which the agent resource hides.

`POST /v2.0/agents` creates nothing. A valid `agent` object from an
administrator returns `400 BadRequest`, `Bad agents request: Agent creation
using API is not supported..`, from the [agent
plugin](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/agent.py#L58-L66).
Every agent attribute, and any other name, is refused first with
`400 HTTPBadRequest`, and another caller receives `403`.

### Automatic scheduling

An unhosted network is bound to the DHCP agent when a subnet or a port is
created on it, including a router interface port. Creating the network alone
does not schedule it. The agent must be enabled and in one of the network's
hinted zones, if the network has hints. Enabling a disabled DHCP agent also
binds every unhosted network that has a subnet with DHCP enabled, as the
agent's synchronization does. Disabling the agent keeps its bindings, deleting
it removes them, and a removed binding returns with the next subnet or port.
See the [DHCP notifier] and the [DHCP scheduler].

### Errors

| Condition | Response |
| --- | --- |
| Unknown network on `POST` | `404 NetworkNotFound` |
| Unknown agent | `404 AgentNotFound` |
| A disabled agent or an agent of another type on `POST` | `404 InvalidDHCPAgent` |
| The agent already hosts the network | `409 NetworkHostedByDHCPAgent` |
| The agent does not host the network on `DELETE` | `409 NetworkNotHostedByDhcpAgent` |
| A body that is not JSON | `400 MalformedRequestBody` |
| A body without `network_id` | `500 HTTPInternalServerError` |

`GET /v2.0/networks/{network_id}/dhcp-agents` returns an empty list for an
unknown network, and the network list of the gateway agent is empty. A revision in
`If-Match` returns `500`, as on other requests that [Neutron cannot
constrain](network.md#make-a-write-conditional-on-a-revision). See the [DHCP
scheduler extension] and the [scheduler database].

## Schedule routers on the gateway agent

The `l3_agent_scheduler` extension shows which gateway agent hosts a router,
and `l3-agent-scheduler-ha-chassis-priority` adds the priority of each host.
SandStack answers these requests as the [OVN router plugin] does.

| Request | Result |
| --- | --- |
| `GET /v2.0/agents/{agent_id}/l3-routers` | `200` with the hosted `routers` |
| `POST /v2.0/agents/{agent_id}/l3-routers` with `{"router_id": ...}` | `201` with `null` |
| `PUT /v2.0/agents/{agent_id}/l3-routers/{router_id}` with `{"ha_chassis_priority": ...}` | `200` with `null` |
| `DELETE /v2.0/agents/{agent_id}/l3-routers/{router_id}` | `204` |
| `GET /v2.0/routers/{router_id}/l3-agents` | `200` with the hosting `agents` |

Gophercloud's `ListL3Routers`, `ScheduleL3Router`, and `RemoveL3Router` send
the list, `POST`, and `DELETE`. It has no call for `PUT` and cannot send a
priority. All five require the administrator role. The hosting agents carry
the same extra attributes as DHCP agents, with a number as
`ha_chassis_priority`.

### Hosts and priorities

A router is hosted when it receives an external gateway, at priority `32767`.
These changes host it again at that priority, even after a `DELETE`:

- A change of the number of its gateways.
- A gateway address on another subnet, including one that a gateway takes when
  its external network gains a subnet of an IP version it lacks.
- A new IPv4 gateway address on the same subnet while SNAT is enabled and the
  router has an interface on an IPv4 subnet.
- Any router update while a gateway address is on a subnet
  [without a default route] of the router. This applies to a subnet without a
  `gateway_ip`, and to the subnet of an extra gateway unless
  `enable_default_route_ecmp` is set or the first gateway uses that subnet.
- Any router update while SNAT is active and the gateways hold more than one
  IPv4 address.
- A change of the zone hints or `enable_default_route_bfd` of a router with a
  gateway. [Turning BFD off] matters only to a router with a default route, and
  a router without one is hosted again on every update while BFD is on.

Other router, interface, and floating IP changes leave the hosts alone. So does
moving a gateway from a subnet with a `gateway_ip` to an external network
without subnets, because its [new port] has no address to compare. Removing the gateway
keeps the hosts, so the router still lists its agent, but the agent no longer
lists the router. Disabling the agent changes nothing, and deleting it removes
its routers. See the [gateway update] and the [chassis group removal].

`POST` accepts `ha_chassis_priority` too. Without one, the agent goes one below
the lowest current priority, or to `32767` when the router has no host. A `PUT`
without a priority changes nothing and looks up neither the agent nor the
router.

### Errors for routers

| Condition | Response |
| --- | --- |
| A priority below `0` or above `32767`, before any lookup | `400 InvalidHAChassisPriority` |
| Unknown router on `POST` | `404 RouterNotFound` |
| Unknown agent, or the DHCP agent on `POST` | `404 InvalidL3Agent` |
| The agent already hosts the router on `POST` | `409 RouterHostedByL3Agent` |
| The agent does not host the router on `PUT` or `DELETE`, or the router is unknown | `409 RouterNotHostedByL3Agent` |
| The priority is assigned, including to the same agent | `409 HAChassisPriorityAlreadyAssigned` |
| A priority that is not an integer | `500 HTTPInternalServerError` |
| `POST` for a router that never had a gateway | `500 HTTPInternalServerError` |

A body that is not JSON or lacks `router_id`, the agent list of an unknown
router, and a revision in `If-Match` behave as for DHCP scheduling. See the
[L3 scheduler extension].

## Differences from Neutron

- SandStack creates no `network:dhcp` port for a hosted network, so removing a
  binding reserves no port.
- The host reaches every physical network, although its `bridge-mappings` name
  only `public`, so a gateway on any external network is hosted.
- After `enable_default_route_ecmp` is turned off, ML2/OVN keeps the default
  routes of the extra gateways until it builds the gateways again. SandStack
  counts them as removed, so the next update hosts the router again.
- When a gateway moves to an external network without subnets, ML2/OVN likewise
  [keeps the earlier routes and SNAT rules][gateway update]. SandStack drops them, so a later
  move back to a subnet, or an update while BFD is on, can host the router again
  where ML2/OVN does not.
- The OVN Neutron agent is not modeled.
- Networks and routers report their availability zone hints, as
  [ML2/OVN does](network-availability-zones.md#read-zone-fields), not the zones
  of their agents.
- Neutron can move networks and routers away from an agent that stops reporting. The
  sandbox agents are always alive.

[agents package]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/agents/requests.go
[OVN agents]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/agent/neutron_agent.py#L31-L116
[Neutron agent plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/agents_db.py
[agent policy rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/agent.py
[DHCP notifier]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/rpc/agentnotifiers/dhcp_rpc_agent_api.py
[DHCP scheduler]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/scheduler/dhcp_agent_scheduler.py
[DHCP scheduler extension]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/dhcpagentscheduler.py
[scheduler database]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/agentschedulers_db.py
[L3 scheduler extension]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/l3agentscheduler.py
[OVN router plugin]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/ovn_l3/plugin.py#L530-L694
[gateway update]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1692-L1803
[new port]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1536-L1550
[Turning BFD off]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1561-L1575
[without a default route]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1497-L1558
[chassis group removal]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/commands.py#L1315-L1323
