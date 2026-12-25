# Server action history in the Compute sandbox

[Compute sandbox](compute.md)

Use the Nova v2.1 action history to find the record of a server action a
client started. Each record names the action and carries the request ID
that Nova returned with the action response.

## Match an action to its request ID

Every Compute response carries a request ID in `X-Openstack-Request-Id`
and the same value in `X-Compute-Request-Id`. The value is `req-` followed
by a random UUID. Each request receives a new ID, including requests that
fail. SandStack ignores an inbound `X-Openstack-Request-Id`. In
Gophercloud v2.15.0, read the header from the action result, such as
`servers.Stop(...).Header`. See the [Nova request ID middleware],
[oslo.middleware request ID], and [oslo.context request ID].

## List and read server actions

Use `instanceactions.List` and `instanceactions.Get` in Gophercloud
v2.15.0. They send `GET /servers/{server_id}/os-instance-actions` and
`GET /servers/{server_id}/os-instance-actions/{request_id}`. The list
returns `200` with an `instanceActions` array, newest first. Show returns
`200` with an `instanceAction` object for the newest record with that
request ID. See the [Nova instance action reference], [Nova instance
action controller], [Nova action ordering], and [Gophercloud instance
action operations].

Each record has `action`, `instance_uuid`, `request_id`, `project_id`,
`user_id`, `start_time`, and `message`. The start time is UTC with six
fractional digits and no zone designator, such as
`2026-11-25T01:02:03.000000`. Gophercloud decodes this layout. SandStack
completes actions synchronously unless a test [holds
them](#hold-server-actions). `message` is `null`, or `Error` when one of
the action's events failed. See the
[Nova action fields] and [Gophercloud action decoding].

Version 2.1 accepts and ignores list and show query parameters such as
`limit`. See the [Nova action query schema].

From microversion 2.21, list and show also read the actions of a deleted
server, including its `delete` action. See [Actions of deleted
servers](compute-microversion-changes.md#actions-of-deleted-servers).

From 2.58 list reads `limit`, `marker`, and `changes-since`, and both
routes add `updated_at`. See [Action paging and
`updated_at`](compute-microversion-changes.md#action-paging-and-updated_at).
From 2.66 list also reads `changes-before`. See [Changes-before
filter](compute-microversion-changes.md#changes-before-filter).

Deleting a server in `VERIFY_RESIZE` first confirms the resize, so it
records `confirmResize` and then `delete` with one request ID. While the
compute service is forced down, Nova deletes the server itself and the
`delete` action has no events. See the [Nova delete handling].

[Nova delete handling]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2606-L2692

## Action events

Show adds `events`, newest first, for an administrator at every version and
for the server's project from 2.51. Each event has `event`, `start_time`,
`finish_time`, and `result`, which is `Success` or `Error`. The other fields
depend on the version and on two policy rules that default to `admin`. See
the [Nova action event policy] and [Nova event view].

| Field | From | Returned to |
| --- | --- | --- |
| `traceback` | 2.1 | `os-instance-actions:events` |
| `hostId` | 2.62 | everyone who gets `events` |
| `host` | 2.62 | `os-instance-actions:events` |
| `details` | 2.84 | `os-instance-actions:events:details` |

SandStack names each event after the API, conductor or compute step that
Nova [records][Nova event reporter]. Most actions have the one event of their
compute method, such as `compute_stop_instance`. The others are, oldest first:

| Action | Events |
| --- | --- |
| `lock`, `unlock` | `api_lock`, `api_unlock` |
| `createImage` | `compute_snapshot_instance`; `api_snapshot_instance` for a volume-backed server |
| `attach_volume`, `detach_volume` | `compute_attach_volume`, `compute_detach_volume`; `api_attach_volume`, `api_detach_volume` for a shelved offloaded server |
| `resize` | `conductor_migrate_server`, `cold_migrate`, `compute_prep_resize`, `compute_resize_instance`, `compute_finish_resize` |
| `migrate`, or a `resize` without a valid host | `conductor_migrate_server`, `cold_migrate`, both failed |
| `revertResize` | `compute_revert_resize`, `compute_finish_revert_resize`; then `compute_stop_instance` for a server that was stopped |
| `rebuild` | `rebuild_server`, `compute_rebuild_instance`; then `compute_stop_instance` for a stopped server |
| `evacuate` | `rebuild_server` |
| `live-migration` | `conductor_migrate_server`; `conductor_live_migrate_instance` from 2.34 |
| `shelve` | `compute_shelve_instance`; `compute_shelve_offload_instance` for a volume-backed server |
| `unshelve` | `get_image_info` unless volume-backed, `schedule_instances`, `compute_unshelve_instance` |
| `delete` | `compute_terminate_instance`, then `compute_deny_share` per share |
| `create` | `compute__do_build_and_run_instance`; `conductor_schedule_and_build_instances` when no host is valid |

See the [Nova API events], [Nova shelved volume events], [Nova rebuild stop],
[Nova revert stop], and [Nova cold migration failure].

A step starts at the action's `start_time` and finishes at once, or, for a
held build, image or action, when the test finishes it. Until then it has no
event, where Nova shows a running step with a `null` `finish_time` and
`result`. `details` holds the error text of a failed step. An error that is not
Nova's own, such as a Neutron conflict, shows only its class name, `Conflict`.
See the [Nova event details].

Some behavior depends on Nova internals that SandStack does not model:

- `traceback` is always `null`, where Nova returns the Python traceback of a
  failed step.
- `host` is the fixture compute host for every event. Nova reports the host of
  the service that ran the step, which can differ for `api_*` and conductor
  events.
- Nova finishes an event by its name, so when one action has several events
  with the same name, a later one can stay without a result. SandStack
  finishes each. See the [Nova event finish].
- Retries on another host, cross-cell resizes and successful live migrations
  do not happen, so their events do not appear.

`resetState` has no events, as in Nova, and neither does a `delete` that the
API service runs itself. A [held image](compute-snapshots.md#wait-for-the-snapshot)
gets its event as follows:

| Outcome | `createImage` event | `createBackup` event |
| --- | --- | --- |
| `complete-image` | `Success` | `Success` |
| `fail-image` | `Success` | `Error` |
| The server is deleted | `Success` | `Success` |
| The server's state is reset | `Error` | `Error` |

A failed upload does not fail a snapshot's event, because Nova's compute
method [starts the snapshot in the background][Nova snapshot task] and
returns. It takes a [backup][Nova backup task] before it returns. After a
delete, the compute service [stops without an error][Nova interrupted
snapshot]. After a state reset, its next update finds [another task
state][Nova task state conflict], and `details` holds `Conflict updating
instance {server_id}. Expected: {'task_state': ['image_backup']}. Actual:
{'task_state': None}`, with `image_snapshot_pending` for a snapshot. If the
compute service is down when the server is deleted, reset or evacuated, the
action keeps no event. Nova's result then depends on when the service stopped
and whether it returns.

When one [external event](compute-external-events.md) request records several
actions on a server, all its events belong to the newest one, because Nova
starts every action first and then finds the [action by request
ID][Nova event start].

[Nova event start]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L3950-L3985
[Nova event finish]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L3993-L4035
[Nova event reporter]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/utils.py#L1418-L1486
[Nova API events]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5169-L5215
[Nova shelved volume events]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5301-L5435
[Nova rebuild stop]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4085-L4095
[Nova revert stop]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5786-L5797
[Nova cold migration failure]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L418-L435
[Nova event details]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/base.py#L374-L394
[Nova snapshot task]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4585-L4636
[Nova backup task]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4570-L4589
[Nova interrupted snapshot]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4604-L4693
[Nova task state conflict]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L2367-L2402

## Hold server actions

To observe the statuses a server passes through during an action, hold
actions with the administrator token. The control is off by default.

```sh
controls="http://127.0.0.1:8080/_sandstack/compute"
token="X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}"

curl --fail -X PUT -H "$token" "$controls/hold-actions"
# request an action, such as a reboot, then finish it
curl --fail -X PUT -H "$token" "$controls/servers/$server_id/complete-action"
curl --fail -X DELETE -H "$token" "$controls/hold-actions"
```

A test can then wait with Gophercloud's `servers.WaitForStatus` for
`REBOOT`, `REBUILD` or `RESIZE`, finish the action, and wait for `ACTIVE`, or
fail a resize and check that the server keeps its flavor.

While held, a server reports the task state Nova's API sets and keeps its
`vm_state` and power state. Its status follows [Nova's status map]:

| Action | `OS-EXT-STS:task_state` | Status |
| --- | --- | --- |
| soft, hard reboot | `rebooting`, `rebooting_hard` | `REBOOT`, `HARD_REBOOT` |
| rebuild | `rebuilding` | `REBUILD` |
| resize, migrate | `resize_prep` | `RESIZE` |
| revert resize | `resize_reverting` | `REVERT_RESIZE` |
| confirm resize | none | `VERIFY_RESIZE` |
| change password | `updating_password` | `PASSWORD` |
| start, stop | `powering-on`, `powering-off` | unchanged |
| pause, unpause | `pausing`, `unpausing` | unchanged |
| suspend, resume | `suspending`, `resuming` | unchanged |
| rescue, unrescue | `rescuing`, `unrescuing` | unchanged |
| shelve, unshelve | `shelving`, `unshelving` | unchanged |
| delete | `deleting` | unchanged |
| [soft delete](compute-servers.md#soft-deletion), restore | `soft-deleting`, `restoring` | unchanged |

Other actions are refused as Nova refuses them by task state. A hard reboot
replaces a held reboot, pause, unpause, suspend or resume, and a delete
replaces any held action; a repeated delete changes nothing. While a confirm
is held, another confirm or revert returns `400`. An administrator's state
reset and an evacuation discard the held action.

A shelve that a delete, a state reset or `fail-action` cuts short leaves its
`queued` image in the Image service, as Nova does: the API deletes a shelve
image only for a [shelved server][Nova's shelved delete], and the
[compute service's shelve][Nova's shelve] does not delete the image when it
fails.

A held shelve whose queued image was deleted fails when it completes, as in
[Nova's snapshot upload]. The server keeps its state and the action's `message`
becomes `Error`.

[Nova's snapshot upload]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L3355-L3363

The flavor, resources, attachments, usage and quota change when the action
completes. A rebuild applies the requested name, image, metadata and other
attributes at once, and a shelve creates its queued image at once. Only a
server with a host and a reachable compute service holds a delete.

`fail-action` leaves what Nova's compute service leaves on a driver failure:

| Held action | Result |
| --- | --- |
| reboot, rebuild, suspend, resume, rescue, unrescue, delete | `ERROR` with a fault |
| confirm or revert resize | `ERROR` with a fault; the migration ends in `error` |
| resize, migrate | the server keeps its state; the migration ends in `error` with `No valid host was found` |
| restore | `SOFT_DELETED` until the next request reclaims it, because [Nova's restore](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2844-L2852) has already cleared the deletion time |
| other actions, including a soft delete | the server keeps its state |

The action record's `message` becomes `Error`. A cold migrate has no other
host to go to, so completing it has the same result. Both controls return
`204`, and repeating the same outcome returns `204` again until the server
records another action. They return `409` when the server has no pending action
and `404` for an unknown server.

`DELETE` on `hold-actions` leaves actions already held pending, and new actions
finish at once. A hard reboot or delete requested then still replaces the held
action. `/_sandstack/reset` discards held actions and turns the control off.

Some behavior differs from Nova:

- A held action has no events until it finishes, and only the task state the
  API sets is reported, not the ones the compute service steps through.
- The migration record of a resize or migrate appears when it completes, and a
  confirmed or reverted migration stays `finished` until then.
- Live migration and evacuation always fail at once and are not held. Images
  and backups use [`hold-images`](compute-snapshots.md), and volume,
  interface and share operations are not held.

See [Nova's compute API], [its task states], and [its compute manager].

[Nova's shelved delete]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2543-L2562
[Nova's shelve]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L7221-L7245
[Nova's status map]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L43-L114
[Nova's compute API]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3780-L3810
[its task states]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/task_states.py#L113-L121
[its compute manager]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L11450-L11493

## Errors and identifiers

An unknown server returns `404`. An unknown request ID, including the ID
of a rejected request, returns `404` `Action {request_id} not found` for
show, as the [Nova action show] does.

List and show decode the server ID path segment once; show also decodes
the request ID segment once. Equivalent encoded paths select the same
record, while a double-encoded identifier remains a different literal ID.
The authentication and project ownership checks still apply. These history
reads use live records and leave a pending server detail failure intact.
See [Compute path handling](compute.md).

## Recorded actions

A successful request records one of these actions:

| Request | Action |
| --- | --- |
| `os-stop` | `stop` |
| `os-start` | `start` |
| `reboot`, soft or hard | `reboot` |
| `pause` and `unpause` | `pause` and `unpause` |
| `suspend` and `resume` | `suspend` and `resume` |
| `lock` and `unlock` | `lock` and `unlock` |
| [`migrate`, `os-migrateLive`, `evacuate`](compute-migrations.md#move-a-server) | `migrate`, `live-migration`, `evacuate` |
| [`createBackup`](compute.md#back-up-a-server) | `createBackup` |
| [`forceDelete`](compute.md#force-delete-and-restore) | `delete` |
| [`changePassword`](compute.md#passwords-and-diagnostics) | `changePassword` |
| [`os-resetState`](compute.md#administrator-server-actions) | `resetState` |
| Volume attachment create | `attach_volume` |
| Volume attachment delete | `detach_volume` |
| [Share attach and detach](compute-server-shares.md) | `attach_share` and `detach_share` |
| [`createImage`](compute-snapshots.md) | `createImage` |
| [`rebuild`](compute-servers.md#rebuild-a-server) | `rebuild` |
| [`resize`](compute-resize.md) | `resize` |
| [`confirmResize` and `revertResize`](compute-resize.md#confirm-or-revert) | `confirmResize` and `revertResize` |
| [`shelve` and `unshelve`](compute-shelve.md) | `shelve` and `unshelve` |
| [`rescue` and `unrescue`](compute-rescue.md) | `rescue` and `unrescue` |
| [Interface attachment create](compute-servers.md#attach-and-detach-interfaces) | `attach_interface` |
| [Interface attachment delete](compute-servers.md#attach-and-detach-interfaces) | `detach_interface` |
| [`volume-extended` external event](compute-external-events.md#effects) | `extend_volume` |
| [Migration of an attached volume](volume-administration.md#migration) | `swap_volume` |
| [Retype of an attached volume to another encryption](volume-administration.md#encrypted-volumes) | `swap_volume` |
| [`power-update` external event](compute-external-events.md#effects) with `POWER_ON` or `POWER_OFF` | `start` or `stop` |

Nova checks the lock, server state, and volume state before it records an
action, so a request that returns `400`, `404`, or `409` adds no record.
Interface attachment is the exception: Nova records `attach_interface`
after the lock and state checks but before it looks up the port or
network, so those later rejections keep the record. Its
`compute_attach_interface` event reports `Error` with the refusal in
`details`, and the action's `message` is `Error`. A port that the request
names but that does not exist is read by Nova's API service first, so
that record has no events. See the [Nova interface attach].
Locking a server that the owner already locked returns `202` without a
record. Unlock records every accepted request. Rename, metadata writes, and
[security group changes](compute-servers.md#change-a-servers-security-groups)
do not record actions. The start time comes from the sandbox clock when
the action is accepted. See the [Nova action recording], [Nova power
action recording], [Nova lock recording], [Nova attach recording], and
[Nova detach recording].

[Nova interface attach]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5619-L5657

## Fixture history

Nova records a `create` action when it builds a server. The fixture
server lists one `create` record with the fixture project and user, the
server's creation time, and a request ID generated at startup. That ID
stays the same for the sandbox's lifetime. See the [Nova create
recording].

[Reset the sandbox](reset.md) to remove recorded actions. The `create`
record remains.

## Verification

The SDK test reads the request ID from stop, attach, and lock responses
and finds each record with list and show. It also checks that a `409`
pause and a repeated lock add no record, that an unknown request ID
returns `404`, and that reset restores the `create` record. Raw HTTP
checks the request ID headers, the seven record fields, the start time
layout, and `404` responses against the pinned
Nova source.
Encoded-path regressions use the SDK and raw HTTP for both identifiers,
compare canonical records, and check double encoding, project boundaries,
and detail-failure independence. These checks follow Nova
`1163791aba29c321054c0e08f053d2e0fb6d763b`, verified as the latest upstream
commit when added, and RFC 3986 as linked from the Compute guide. They run
against SandStack; no reference OpenStack deployment was observed for this
flow.

[Nova request ID middleware]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/compute_req_id.py#L32-L36
[oslo.middleware request ID]: https://github.com/openstack/oslo.middleware/blob/8.3.0/oslo_middleware/request_id.py#L61-L77
[oslo.context request ID]: https://github.com/openstack/oslo.context/blob/6.6.0/oslo_context/context.py#L67-L69
[Nova instance action reference]: https://docs.openstack.org/api-ref/compute/#servers-actions-servers-os-instance-actions
[Nova event view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_actions.py#L57-L211
[Nova instance action controller]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/instance_actions.py#L75-L180
[Nova action ordering]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/db/main/api.py#L3896-L3937
[Gophercloud instance action operations]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/instanceactions/request.go#L59-L81
[Nova action fields]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/objects/instance_action.py#L62-L70
[Gophercloud action decoding]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/instanceactions/results.go#L12-L51
[Nova action show]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_actions.py#L150-L163
[Nova action event policy]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/instance_actions.py
[Nova action query schema]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/schemas/instance_actions.py#L21-L55
[Nova action recording]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L476-L478
[Nova power action recording]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L2870-L2899
[Nova lock recording]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L5046-L5098
[Nova attach recording]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/conductor/manager.py#L2383-L2391
[Nova detach recording]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L5313-L5338
[Nova create recording]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/conductor/manager.py#L1811-L1819
