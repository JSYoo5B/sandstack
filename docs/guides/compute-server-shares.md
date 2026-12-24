# Server shares

From Compute microversion 2.97, a server can have Manila shares attached. The
shares are [share fixtures](share-fixtures.md), which stand in for Manila.
Gophercloud v2.15.0 has no calls for these routes; raw HTTP tests cover them.

| Request | Response |
| --- | --- |
| `GET /servers/{server_id}/shares` | `200` with `shares`, each with `share_id`, `status`, and `tag` |
| `GET /servers/{server_id}/shares/{share_id}` | `200` with `share`; an administrator also reads `export_location` and `uuid` |
| `POST /servers/{server_id}/shares` | `201` with `share` in status `attaching` |
| `DELETE /servers/{server_id}/shares/{share_id}` | `200` with an empty body |

Below 2.97 the routes return `404`. The policy rules are
`os_compute_api:os-server-shares:index` and `:show` for project readers and
`:create` and `:delete` for project members, as in the [Nova share policies].

## Attach a share

```json
{"share": {"share_id": "0b6f6a51-6c4e-4f43-9f0a-1f2a3b4c5d01", "tag": "data"}}
```

`tag` is optional, holds 1 to 255 letters, digits, and hyphens, and defaults
to the share ID. The server must be stopped. The [Nova share controller] then
checks the following, in order:

| Condition | Response |
| --- | --- |
| The server is not `SHUTOFF` | `409` `Cannot 'create share' instance {id} while it is in vm_state {state}` |
| The server's flavor has no `hw:mem_page_size` | `409` `Feature not supported because either compute or instance are not configured correctly.` |
| The token cannot see the share | `404` `Share {share_id} could not be found.` |
| The share is not `available` | `409` `Share {share_id} is in '{status}' status instead of 'available' status.` |
| The share has no export location | `409` `Share {share_id} export location is missing.` |
| The protocol is not `NFS` or `CEPHFS` | `409` `Share protocol {protocol} is not supported.` |
| The share or the tag is already on the server | `409` `Share '{share_id}' or tag '{tag}' already associated to this server.` |

The emulated host supports virtiofs but has no file-backed memory, so the
flavor must request shared memory pages. Set the extra spec on a flavor before
creating the server, or resize the server to such a flavor.

The share is `inactive` when the response arrives, and the server records an
`attach_share` action with a `compute_allow_share` event. A fixture with
`access_state` `error` leaves the share in `error` and the action failed.

Nova grants read and write access to the host: an `ip` rule for NFS, shared by
the host's servers, or a `cephx` rule per server for CephFS. The fixture
control shows these rules.

## Detach a share

The server must be `SHUTOFF` or `ERROR`; otherwise the response is `409`
`Cannot 'delete share' instance {id} while it is in vm_state {state}`. A
`detach_share` action records a `compute_deny_share` event. The NFS rule stays
while another server has the share. A share removed from the fixtures can still
be detached.

## Server actions

| Action | Effect on attached shares |
| --- | --- |
| Start, reboot | `active` |
| Stop, resize | `inactive` |
| Rescue | `inactive`, and stays so after unrescue |
| Pause, unpause, confirm or revert a resize | None |
| Delete | Access is removed, with a `compute_deny_share` event per share |
| Suspend, shelve, evacuate, live migrate | `409` `Feature not supported with instances that have shares.` |
| Rebuild | `400` with the same message, because the [Nova rebuild handler] leaves the refusal to the [Nova unsupported feature handler] |

A CephFS share removed from the fixtures cannot be mounted. Starting,
rescuing, or hard rebooting its server then puts the server in `ERROR` with a
failed action, except that a hard reboot leaves an `ACTIVE` server unchanged.
An NFS share keeps its recorded export location and is unaffected.

SandStack emits no notifications and does not model older compute services,
so Nova's refusals for them do not occur. See the [Nova share manager].

[Nova share controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_shares.py
[Nova share manager]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/share_management.py
[Nova rebuild handler]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L1338-L1370
[Nova unsupported feature handler]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L788-L796
[Nova share policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/server_shares.py
