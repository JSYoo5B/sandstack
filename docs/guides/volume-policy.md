# Block Storage policy

[Block Storage sandbox](volume.md)

SandStack authorizes every implemented Block Storage route with Cinder's
default policy rules. The roles come from the project-scoped Keystone token
the request carries, so a user's [role assignments](identity-role-assignments.md)
decide what it can do. The primary [Identity fixture](identity.md) user holds
`member` and `reader` and passes every project rule below.

## Rules

Cinder's project rules check roles, and the admin role passes them for any
project:

| Rule | Check |
| --- | --- |
| `xena_system_admin_or_project_reader` | `(role:admin) or (role:reader and project_id:%(project_id)s)` |
| `xena_system_admin_or_project_member` | `(role:admin) or (role:member and project_id:%(project_id)s)` |
| `admin_api` | `is_admin:True or (role:admin and is_admin_project:True)` |
| `context_is_admin` | `role:admin` |

Read rules such as `volume:get`, `volume:get_all`, `volume:get_snapshot`,
`backup:get`, and `volume:get_transfer` use the reader rule. Create,
update, delete, and action rules use the member rule. Role names match
case-insensitively. `is_admin` is the result of `context_is_admin`.
SandStack tokens carry no `is_admin_project`, and Cinder then treats every
project as the admin project. The rules declare no scope types, so an
administrator's [domain- or system-scoped token](#domain--and-system-scoped-tokens)
passes them too. See the [Cinder base rules], the
[Cinder admin context check], and the [Cinder policy files].

The defaults are enforced as Cinder registers them with
`enforce_new_defaults` on, the [oslo.policy default], so the deprecated
`admin_or_owner` checks do not apply. A token with only `member` and no
`reader` can write but not read, and a token with no default role is
refused every rule.

## Refusals

A refused rule returns `403` with the rule name:

```json
{"forbidden": {"code": 403, "message": "Policy doesn't allow volume:create to be performed."}}
```

See [Cinder `PolicyNotAuthorized`].

A refused `volume:get` returns `404` `Volume <id> could not be found.`
instead, except for `revert` and a create that names `source_volid`,
which return the `403`. See the [Cinder volume lookup].

[Cinder volume lookup]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L598-L609

## Order of checks

Request validation runs first. Authentication, version negotiation, the
URL project check, and body or query validation keep their usual order
and status codes.

- Lists check their rule after query validation and before the marker
  lookup. Message lists, volume type lists, and extra spec routes check
  first, as Cinder does.
- Routes for one volume, snapshot, or backup look the resource up first,
  so a missing or foreign resource returns `404`. They then check the read
  rule and then the action rule. A reader updating a volume receives the
  `volume:update` refusal.
- Volume create looks up the volume type, source snapshot, source volume,
  group, image, and backup before `volume:create`, or
  `volume:create_from_image` when an image is named. From 3.46, a Compute
  snapshot image names its boot snapshot instead, and `volume:create`
  applies. A `backup_id` adds `backup:get`. Source state and
  size checks follow the rule.
- Revert checks `volume:revert_to_snapshot` after the latest-snapshot and
  size checks and before the state checks.
- Re-imaging checks `volume:reimage` or `volume:reimage_reserved` after the
  image lookup and boot snapshot checks and before the state checks.
- Metadata item deletion checks the read rules, returns `404` for an
  unknown key, and then checks `volume:delete_volume_metadata` or
  `volume:delete_snapshot_metadata`.
- Transfer show and accept check their rule before the transfer lookup.
  Transfer delete looks up the transfer first.

See [Cinder request context authorization] and the controllers linked from
each route guide.

## Routes

| Route | Rules |
| --- | --- |
| `GET /volumes`, `/volumes/detail`, `/volumes/summary` | `volume:get_all` |
| `POST /volumes` | `volume:create` or `volume:create_from_image`; `backup:get` with `backup_id` |
| `GET /volumes/{id}` | `volume:get`; `volume_extension:volume_image_metadata:show` adds `volume_image_metadata`, also to `/volumes/detail` |
| `PUT /volumes/{id}` | `volume:get`, `volume:update` |
| `DELETE /volumes/{id}` | `volume:get`, `volume:delete`; with `force`, `volume:get`, `volume:force_delete`, `volume:delete` |
| `os-reset_status` on a volume | `volume_extension:volume_admin_actions:reset_status` |
| `os-force_delete` on a volume | `volume:get`, `volume_extension:volume_admin_actions:force_delete`, `volume:delete` |
| `os-unmanage` | `volume:get`, `volume_extension:volume_unmanage`, `volume:delete` |
| `os-migrate_volume` | `volume:get`, `volume_extension:volume_admin_actions:migrate_volume` |
| `os-migrate_volume_completion` | `volume:get`, `volume_extension:volume_admin_actions:migrate_volume_completion`; moving an attachment, `volume_extension:volume_actions:detach`, `:attach` |
| Snapshot `os-update_snapshot_status` | `snapshot_extension:snapshot_actions:update_snapshot_status` |
| Snapshot `os-unmanage` | `volume:get_snapshot`, `snapshot_extension:snapshot_unmanage`, `volume:delete_snapshot` |
| `os-extend_volume_completion` | `volume:get`, `volume_extension:volume_admin_actions:extend_volume_completion` |
| `os-force_detach` | `volume:get`, `volume_extension:volume_admin_actions:force_detach`, `volume_extension:volume_actions:terminate_connection`, `:unreserve`, `:detach` |
| `os-extend` | `volume:get`, `volume:extend`; from 3.42 on an `in-use` volume, `volume:extend_attached_volume` |
| `os-set_bootable` | `volume:get`, `volume:update` |
| `os-update_readonly_flag` | `volume:get`, `volume:update_readonly_flag` |
| `os-retype` | `volume:get`, `volume:retype` |
| `revert` | `volume:get`, `volume:revert_to_snapshot` |
| `os-reimage` from 3.68 | `volume:get`; `volume:reimage`, or `volume:reimage_reserved` for a `reserved` volume |
| `os-volume_upload_image` | `volume:get`, `volume_extension:volume_actions:upload_image`; public images also `volume_extension:volume_actions:upload_public` |
| `os-show_image_metadata` | `volume:get`, `volume:get_volume_metadata` |
| `os-set_image_metadata` | `volume_extension:volume_image_metadata:set`, `volume:get`, `volume:update_volume_metadata` |
| `os-unset_image_metadata` | `volume_extension:volume_image_metadata:remove`, `volume:get`, `volume:get_volume_metadata`, `volume:delete_volume_metadata` |
| `os-reserve`, `os-unreserve`, `os-begin_detaching`, `os-roll_detaching`, `os-attach`, `os-detach` | `volume:get`, `volume_extension:volume_actions:<action>` |
| `os-initialize_connection` | `volume:get`, `volume_extension:volume_actions:initialize_connection` |
| `os-terminate_connection` | `volume:get`, `volume_extension:volume_actions:terminate_connection`, `:unreserve` |
| `GET` volume metadata and items | `volume:get`, `volume:get_volume_metadata` |
| `POST /volumes/{id}/metadata` | `volume:get`, `volume:create_volume_metadata` |
| `PUT` volume metadata and items | `volume:get`, `volume:update_volume_metadata` |
| `GET /snapshots`, `/snapshots/detail` | `volume:get_all_snapshots` |
| `POST /snapshots` | `volume:get`, `volume:create_snapshot` |
| `GET`, `PUT`, `DELETE /snapshots/{id}` | `volume:get_snapshot`, then `volume:update_snapshot` or `volume:delete_snapshot` |
| `POST /snapshots/{id}/action` | `os-reset_status`: `volume_extension:snapshot_admin_actions:reset_status`; `os-force_delete`: `volume:get_snapshot`, `volume_extension:snapshot_admin_actions:force_delete`, `volume:delete_snapshot` |
| Snapshot metadata | `volume:get_snapshot`, then `volume:get_snapshot_metadata`, `volume:update_snapshot_metadata`, or `volume:delete_snapshot_metadata` |
| `GET /backups`, `/backups/detail` | `backup:get_all` |
| `POST /backups` | `volume:get`, `backup:create` |
| `GET`, `PUT`, `DELETE /backups/{id}`, `POST /backups/{id}/restore` | `backup:get`, then `backup:update`, `backup:delete`, or `backup:restore` |
| `POST /backups/{id}/action` | `backup:get`, then `volume_extension:backup_admin_actions:reset_status`, or `volume_extension:backup_admin_actions:force_delete` and `backup:delete` |
| `GET /os-volume-transfer`, `/os-volume-transfer/detail` | `volume:get_all_transfers` |
| `POST /os-volume-transfer` | `volume:create_transfer` |
| `GET /os-volume-transfer/{id}` | `volume:get_transfer` |
| `DELETE /os-volume-transfer/{id}` | `volume:delete_transfer` |
| `POST /os-volume-transfer/{id}/accept` | `volume:accept_transfer` |
| `POST /attachments` | `volume:attachment_create` |
| `PUT`, `DELETE /attachments/{id}`, `os-complete` | `volume:attachment_update`, `volume:attachment_delete`, `volume:attachment_complete` |
| `GET /messages` | `message:get_all` |
| `GET /groups`, `/groups/detail`; `POST /groups` | `group:get_all`; `group:create` |
| `GET /group_snapshots`, `/group_snapshots/detail` | `group:get_all_group_snapshots` |
| `GET /types`; `GET /types/{id}` | `volume_extension:type_get_all`; `volume_extension:type_get` |
| `GET /types/{id}/extra_specs`; `GET /types/{id}/extra_specs/{key}` | `volume_extension:types_extra_specs:index`; `volume_extension:types_extra_specs:show` |
| `POST /types`; `PUT /types/{id}`; `DELETE /types/{id}` | `volume_extension:type_create`; `volume_extension:type_update`; `volume_extension:type_delete` |
| `POST /types/{id}/extra_specs`; `PUT`, `DELETE /types/{id}/extra_specs/{key}` | `volume_extension:types_extra_specs:create`; `:update`; `:delete` |
| `GET /qos-specs`; `GET /qos-specs/{id}` | `volume_extension:qos_specs_manage:get_all`; `:get` |
| `POST /qos-specs`; `PUT /qos-specs/{id}` | `volume_extension:qos_specs_manage:create`; `:update` |
| `DELETE /qos-specs/{id}`; `PUT /qos-specs/{id}/delete_keys` | `volume_extension:qos_specs_manage:delete` |
| `GET /qos-specs/{id}/associations` | `volume_extension:qos_specs_manage:get_all` |
| `GET /qos-specs/{id}/associate`; `/disassociate`; `/disassociate_all` | `volume_extension:qos_specs_manage:update` |
| `GET /types/{id}/os-volume-type-access` | `volume_extension:volume_type_access:get_all_for_type` |
| `addProjectAccess`, `removeProjectAccess` | `volume_extension:volume_type_access:addProjectAccess`, `:removeProjectAccess` |
| `GET /os-quota-sets/{project_id}`, `/defaults` | `volume_extension:quotas:show` for the quota project |
| `PUT`, `DELETE /os-quota-sets/{project_id}` | `volume_extension:quotas:update`, `volume_extension:quotas:delete` |
| `PUT`, `GET`, `DELETE /default-types/{project_id}`; `GET /default-types` | `volume_extension:default_set_or_update`, `volume_extension:default_get`, `volume_extension:default_unset`; `volume_extension:default_get_all`, refused with `You are not authorized to perform this operation.` |

Responses also check rules without refusing: `volume_extension:access_types_extra_specs`
and `volume_extension:types_extra_specs:read_sensitive` decide which extra
specs a type response shows, `volume_extension:volume_type_access` adds
`os-volume-type-access:is_public`, `volume_extension:access_types_qos_specs_id`
adds `qos_specs_id`, and `backup:backup_project_attribute` adds the backup
project from 3.18. `volume_extension:volume_tenant_attribute`,
`:volume_host_attribute`, and `:volume_mig_status_attribute` add those volume
attributes, and `volume_extension:extended_snapshot_attributes` adds
`os-extended-snapshot-attributes:project_id` and `:progress` to a snapshot show
or detailed list, as in the [snapshot attribute extension]. `all_tenants` is honored when `context_is_admin` passes.

`limits_extension:used_limits`, a reader rule, adds the `total*Used` keys to
[limits](volume-limits.md#absolute-limits).

Availability zones, limits, resource filters, group types, version
discovery, and attachment reads have no hard policy check in Cinder.
Group, group snapshot, and message reads by ID return `404` before any rule
for an ID that names none.

[snapshot attribute extension]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/extended_snapshot_attributes.py

## Administrators

A token with the `admin` role passes the project rules for any project. It
uses its own project in the URL, as every Block Storage request does:

- Show, update, delete, and metadata routes for a volume, snapshot, or
  backup find the resource in any project. Updates keep the resource in
  its project.
- Quota set and default reads accept any project ID.
- A public image upload passes `upload_public`.

Volume, snapshot, and backup lists, their markers, and the volume summary
cover the token's project unless the admin sets
[`all_tenants`](volume-administration.md#lists-across-projects). The
other routes that name a resource by ID, including actions, creates that name
a source, backup restore, attachments, and transfers, look it up in the
token's project for a member, so another project's resource returns `404`, and
in every project for an admin. An admin token [manages volume types](volume-administration.md) and
[changes quota sets](volume-limits.md#change-a-quota-set), and sees
private volume types.
Group type changes are [admin-only](volume-groups.md#group-types-311). The
[admin-only operator APIs](volume-admin-refusals.md) refuse other tokens
and answer an admin token from SandStack's own state. Volume show and the detailed list add
`os-vol-host-attr:host` and `os-vol-mig-status-attr:*` for an admin
token, as described in [lists across
projects](volume-administration.md#lists-across-projects).
See the [Cinder admin project filter].

## Domain- and system-scoped tokens

Cinder accepts tokens scoped to a domain or to the system and gives them no
project. SandStack serves them as follows:

- A URL with a project ID returns `400`, because the URL project does not
  match the token. Use the [paths without a project
  ID](volume-microversion-changes.md#paths-without-a-project-id).
- A token with `admin` reads, changes, and deletes the resources of every
  project by ID. Its lists are empty unless it sets `all_tenants`.
- Availability zones, extensions, and resource filters have neither a rule
  nor a project lookup, so every such token reads them.
- Every other request without `admin` returns `403` with
  `A project-scoped token is required.` Cinder also returns `403`, with
  either the rule refusal or `Not authorized.` from its database layer.
- Routes that store a record for the token's project return the same `403`
  even with `admin`: volume, snapshot, backup, group, and group snapshot
  creation, managing, backup import and restore, and transfer acceptance.
  Cinder would store a record without a project. Image upload and re-imaging
  are also refused, because Glance accepts only project-scoped tokens.

An [unscoped token](identity-unscoped.md#resource-api-scope) has no role, so
it is served as such a token without `admin`. See the [Cinder URL project check] and the
[Cinder database context check].

[Cinder URL project check]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L897-L901
[Cinder database context check]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L213-L230
[Cinder base rules]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/base.py#L150-L174
[Cinder admin context check]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policy.py#L196-L204
[Cinder policy files]: https://github.com/openstack/cinder/tree/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies
[oslo.policy default]: https://github.com/openstack/oslo.policy/blob/1ba12b667f931073317b6cc5f1b62ef7e6c7af3e/oslo_policy/opts.py#L28-L43
[Cinder `PolicyNotAuthorized`]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/exception.py#L164-L165
[Cinder request context authorization]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/context.py#L208-L255
[Cinder admin project filter]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L159-L167
