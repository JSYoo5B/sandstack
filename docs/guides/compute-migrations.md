# Migrations in the Compute sandbox

[Compute sandbox](compute.md)

Read the migration records that SandStack keeps for resized servers. This
guide follows Nova at commit `441df858f0e2ac98f571143797c17c40e5bf21a4`.

## Migration records

Each accepted `resize` action adds a record with an integer `id` from
`1`, a UUID, `migration_type` `resize`, and status `finished`, because the
resize completes at once and the server waits in `VERIFY_RESIZE`. The
source and destination compute and node are `sandstack`, `dest_host` is
the host IP `127.0.0.1`, and `old_instance_type_id` and
`new_instance_type_id` are the internal integer IDs of the old and new
flavors, numbered in creation order from `1` for `m1.tiny`. `user_id` and
`project_id` are the requester's. `confirmResize` sets the status to
`confirmed`, `revertResize` to `reverted`, and deleting a server waiting
for confirmation confirms its migration. Each status change sets
`updated_at`. Records stay after the server is deleted, and [resetting
the sandbox](reset.md) removes them. See the [Nova migration creation],
[Nova destination fields], [Nova finished status], [Nova confirmed
status], [Nova reverted status], and [Nova confirm on delete].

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
`node`, `migration_type`, `instance_uuid`, `uuid`, `user_id`, and
`project_id` as exact matches, using the last value of a repeated
parameter. Other parameters, `changes-since`, and `changes-before` are
ignored. From 2.59 the list is newest first by `created_at` and `id`, and
accepts `limit`, capped at `1000`, `marker`, a migration UUID, and
`changes-since`; 2.66 adds `changes-before`, and 2.80 adds `user_id` and
`project_id`. `node` and `uuid` are then refused with the other unknown
parameters. Both time filters compare `updated_at`, and
`changes-since` later than `changes-before` returns `400` `The value of
changes-since must be less than or equal to changes-before.`. `limit=0`
returns an empty list, an unknown marker returns `400` `Marker {marker}
could not be found.`, and a full page adds `migrations_links` with a
`next` link. From 2.59 query parameters are validated against Nova's
schema, so a non-digit `limit`, a time that is not a date-time, a
repeated single-value parameter, or an unknown parameter returns `400`.
See the [Nova migration query schemas], [Nova migration filters], and
[Nova collection links].

`os_compute_api:os-migrations:index` defaults to `project_manager_or_admin`.
Unless `project_id` names the token's project,
`os_compute_api:os-migrations:index:all_projects`, which defaults to
`context_is_admin`, is also required. Without
`os_compute_api:os-migrations:index:host`, also `context_is_admin`, the
host fields are `null`. See the [Nova migration policies].

## Server migrations

From 2.23, `GET /servers/{server_id}/migrations` lists the server's
in-progress live migrations, which are always empty, and
`GET /servers/{server_id}/migrations/{migration_id}` returns `404`:
`Migration {id} for server {server_id} is not live-migration.` for a
resize record of the server, and `In-progress live migration {id} is not
found for server {server_id}.` otherwise. A missing server returns `404`
before the policy check. The list requires
`os_compute_api:servers:migrations:index`, `project_manager_or_admin`, and
the show route `os_compute_api:servers:migrations:show`,
`context_is_admin`. Below 2.23 both routes return `404` `The resource
could not be found.`. See the [Nova server migrations] and [Nova server
migration policies].

## Omissions

- The `hidden` filter returns `400` `The migration list does not support
  the hidden filter.`; Nova compares its string value with a boolean
  column, and SandStack keeps no hidden migrations.
- Cold migration, live migration, evacuation, and the server migration
  abort and force-complete actions are not served, so every record is a
  resize.

[Nova migration creation]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conductor/tasks/migrate.py#L158-L166
[Nova destination fields]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/resource_tracker.py#L443-L446
[Nova finished status]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L6650
[Nova confirmed status]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/resource_tracker.py#L656
[Nova reverted status]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L5628
[Nova confirm on delete]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2658-L2700
[Nova migration list]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/migrations.py#L40-L250
[Nova migration query schemas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/migrations.py#L20-L58
[Nova migration filters]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L3363-L3434
[Nova collection links]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L415-L445
[Nova migration policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/migrations.py
[Nova server migrations]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_migrations.py#L120-L191
[Nova server migration policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/servers_migrations.py
