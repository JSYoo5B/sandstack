# Migrations in the Compute sandbox

[Compute sandbox](compute.md)

Read the migration records that SandStack keeps, and the move requests that a
single-host cloud answers. This guide follows Nova at commit `441df858f0e2ac98f571143797c17c40e5bf21a4`.

## Migration records

Each accepted `resize` action adds a record with an integer `id` from
`1`, a UUID, `migration_type` `resize`, and status `finished`, because the
resize completes at once and the server waits in `VERIFY_RESIZE`. A [held
resize](compute-actions.md#hold-server-actions) adds its record only when the
test completes it, so no record shows it in progress. The
source and destination compute and node are `sandstack`, `dest_host` is
the host IP `127.0.0.1`, and `old_instance_type_id` and
`new_instance_type_id` are the internal integer IDs of the old and new
flavors, numbered in creation order from `1` for `m1.tiny`. `user_id` and
`project_id` are the requester's. `confirmResize` sets the status to
`confirmed`, `revertResize` to `reverted`, and deleting a server waiting
for confirmation confirms its migration. Each status change sets
`updated_at`. Deleting the server removes its records, as [resetting
the sandbox](reset.md) does. See the [Nova server destroy], [Nova migration creation],
[Nova destination fields], [Nova finished status], [Nova confirmed
status], [Nova reverted status], and [Nova confirm on delete].

## Move a server

SandStack has one compute host, so no request moves a server; its state
stays as it was. Accepted requests add a migration with status `error` and
record an instance action. A failed `migrate` or `os-migrateLive` also
records a [server fault](compute-faults.md#fault-fields-and-history).

| Action | Migration type and instance action | Result |
| --- | --- | --- |
| `migrate` | `migration`, `migrate` | `202`; a host is read from 2.56 |
| `os-migrateLive` | `live-migration` for both | `400` below 2.34, `202` from 2.34 |
| `evacuate` | `evacuation`, `evacuate` | `200`, with `adminPass` below 2.14 |

`migrate` accepts an `ACTIVE` or `SHUTOFF` server. A host of `sandstack`
returns `400` `Cannot migrate to the host where the server exists.`, another
name `400` `Compute host {host} could not be found.`, and a compute service
that is forced down `409` `Service is unavailable at this time.`. The
scheduler excludes the current host, as Nova does without the same-host cold
migration capability. See the [Nova migrate actions] and [Nova cold migration
failure].

`os-migrateLive` accepts an `ACTIVE` or `PAUSED` server. The conductor
failure is `No valid host was found. ` when the scheduler chooses,
`Unable to migrate instance ({server_id}) to current host (sandstack).` when
the request forces `sandstack` (any host below 2.30, or `force`), and
`Compute service of sandstack is unavailable at this time.` when the service
is forced down. Below 2.34 the request returns that text with `400`. See the
[Nova live migration task].

The conductor first requires power state `1` or `3`. A server without them, for
example one that an administrator reset to `active` after a stop, fails with
`Instance {server_id} in power_state shutdown. Cannot live migrate while the
instance is in this state.`, or with `pending` for power state `0`. Below 2.34
the request returns `409` `Cannot 'os-migrateLive' instance {server_id} while it
is in power_state shutdown`. See the [Nova power state check].

When Cinder does not report an attached volume `in-use`, `os-migrateLive`
returns `500` naming `nova.exception.InvalidVolume`, or
`nova.exception.VolumeNotFound` for a deleted volume, and records nothing. Nova's
handler does not expect that refusal. See the [Nova live migration checks].

A server with an emulated TPM, memory encryption or accelerators is [refused
first](compute-servers.md#servers-with-guest-security-settings) with `400`.

`evacuate` is admin only and needs a forced-down compute service; otherwise it
returns `400` `Compute service of sandstack is still in use.`. Naming
`sandstack` returns `400` and another host `404`. Its migration has no
flavor IDs. No other host can take the server, so the accepted request leaves
it in `ERROR` with a `500` `No valid host was found. ` fault and a failed
`rebuild_server` event. See the [Nova evacuate action] and the
[Nova rebuild task].

Unlike most actions, `evacuate` accepts a server with a task in progress, such
as a held snapshot. The accepted request drops the task, and a held snapshot
image stays `queued`. See the [Nova evacuation API].

From 2.95, Nova stops an evacuated server on the destination. No evacuation
completes with a single compute host, so no microversion stops the server. See the [Nova evacuation target state].

No live migration is ever in progress, so `force_complete` (from 2.22) and
`DELETE /servers/{server_id}/migrations/{migration_id}` (from 2.24) return
`409`. See the [Nova server migration controls].

[Nova server destroy]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1345-L1365
[Nova migrate actions]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/migrate_server.py
[Nova cold migration failure]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conductor/manager.py#L408-L431
[Nova power state check]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/tasks/live_migrate.py#L174-L181
[Nova live migration checks]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5732-L5748
[Nova live migration task]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conductor/tasks/live_migrate.py#L81-L115
[Nova evacuate action]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/evacuate.py
[Nova evacuation API]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5935-L5966
[Nova rebuild task]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conductor/manager.py#L1254-L1450
[Nova evacuation target state]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L4017-L4024
[Nova server migration controls]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_migrations.py#L94-L216

## List migrations

Use `migrations.List` in Gophercloud v2.15.0, which sends
`GET /os-migrations`. Below 2.23 each migration has `created_at`,
`updated_at`, `id`, `instance_uuid`, `status`, the flavor IDs, and the
host fields. 2.23 adds `migration_type`; `links` appear only for
in-progress live migrations, which SandStack does not have. 2.59 adds
`uuid`, and 2.80 adds `user_id` and `project_id`. Timestamps use
`YYYY-MM-DDThh:mm:ss.ffffff`. See the [Nova migration list].

Below 2.59 the list is in creation order and accepts `status`, `host`
(source or destination compute), `source_compute` (ignored with `host`),
`migration_type`, and `instance_uuid` as exact matches, using the last
value of a repeated parameter. Nova drops every other parameter before it
reads the query, including `user_id`, `project_id`, `changes-since`, and
`changes-before`; see [Nova dropped query parameters]. From 2.59 the list
is newest first by `created_at` and `id`, and accepts `limit`, capped at `1000`, `marker`, a migration UUID, and
`changes-since`; 2.66 adds `changes-before`, and 2.80 adds `user_id` and
`project_id`. Both time filters compare `updated_at`, and
`changes-since` later than `changes-before` returns `400` `The value of
changes-since must be less than or equal to changes-before.`. `limit=0`
returns an empty list, an empty `marker` is ignored, an unknown marker returns `400` `Marker {marker}
could not be found.`, and a full page adds `migrations_links` with a
`next` link. From 2.59 query parameters are validated against Nova's
schema, so a non-digit `limit`, a time that is not a date-time, a
repeated single-value parameter, or an unknown parameter returns `400`.
See the [Nova migration query schemas], [Nova migration filters], and
[Nova collection links].

`os_compute_api:os-migrations:index` defaults to `project_manager_or_admin`.
Unless `project_id` names the token's project, which is possible from 2.80,
`os_compute_api:os-migrations:index:all_projects`, which defaults to
`context_is_admin`, is also required. Without
`os_compute_api:os-migrations:index:host`, also `context_is_admin`, the
host fields are `null`. See the [Nova migration policies].

## Server migrations

From 2.23, `GET /servers/{server_id}/migrations` lists the server's
in-progress live migrations, which are always empty, and
`GET /servers/{server_id}/migrations/{migration_id}` returns `404`:
`Migration {id} for server {server_id} is not live-migration.` for a
resize or failed cold migration record of the server, `Live migration {id}
for server {server_id} is not in progress.` for a failed live migration, and
`In-progress live migration {id} is not found for server {server_id}.`
otherwise. A missing server returns `404`
before the policy check. The list requires
`os_compute_api:servers:migrations:index`, `project_manager_or_admin`, and
the show route `os_compute_api:servers:migrations:show`,
`context_is_admin`. Below 2.23 both routes return `404` `The resource
could not be found.`. See the [Nova server migrations] and [Nova server
migration policies].

## Omissions

- SandStack keeps no hidden migrations, so `hidden=0` changes nothing and
  `hidden=1` returns an empty list. Any other value returns `400` `The
  migration list supports only 0 and 1 as the hidden filter.`; Nova compares
  the text with a [boolean column][Nova hidden migrations], and databases
  read other text differently.
- No second compute host exists, so no migration succeeds and none is ever
  in progress.

[Nova migration creation]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conductor/tasks/migrate.py#L158-L166
[Nova destination fields]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/resource_tracker.py#L443-L446
[Nova finished status]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L6650
[Nova confirmed status]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/resource_tracker.py#L656
[Nova reverted status]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L5628
[Nova confirm on delete]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2658-L2700
[Nova migration list]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/migrations.py#L40-L250
[Nova migration query schemas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/migrations.py#L20-L58
[Nova migration filters]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L3363-L3434
[Nova dropped query parameters]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/__init__.py#L351-L376
[Nova collection links]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L415-L445
[Nova migration policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/migrations.py
[Nova server migrations]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_migrations.py#L120-L191
[Nova server migration policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/servers_migrations.py
[Nova hidden migrations]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L3404-L3406
