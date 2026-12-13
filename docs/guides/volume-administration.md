# Administer the Block Storage sandbox

[Block Storage sandbox](volume.md)

An admin token manages volume types, their extra specs and project
access, and lists the volumes, snapshots, and backups of every project.
[Quota set changes](volume-limits.md#change-a-quota-set) are described
with the limits. Issue an admin token with `POST
/_sandstack/identity/admin-token` and use its own project in the Block
Storage URL. A project member receives the policy refusal described in
[Block Storage policy](volume-policy.md). [Reset the sandbox](reset.md) to
remove every type, extra spec, and access grant created at runtime.

## Volume types

`POST /types` takes a `volume_type` object with `name`, and optionally
`description`, `extra_specs`, and `os-volume-type-access:is_public`. The
schema runs first, then `volume_extension:type_create`. A name already in
use returns `409` `conflictingRequest` `Volume Type <name> already
exists.` The response is `200` with `id`, `name`, `is_public`,
`description`, every extra spec, and `os-volume-type-access:is_public`. A
new type is listed before the fixture types. In Gophercloud v2.15.0, use
`volumetypes.Create`; its `IsPublic` field sets the access attribute.
See the [Cinder type manage controller] and the [Cinder type view].

`PUT /types/{id}` takes `name`, `description`, and `is_public`. After
`volume_extension:type_update`, a name of only whitespace returns `400`
`Volume type name can not be empty.`, and a body with none of the three
returns `400` `Specify volume type name, description, is_public or a
combination thereof.` An unknown ID returns `404` `Volume type <id> could
not be found.`, and a name in use returns the `409` above. A `null`
description leaves the description unchanged. The response has the same
fields as create, without the access attribute.

`DELETE /types/{id}` needs `volume_extension:type_delete`. It returns
`202` with an empty `text/html` body. `standard` is the default type and
returns `400` `The volume type <id> is a default volume type and cannot be
deleted.` A type used by a volume in any project returns `400` `Target
volume type is still in use.` A volume created without a type uses
`standard`. See the [Cinder type deletion].

### Extra specs

| Route | Rule | Result |
|---|---|---|
| `POST /types/{id}/extra_specs` | `volume_extension:types_extra_specs:create` | `200` echoing the request body |
| `PUT /types/{id}/extra_specs/{key}` | `volume_extension:types_extra_specs:update` | `200` echoing the request body |
| `DELETE /types/{id}/extra_specs/{key}` | `volume_extension:types_extra_specs:delete` | `202` with an empty JSON body |

Create takes `{"extra_specs": {...}}`, and update takes an object with
exactly one key. Keys match `^[a-zA-Z0-9-_:.]{1,255}$`, and values are
strings of up to 255 characters or `null`. Create and update check the
policy, then refuse a type used by any volume with `400` `Volume Type is
currently in use.`, and then look the type up. Update returns `400`
`Request body and URI mismatch` when the body does not contain the URL
key. Create returns `400` `cacheable cannot be set with multiattach.` when
`cacheable` and `multiattach` would both be `<is> True`, counting the
stored specs. Delete looks the type up first, then checks the rule and
the usage, and returns `404` `Volume Type <id> has no extra specs with key
<key>.` for an unknown key. `image_service:store_id` values are not
checked against Glance stores. See the [Cinder extra specs controller].

An admin token reads every extra spec. A member reads only
`RESKEY:availability_zones`, `multiattach`, and `replication_enabled`.

### Private types and project access

A type created with `os-volume-type-access:is_public` set to `false`, or
updated with `is_public: false`, is private. A project sees a private
type only after an admin grants it access. Otherwise show, extra spec
reads, and volume create return the not found fault for that type.

| Route | Rule |
|---|---|
| `GET /types/{id}/os-volume-type-access` | `volume_extension:volume_type_access:get_all_for_type` |
| `POST /types/{id}/action` with `addProjectAccess` | `volume_extension:volume_type_access:addProjectAccess` |
| `POST /types/{id}/action` with `removeProjectAccess` | `volume_extension:volume_type_access:removeProjectAccess` |

The list returns `200` with `volume_type_access`, one
`{"volume_type_id", "project_id"}` object per grant in the order granted.
For a public type it returns `404` `Access list not available for public
volume types.` Each action takes `{"<action>": {"project": "<id>"}}` and
returns `202` with an empty `text/html` body. On a public type it returns
`400` `Invalid volume type: Type access modification is not applicable to
public volume type.` A repeated grant returns `409` `Volume type access for
<type> / <project> combination already exists.`, and removing a missing
grant returns `404` `Volume type access not found for <type> / <project>
combination.` Use `volumetypes.AddAccess`, `volumetypes.RemoveAccess`, and
`volumetypes.ListAccesses`. See the [Cinder type access controller].

### List filters

A member's `GET /types` lists the public types and the private types its
project can access, and ignores every filter. An admin's list applies:

- `is_public`: missing means public types only. A boolean word selects
  public or private types, `none` selects both, and any other value
  returns `400` `Invalid is_public filter [<value>]`.
- `name` and `description`: exact matches.
- `extra_specs`: a Python dictionary literal of string keys and values
  that must all match.
- Any other key matches no type.

List responses add `os-volume-type-access:is_public` when
`volume_extension:volume_type_access` passes, which it does for a project
member and an admin. See the
[Cinder type list controller].

## Lists across projects

With an admin token, `all_tenants` on the volume, snapshot, and backup
lists and details selects every project:

| List | `all_tenants` values |
|---|---|
| Volumes | Boolean words; any other value returns `400` `Value '<value>' for 'all_tenants' is not a boolean.` |
| Snapshots | True words select every project; any other value lists the token's project |
| Backups | Boolean words; any other value returns `400` `all_tenants must be a boolean, got '<value>'.` |

The marker may then name a resource of any project. An admin's filters
skip the per-resource allowlist: `project_id` selects one project, and a
key that SandStack does not model, such as `host`, matches nothing. Below
API 3.31, filters introduced by later microversions are still dropped.
From 3.31, a non-ASCII key returns `400` `Filter keys can only contain
ASCII characters.` A member's `all_tenants` is ignored, as described in
[microversioned list filters](volume-list-filters.md).

Volume details carry `os-vol-tenant-attr:tenant_id` for every token. From
API 3.18, backup show and detail add `os-backup-project-attr:project_id`
for an admin, under `backup:backup_project_attribute`. SandStack does not
model hosts or migrations, so `os-vol-host-attr:host` and
`os-vol-mig-status-attr:*` are absent. The volume summary ignores
`all_tenants`. See the [Cinder volume list controller], [Cinder snapshot
list controller], [Cinder backup list controller], [Cinder backup view],
and [Cinder filter check].

## Verification

Application tests cover type creation, renames that move quota keys,
private visibility, access grants, deletion refusals, extra spec changes,
reset, and lists across projects. Gophercloud tests run
`volumetypes.Create`, `Update`, `Delete`, `CreateExtraSpecs`,
`UpdateExtraSpec`, `DeleteExtraSpec`, `AddAccess`, `RemoveAccess`, and
`ListAccesses`, and list volumes with `AllTenants` using an admin token.
HTTP tests compare exact bodies for each fault above and the member
refusals.

[Cinder type manage controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/types_manage.py#L54-L181
[Cinder type view]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/views/types.py#L21-L34
[Cinder type deletion]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_types.py#L110-L148
[Cinder extra specs controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/types_extra_specs.py#L36-L181
[Cinder type access controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_type_access.py#L38-L122
[Cinder type list controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/types.py#L41-L127
[Cinder volume list controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L154-L221
[Cinder snapshot list controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/snapshots.py#L122-L181
[Cinder backup list controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/backups.py#L101-L140
[Cinder backup view]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/backups.py#L24-L40
[Cinder filter check]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L455-L500
