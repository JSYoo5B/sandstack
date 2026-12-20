# Server external events in the Compute sandbox

[Compute sandbox](compute.md)

Other services report changes to a server with Nova's
`POST /os-server-external-events`. Neutron sends network events, Cinder
sends `volume-extended`, Ironic sends `power-update`, and Cyborg sends
`accelerator-request-bound`. SandStack
serves the route on the projectless and project-qualified Compute paths.
Gophercloud has no client for it, so send the request directly.

## Request

The body is `{"events": [...]}` with at least one event:

| Field | Rule |
| --- | --- |
| `name` | Required event name allowed at the request microversion |
| `server_uuid` | Required UUID string |
| `status` | Optional: `failed`, `completed`, or `in-progress` |
| `tag` | Optional string of at most 255 characters |

Other fields return `400`. The event names grow with the microversion:

| Microversion | Names |
| --- | --- |
| 2.1 | `network-changed`, `network-vif-plugged`, `network-vif-unplugged`, `network-vif-deleted` |
| 2.51 | adds `volume-extended` |
| 2.76 | adds `power-update` |
| 2.82 | adds `accelerator-request-bound` |

Nova adds `volume-reimaged` at 2.93, above SandStack's maximum of 2.82,
so it returns `400`. See the
[Nova event schema] and [Nova event statuses].

Nova validates the body before it checks
`os_compute_api:os-server-external-events:create`, which allows the
`service` or `admin` role on a project-scoped token. See
[Compute policy](compute-policy.md#route-rules).

## Response

Nova answers with the request's events in order, each with `status`
and `code` added. Keys keep the request order, `status` replaces a
requested value in place, and `code` comes last. The HTTP status is
`200` when every event has code `200`, and `207` otherwise.

| Code | `status` | Condition |
| --- | --- | --- |
| `404` | `failed` | The server does not exist or is deleted. A token without the `admin` role sees only its own project's servers. |
| `400` | `failed` | `volume-extended`, `power-update`, or `accelerator-request-bound` has no `tag`. |
| `422` | `failed` | The server has no compute host, such as a shelved-offloaded server. |
| `200` | `completed` | The event is accepted. |

The checks run in that order for each event. See the [Nova event
handler] and [Nova instance filter].

## Effects

For accepted events Nova records an instance action before it casts the
events to the compute host. The action carries the caller's project, user,
and request ID:

| Event | Action |
| --- | --- |
| `volume-extended` | `extend_volume` |
| `power-update` with tag `POWER_ON` | `start` |
| `power-update` with tag `POWER_OFF` | `stop` |

Read them through [server actions](compute-actions.md). Other events and
other `power-update` tags record nothing. See the [Nova event dispatch].

Nova handles the events on the compute host after the response, and
SandStack has no compute host process. Accepted events therefore change no
server state: `power-update` does not change the power or VM state,
network events do not complete waiting operations,
`volume-extended` does not resize the guest's disk view, and
`accelerator-request-bound` binds no accelerator.

[Nova event schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/server_external_events.py#L17-L71
[Nova event statuses]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/external_event.py#L47
[Nova event handler]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_external_events.py#L86-L179
[Nova instance filter]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1808-L1813
[Nova event dispatch]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6171-L6244
