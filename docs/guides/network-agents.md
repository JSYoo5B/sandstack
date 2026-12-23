# Agents in the Networking sandbox

[Networking sandbox](network.md)

Use an administrator token to manage the sandbox's agents and to choose which
agent hosts a network. A member receives an empty agent list and `404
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

## Differences from Neutron

- SandStack creates no `network:dhcp` port for a hosted network, so removing a
  binding reserves no port.
- Neutron can move networks away from an agent that stops reporting. The
  sandbox agents are always alive.

[agents package]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/agents/requests.go
[Neutron agent plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/agents_db.py
[agent policy rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/agent.py
[DHCP notifier]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/rpc/agentnotifiers/dhcp_rpc_agent_api.py
[DHCP scheduler]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/scheduler/dhcp_agent_scheduler.py
[DHCP scheduler extension]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/dhcpagentscheduler.py
[scheduler database]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/agentschedulers_db.py
