# Agents in the Networking sandbox

[Networking sandbox](network.md)

Use an administrator token to manage the sandbox's agents and to choose which
agent hosts a network or a router. A member receives an empty agent list and `404
HTTPNotFound` for one agent.

## Agents

SandStack models one DHCP agent and one L3 agent on the single `sandstack`
host, both enabled, alive, and in the `nova` zone. `GET /v2.0/agents` and
`GET /v2.0/agents/{id}` show them. `PUT` changes `admin_state_up` and
`description`, and `DELETE` removes an agent until a [reset](reset.md). Use
`List`, `Get`, `Update`, and `Delete` in Gophercloud's [agents package]. The
agents also decide the [availability zones](network-availability-zones.md).
See the [Neutron agent plugin] and the [agent policy rules].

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
unknown network, and the network list of an L3 agent is empty. A revision in
`If-Match` returns `500`, as on other requests that [Neutron cannot
constrain](network.md#make-a-write-conditional-on-a-revision). See the [DHCP
scheduler extension] and the [scheduler database].

## Schedule routers on the L3 agent

The `l3_agent_scheduler` extension records which L3 agent hosts a router.

| Request | Result |
| --- | --- |
| `GET /v2.0/agents/{agent_id}/l3-routers` | `200` with the hosted `routers` |
| `POST /v2.0/agents/{agent_id}/l3-routers` with `{"router_id": ...}` | `201` with `null` |
| `PUT /v2.0/agents/{agent_id}/l3-routers/{router_id}` | `501` |
| `DELETE /v2.0/agents/{agent_id}/l3-routers/{router_id}` | `204` |
| `GET /v2.0/routers/{router_id}/l3-agents` | `200` with the hosting `agents` |

Gophercloud's `ListL3Routers`, `ScheduleL3Router`, and `RemoveL3Router` send
the list, `POST`, and `DELETE`. All five require the administrator role. The
hosting agents
carry the same extra attributes as DHCP agents and a `null` `ha_state`.

An unhosted router is bound to the L3 agent when Neutron would announce a
change to the agents: creation with an external gateway, any update including
extra routes, adding or removing an interface, and creating, changing, or
deleting a floating IP on it. Creating a router without a gateway does not
schedule it. Enabling a disabled L3 agent binds every unhosted router.
Disabling the agent keeps its bindings and deleting it removes them. The
default scheduler ignores availability zone hints, and so does SandStack. See
the [L3 notifications] and the [L3 scheduler].

`POST` for a router the agent already hosts changes nothing. An unknown router
returns `404 RouterNotFound`, an unknown agent `404 AgentNotFound`, and a
disabled agent or an agent of another type `404 InvalidL3Agent`. The router
list of an unknown agent also returns `404 InvalidL3Agent`, as
[ML2/OVN does](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/ovn_l3/plugin.py#L535-L551). `DELETE`
succeeds when the agent does not host an existing router. A body that is not
JSON or lacks `router_id`, the agent list of an unknown router, and a revision
in `If-Match` behave as for DHCP scheduling. See the [L3 scheduler extension]
and the [L3 scheduler database].

`PUT` answers `501` without looking up the agent or the router:

```json
{"NotImplementedError":{"type":"NotImplementedError","message":"Updating a router in an L3 agent is not supported for this backend","detail":""}}
```

The [scheduler update] of a legacy L3 agent, which the sandbox agent is,
refuses every request. The body is decoded and the policy checked first, so
malformed JSON answers `400` and a caller without the role `403`. The [OVN
router plugin] changes the chassis priority of a router on an OVN gateway
agent instead. SandStack models no such agent.

## Differences from Neutron

- SandStack creates no `network:dhcp` port for a hosted network, so removing a
  binding reserves no port.
- A change of a gateway subnet's gateway address does not schedule its
  routers.
- Networks and routers report their availability zone hints, as
  [ML2/OVN does](network-availability-zones.md#read-zone-fields), not the zones
  of their agents.
- Neutron can move networks and routers away from an agent that stops reporting. The
  sandbox agents are always alive.

[agents package]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/agents/requests.go
[Neutron agent plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/agents_db.py
[agent policy rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/agent.py
[DHCP notifier]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/rpc/agentnotifiers/dhcp_rpc_agent_api.py
[DHCP scheduler]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/scheduler/dhcp_agent_scheduler.py
[DHCP scheduler extension]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/dhcpagentscheduler.py
[scheduler database]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/agentschedulers_db.py
[L3 notifications]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L2225-L2450
[L3 scheduler]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/scheduler/l3_agent_scheduler.py
[L3 scheduler extension]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/l3agentscheduler.py
[scheduler update]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_agentschedulers_db.py#L161-L169
[OVN router plugin]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/ovn_l3/plugin.py#L654-L681
[L3 scheduler database]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_agentschedulers_db.py
