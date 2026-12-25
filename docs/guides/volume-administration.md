# Administer the Block Storage sandbox

[Block Storage sandbox](volume.md)

An admin token manages volume types, their extra specs and project
access, resets and force-deletes volumes, snapshots, and backups, and
lists and summarizes the resources of every project.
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

Volume create applies access to the type the volume would get: the named
type, or the source volume or snapshot type, the image's
`cinder_img_volume_type`, the project default type, or the configured default.
A member without access receives `404` `Volume type <id> could not be found.`,
also when the request names the type by name. Naming it by ID fails before the
sources are checked. An image property that names no type returns `404`.
Retype looks the new type up without the access check, and then refuses a member
without access while building its quota keys, as described in
[limits](volume-limits.md#other-reservations). See the [Cinder create type
lookup] and [Cinder retype].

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
- `id`, `name`, `description`, and `qos_specs_id`: exact matches.
- `extra_specs`: a Python dictionary literal of string keys and values
  that must all match. An empty or unreadable dictionary returns `500`.
- Any other key matches no type.

List responses add `os-volume-type-access:is_public` when
`volume_extension:volume_type_access` passes, which it does for a project
member and an admin. See the
[Cinder type list controller].

## QoS specs

Every `/qos-specs` route requires an admin. The rules are
`volume_extension:qos_specs_manage:get_all`, `:get`, `:create`,
`:update`, and `:delete`. Request schemas run before the rule. SandStack
stores QoS specs and their volume type associations without applying them
to volumes. See the [Cinder QoS
specs controller], [Cinder QoS specs schemas], and [Cinder QoS specs
API].

`POST /qos-specs` takes a `qos_specs` object with `name` and any other
keys. The name is stripped. Every other key becomes a spec, except
`consumer`. `consumer` must be `back-end`, `front-end`, or `both`, and
defaults to `back-end` when it is missing or `null`. Any other consumer
value, including an empty string, returns `400` `Invalid qos specs: Valid
consumer of QoS specs are: QoSConsumerValues(...)`, with the field
representation Cinder prints. A spec value must be a string or `null`. It
may have up to 255 characters, and its key must have 1 to 255. An empty
name returns `400` `An invalid 'name' value was provided. The 'name' can not
be None.`, as Cinder's [name check][QoS name check] does. Otherwise
the request returns `400`, for example with `Invalid input received:
Value for key "<key>" is not a string or unicode`. A name in use returns
`409` `QoS Specs <name> already exists.` The response is `200`:

```json
{
  "qos_specs": {"id": "<id>", "name": "gold", "consumer": "front-end", "specs": {"total_iops_sec": "500"}},
  "links": [{"href": "<self>", "rel": "self"}, {"href": "<bookmark>", "rel": "bookmark"}]
}
```

`GET /qos-specs/{id}` returns the same body. An unknown ID returns `404`
`No such QoS spec <id>.` `PUT /qos-specs/{id}` takes `qos_specs` with
extra-spec-style keys and string or `null` values. It sets each key and
updates `consumer`, then returns `200` with the request body.
`PUT /qos-specs/{id}/delete_keys` takes `{"keys": [...]}` of unique
non-empty strings and returns `202` with an empty body. It removes keys
in order and stops at the first missing key with `404` `QoS spec <id>
has no spec with key <key>.`, keeping the earlier removals.
`DELETE /qos-specs/{id}` returns `202` with an empty body. A `force` that
is not a boolean word returns `400` `Value '<force>' for 'force' is not a
boolean.` A spec that still has associated volume types returns `400`
`Qos specs still in use.` unless `force` is true, which removes the
associations first.

`GET /qos-specs/{id}/associations` uses the `get_all` rule and returns
`{"qos_associations": [{"association_type": "volume_type", "name": "<type
name>", "id": "<type id>"}]}`. `GET /qos-specs/{id}/associate`,
`/disassociate`, and `/disassociate_all` use the `update` rule and return
`202` with an empty body. `associate` and `disassociate` take a
`vol_type_id` query parameter, and a missing or empty one returns `400`
`Volume Type id must not be None.` before the spec is read. An unknown spec
returns `404` `No such QoS spec <id>.`, then an unknown type returns `404`
`Volume type <id> could not be found.` A type holds one spec. Associating
it again with the same spec succeeds, and with another spec returns `400`
`Invalid volume type: Type <type> is already associated with another qos
specs: <spec>.` `disassociate` changes nothing when the type has a
different spec. A type's `qos_specs_id` shows its associated spec, or
`null`, to callers allowed `volume_extension:access_types_qos_specs_id`.

`GET /qos-specs` lists newest first with `limit`, `offset`, and `marker`,
and adds `qos_specs_links` when the page is full. An unknown marker
returns `404`. Cinder filters on its storage columns rather than on the
view, so only `id`, `value` (the name), and `key=QoS_Specs_Name` match
anything. Any other filter, including `name` and `consumer`, returns an
empty list. `sort`, `sort_key`, and `sort_dir` order the list by those
columns, descending unless a direction is given; `value` orders by name
([Cinder sort defaults](https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L2995-L2999)).
Gophercloud v2.15.0 covers these routes in
the `qos` package, including `Associate`, `Disassociate`, `DisassociateAll`,
and `ListAssociations`.

## Volume type encryption

`/types/{type_id}/encryption` reads and creates the single encryption entry
of a volume type, and `/types/{type_id}/encryption/{key}` reads one column,
updates or deletes it. Every route requires an admin by default, under
`volume_extension:volume_type_encryption:create`, `:get`, `:update` and
`:delete`. See the [Cinder encryption controller], [Cinder encryption
schema], and [Cinder encryption storage].

`POST` takes an `encryption` object with `provider` and `control_location`
(`front-end` or `back-end`) and optional `cipher` and `key_size`, and echoes
it with `volume_type_id` and `encryption_id` added. `key_size` is bounded to 0
through 2147483647 whether sent as a number or a string. Other fields are
echoed and not stored. A second create returns `400`. `GET` on the collection
returns the entry without an envelope, or `{}` when the type has none; `GET`
on a key returns that column or `404`. `PUT` changes the named fields, echoes
the request, and returns `500` for a name that is not a column. `DELETE`
returns `202`. The last path segment of `PUT` and `DELETE` is not checked.

Create, update and delete return `400` while any volume uses the type.
Deleting a type removes its encryption.

### Encrypted volumes

A volume created while its type has encryption reports `encrypted: true` in
show, detailed list and connection info, with every source: blank, image,
snapshot, clone, and backup, including a restore into a new volume. Volume
does not use the [Key Manager API](key-manager.md). The key ID is the all-zero UUID that Cinder's
[ConfKeyManager] yields, so `encryption_key_id` never appears in volume
details. No data is encrypted.

Naming a type whose encryption differs from the source volume or snapshot
returns `400`, as does an encrypted type with `multiattach` `<is> True`.

`GET /volumes/{volume_id}/encryption` returns `encryption_key_id`, `null` for
an unencrypted volume, plus `control_location`, `cipher`, `key_size` and
`provider` when the type has encryption, under
`volume_extension:volume_encryption_metadata`. Appending a name returns the
bare value as `text/html`, an empty body for `null`, and `500` for `key_size`
or an unknown name, as Cinder's controller would. See the [Cinder encryption
metadata controller] and [Cinder encryption key assignment].

A volume is only created for an encrypted type that has a `cipher`; otherwise
the request returns `400` `Invalid encryption spec`.

Retype between types with different encryption needs a migration. The request
returns `202`, and the volume changes only with `migration_policy`
`on-demand` and no snapshots. An attached volume also stays unchanged when its
current or new encryption provider is LUKS, because Nova's libvirt driver
refuses that [volume swap]; with another provider it changes. It also stays
unchanged when an attachment was made through the Block Storage API, for a host
or a server, or when a server is not `ACTIVE`, `PAUSED`, or `VERIFY_RESIZE`,
because Nova cannot [swap an attachment] there. The migration status becomes
`success` when the volume changes and `error` when the migration fails; a volume
that never migrates, because of the policy or a snapshot, keeps its own. As in a
[migration](#migration), the servers record a `swap_volume` action, and a change
renews the attachments of an attached volume.
[Transfers of encrypted volumes](volume-transfers.md#encrypted-volumes) depend
on the resource and microversion.
Uploading one to an image requires `raw` and `bare`, and records
`cinder_encryption_key_id` and its deletion policy on the image. A restored
volume takes the backed-up key, or none for an unencrypted backup. Restoring an
encrypted backup into a volume of another type leaves it in `error_restoring`.
See the [Cinder retype flow], [Cinder encrypted
upload], and [Cinder encrypted restore].

`encryption_id` and `volume_type_id` sent in a type encryption request are
replaced on create and ignored on update, as are the timestamp and deletion
columns on update.

[Cinder encryption controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_type_encryption.py#L37-L162
[Cinder encryption schema]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volume_type_encryption.py
[Cinder encryption storage]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L6003-L6072
[ConfKeyManager]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/keymgr/conf_key_mgr.py
[Cinder encryption metadata controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_encryption_metadata.py
[Cinder encryption key assignment]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L355-L500
[swap an attachment]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2464-L2478
[volume swap]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/libvirt/driver.py#L2481-L2490
[Cinder retype flow]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L3071-L3200
[Cinder encrypted upload]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_actions.py#L225-L242
[Cinder encrypted restore]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/driver.py#L175-L247

## Admin actions

`POST /volumes/{id}/action`, `POST /snapshots/{id}/action`, and `POST
/backups/{id}/action` take one action object. An admin token finds the
resource in any project. Each action validates its body first, then looks
the resource up, returning `404` with the resource's not found message,
and then checks the rules listed in [Block Storage
policy](volume-policy.md#routes). A project member receives `403` with
`Policy doesn't allow volume_extension:<kind>_admin_actions:<action> to
be performed.` Success is `202` with an empty `application/json` body.
An unknown action returns `400` `There is no such action: <action>.
Verify the request body and Content-Type header and try again.`
The volume, snapshot and backup action routes pick the action as
[attachment actions](volume-attachments.md#complete-an-attachment) do: an
empty body or one without `Content-Type` names the action `None`, and a
number, boolean, `null`, or one-element array or string returns `404`. See
the [Cinder action peek].

| Action | Body |
|---|---|
| Volume `os-reset_status` | `status`, `attach_status`, and `migration_status`, each a string or `null`; at least one must be a non-empty value |
| Snapshot and backup `os-reset_status` | `status`, a required string |
| `os-force_delete` | Any value, such as `{}` or `""` |
| `os-force_detach` | Optional `connector` (string, object, or `null`) and `attachment_id` (string or `null`) |
| `os-unmanage` | Any value, such as `{}` or `null` |
| Snapshot `os-update_snapshot_status` | `status`, a required string, and optional `progress`; see [snapshot status update](#snapshot-status-update) |
| `os-migrate_volume_completion` | `new_volume`, a required UUID, and optional `error` (string, boolean, or `null`); see [migration completion](#migration-completion) |
| `os-migrate_volume` | `host` (string, required below 3.16), `force_host_copy`, `lock_volume`; from 3.16 also `cluster` |
| `os-extend_volume_completion` | Optional `error` (string, boolean, or `null`); see [extension completion](volume-microversion-changes.md#extension-completion) |

Other keys return `400` `Invalid input for field/attribute <action>.
Value: <body>. Additional properties are not allowed ('<key>' was
unexpected)`. Status values are compared in lowercase and stored in
lowercase. An invalid value returns `400` with Cinder's format message:

| Field | Message |
|---|---|
| Volume `status` | `Volume status: <value> is invalid, valid statuses are: ('creating', 'available', ...).` with the 22 Cinder volume statuses |
| `attach_status` | `Volume attach status: <value> is invalid, valid statuses are: ['attached', 'detached'].` |
| `migration_status` | `Volume migration status: <value> is invalid, valid statuses are: ('migrating', 'error', 'success', 'completing', 'none', 'starting').` |
| Snapshot `status` | `Snapshot status: <value> is invalid, valid statuses are: ('error', 'available', ...).` with the 10 Cinder snapshot statuses; an empty value is invalid |
| Backup `status` | `Backup status: <value> is invalid, valid statuses are: ['available', 'error'].` |
| Volume body without a value | `Must specify 'status', 'attach_status' or 'migration_status' for update.` |

### Volume status reset

The status is written without a transition check, with two exceptions
that return `400`: `deleting` returns `Cannot reset-state to deleting`,
and `in-use` on a volume without an attachment returns `Cannot
reset-state to in-use because volume does not have any attachments.`
Cinder's check also names `error_deleting` and `detaching`, but a missing
comma joins them into one string, so both are accepted. An
`attach_status` of `detached` removes the volume's attachment and its
`attached_mode` admin metadata; a volume that had an attachment then
becomes `available` unless its status is `uploading`. A
`migration_status` is stored, and `none` clears it. SandStack keeps no
separate attach status, so `attached` is validated and then changes
nothing.

Work that a test still holds outlives the reset. When a control completes or
fails it, the final status, the size and the migration status replace what the
administrator set, because Cinder writes them without reading the current ones.
This applies to a [volume creation](https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/manager/create_volume.py#L1328-L1340),
an [extension](https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L3036-L3061),
a [re-image](https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L5459-L5479),
a [migration](https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2706-L2757),
a [snapshot creation](https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L1281-L1327)
and a [backup creation](https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/manager.py#L595-L626).
A [revert](volume-revert.md) ends with the reset. Deleting the resource ends
its work, and an extension keeps its quota reserved until it finishes.

A volume that is extended again after the reset has several pending extensions,
each with its own reservation. The controls finish the oldest first, and each
writes its own size. Cinder [adds what each one reserved] to the usage, so the
`gigabytes` in use can exceed the sizes of the volumes afterwards: a 2 GiB volume
extended to 5 GiB and, after a reset, to 4 GiB ends at 4 GiB and counts 7.

[adds what each one reserved]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L3036-L3061

### Forced deletion

Volume `os-force_delete` deletes the volume whatever its status unless it
has an attached attachment or snapshots. Either returns `400` `Invalid
volume: Volume  must not be migrating, attached, belong to a group, have
snapshots, awaiting a transfer, or be disassociated from snapshots after
volume transfer.`, with the empty status condition leaving two spaces. A
pending transfer and a reserved attachment are deleted with the volume.
[`DELETE /volumes/{id}?force=true`](volume-microversion-changes.md#forced-volume-deletion)
does the same, and with `cascade=true` also deletes the snapshots.

Snapshot `os-force_delete` deletes the snapshot in any status. Backup
`os-force_delete` deletes the backup in any status unless an incremental
backup of it exists in the token's project, which returns `400` `Invalid
backup: Incremental backups exist for this backup.` Cinder searches only
the token's project, so an admin deleting another project's parent
backup is not refused and the incremental backups remain.

### Force detach

`os-force_detach` terminates the connection and detaches the volume:

1. A volume attached by Compute returns `409` `ConflictNovaUsingAttachment:
   Detach volume from instance <server> using the Compute API`; detach it
   through Compute instead.
2. An `attaching` volume returns to `in-use` or `available`.
3. An `attachment_id` that does not exist returns the same `409` with an
   empty server ID. One of another volume returns `400` `Invalid input
   received: Mismatched volume and attachment`.
4. A `maintenance` volume returns `400` `Invalid volume: The volume cannot
   be detached in maintenance mode.`
5. The attachment, if any, is removed and the volume becomes `available`.

The connector is validated and otherwise ignored. A service token skips the
`409` refusals, as for [`os-detach`](volume-attach-actions.md#detach-a-volume).

### Gophercloud

Gophercloud v2.15.0 provides `volumes.ResetStatus`, `volumes.ForceDelete`,
`snapshots.ResetStatus`, `snapshots.ForceDelete`, `backups.ResetStatus`,
and `backups.ForceDelete`. It has no force detach client; post
`{"os-force_detach": {...}}` to `ServiceClient.ServiceURL("volumes", id,
"action")` with `OkCodes` of `202`.

### Unmanage

`os-unmanage` looks up the volume with `volume:get`, then checks
`volume_extension:volume_unmanage`, which allows administrators only, and
`volume:delete`. The volume must meet the deletion conditions without
cascade; otherwise the action returns the `400` deletion fault. An
encrypted volume returns `400` `Unacceptable parameters.` and records a
[user message](volume-messages.md) for the administrator's project, not the
volume owner's; see the [Cinder encrypted unmanage refusal]. On success
it returns `202` with an empty `text/html` body and the volume is gone,
as after a deletion. Its [backend object](volume-admin-refusals.md#unmanaged-volumes-and-snapshots)
stays and can be managed again. With
Gophercloud v2.15.0, use `volumes.Unmanage` with an admin token. See the
[Cinder unmanage action], [Cinder unmanage policy], and [Cinder volume
deletion].

Snapshot `os-unmanage` checks `volume:get_snapshot`,
`snapshot_extension:snapshot_unmanage`, which allows administrators only,
and `volume:delete_snapshot`. A snapshot that is not `available` or
`error` returns `400` `Invalid snapshot: Snapshot status must be
available or error and must not be part of a group.` On success it
returns `202` with an empty `text/html` body and the snapshot is gone.
Gophercloud v2.15.0 has no snapshot unmanage client. See the [Cinder
snapshot unmanage action] and [Cinder snapshot unmanage policy].

### Snapshot status update

`os-update_snapshot_status` checks
`snapshot_extension:snapshot_actions:update_snapshot_status`, which
allows the owning project's members and administrators. A `creating`
snapshot accepts `creating`, `available`, or `error`, and a `deleting`
one accepts `deleting` or `error_deleting`. Status values are case
sensitive. Another current status returns `400` `Snapshot status
<current> not allowed for update_snapshot_status`, and another requested
status `400` `Provided snapshot status <status> not allowed for snapshot
with status <current>.`

A non-empty `progress` must be an integer followed by one character, or
the schema returns `400` `Invalid input received: progress must be an
integer percentage`; outside 0 to 100, or with a character other than
`%`, the message ends `percentage between 0 and 100`. `true`, a nonzero
number, or a nonempty array returns `400` with Python's `TypeError` text,
such as `'int' object is not subscriptable`, as in the [Cinder schema
validator]. A nonempty object returns `500`. An accepted value is
reported as `os-extended-snapshot-attributes:progress`; without one the
progress stays as it was, so a snapshot made `available` this way still
reports `0%`. Success is `202` with an empty `text/html` body. With
Gophercloud v2.15.0, use `snapshots.UpdateStatus`. See the [Cinder
snapshot status action] and [Cinder progress format].

### Migration completion

`os-migrate_volume_completion` checks `volume:get` and
`volume_extension:volume_admin_actions:migrate_volume_completion`, which
allows administrators only, then looks up `new_volume`. When neither
volume has a migration status, the action returns `200`
`{"save_volume_id": "<new_volume>"}`. Unless `error` is true in Python's
sense, an attachment of the source volume also moves to the new volume
in `rw` mode; that needs `volume_extension:volume_actions:detach` and
`:attach`, and follows the [detach and attach
actions](volume-attach-actions.md) conditions. A failure to attach leaves
the source already detached. Unlike Cinder, the new volume must be
`available` or `attaching` to receive the attachment, and the source
`in-use` or `detaching`.

A source without a migration status returns `400` `Invalid volume:
Source volume not mid-migration.`, a new volume without one `Destination
volume not mid-migration.`, and both set `Destination has
migration_status <value>, expected target:<id>.` SandStack's
`os-migrate_volume` creates no destination volume, so a migration it
started cannot be completed with this action. See the [Cinder migration
completion action] and [Cinder migration completion]. Gophercloud
v2.15.0 has no client for it.

### Migration

SandStack emulates one volume service on backend host
`sandstack@sandstack`, and every volume lives in its pool
`sandstack@sandstack#sandstack`, which an administrator reads as
`os-vol-host-attr:host`. SandStack has no other host or cluster.

`os-migrate_volume` requires `host` below 3.16. From 3.16, `host` may be
`null` and `cluster` (string or `null`, up to 255 characters) may be
given instead. `force_host_copy` and `lock_volume` take boolean words.
After the schema, the volume is looked up with `volume:get`, and
`volume_extension:volume_admin_actions:migrate_volume` applies, which
allows administrators only. Then Cinder's checks run in order:

| Check | Response |
|---|---|
| Below 3.16, `host` is empty | `400` `Invalid input received: Host field is missing.` |
| From 3.16, both or neither of `host` and `cluster` are set | `400` `Invalid input received: One and only one of cluster and host must be set.` |
| A `cluster`, or a `host` whose part before `#` is not `sandstack@sandstack` | `400` `Invalid host: No available service named '<cluster or host>'` |
| The volume is not `available` or `in-use`, its migration status is not empty, `deleting`, `error`, or `success`, it has snapshots, or `host` is exactly `sandstack@sandstack#sandstack` | `400` `Invalid volume: Volume <id> status must be available or in-use, must not be migrating, have snapshots, be replicated, be part of a group and destination host/cluster must be different than the current one` |

A destination that passes, such as `sandstack@sandstack` or another pool
name, returns `202` with an empty body. The migration status becomes
`starting`, and with a true `lock_volume` an `available` volume becomes
`maintenance`. The volume cannot be migrated or deleted, with or without
force, until a test drives the outcome. Send `PUT` with the dedicated
admin token to `complete-migrate` or `fail-migrate` under
`/_sandstack/volume/volumes/<volume_id>/`. The migration status becomes
`success` or `error`, and a volume that `lock_volume` put in `maintenance`
returns to its earlier status. A successful migration of an attached volume
gives every attachment that Nova made a new ID, because Nova [attaches the
destination volume] and Cinder [moves that attachment][Cinder migrated
attachments] to the volume's ID. The device and Nova's `bdm_uuid` stay the same.
The host does not change.

Cinder asks Nova to [swap the volume][Nova swap checks] on every server, as its
own service user, so a lock does not matter. The swap records a `swap_volume`
[server action](compute-actions.md). Nova refuses a server that is not `ACTIVE`,
`PAUSED` or `VERIFY_RESIZE` or that has a task state, an attachment that it did
not make, and a volume with more than one read/write attachment. It refuses LUKS
encryption only after it recorded the action, which then has an `Error` event. A
refusal fails the migration even with `complete-migrate`: the migration status
becomes `error`, and the volume keeps its attachments.

Both controls return `204` for a starting migration
and `409` otherwise. Cinder decides the outcome in its
scheduler and volume driver, and SandStack models neither.
`os-reset_status` writes `migration_status`, and `none` clears it, but the
migration still [finishes](#volume-status-reset).

For `os-extend_volume_completion`, see [extension
completion](volume-microversion-changes.md#extension-completion). See the
[Cinder migration action], [Cinder migration destination], and [Cinder
migration checks].

See the [Cinder admin actions], [Cinder admin action schemas], [Cinder
status formats], [Cinder statuses], [Cinder volume deletion], [Cinder
backup deletion], [Cinder attachment deletion check], [Cinder detach],
and [Cinder exception faults].

[Nova swap checks]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5507-L5567
[Cinder snapshot unmanage action]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/snapshot_unmanage.py#L37-L64
[Cinder snapshot unmanage policy]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/manageable_snapshots.py#L51-L62
[Cinder snapshot status action]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/snapshot_actions.py#L35-L95
[Cinder progress format]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/validation/validators.py#L185-L197
[Cinder schema validator]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/validation/validators.py#L439-L459
[Cinder migration completion action]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L185-L200
[Cinder migration completion]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1821-L1863

## Lists across projects

With an admin token, `all_tenants` on the volume, snapshot, and backup
lists and details selects every project:

| List | `all_tenants` values |
|---|---|
| Volumes | Boolean words; any other value returns `400` `Value '<value>' for 'all_tenants' is not a boolean.` |
| Snapshots | True words select every project; any other value lists the token's project |
| Backups | Boolean words; any other value returns `400` `all_tenants must be a boolean, got '<value>'.` |

The marker may then name a resource of any project. Without it, the token's
project replaces a `project_id` filter. A false `all_tenants` stays behind as
an unknown column, so the volume list is empty, as is the `with_count` of all
three lists. An admin's filters
skip the per-resource allowlist: `project_id` selects one project, and a
key that SandStack does not model, such as `launched_at`, matches nothing.
Cinder compares that column, which no response shows, with the text of the
filter, and the result depends on the database driver. Below
API 3.31, filters introduced by later microversions are still dropped.
From 3.31, a non-ASCII key returns `400` `Filter keys can only contain
ASCII characters.` A member's `all_tenants` is ignored, as described in
[microversioned list filters](volume-list-filters.md). From API 3.45,
`with_count` counts the same projects; see [List
counts](volume-microversion-changes.md#list-counts).

Volume show and the detailed volume list add these attributes when the
token passes their rule, checked against the token's project:

| Attribute | Value | Rule |
|---|---|---|
| `os-vol-tenant-attr:tenant_id` | The owning project | `volume_extension:volume_tenant_attribute`, project readers |
| `os-vol-host-attr:host` | `sandstack@sandstack#sandstack` | `volume_extension:volume_host_attribute`, administrators |
| `os-vol-mig-status-attr:migstat` | The migration status, or `null` | `volume_extension:volume_mig_status_attribute`, administrators |
| `os-vol-mig-status-attr:name_id` | `null`, because SandStack never moves volume data | `volume_extension:volume_mig_status_attribute`, administrators |

Create and update responses carry none of them, because Cinder's
extensions extend only show and the detailed list. See the [Cinder host
attribute], [Cinder migration attribute], [Cinder tenant attribute], and
[Cinder attribute policies]. From API 3.18, backup show and detail add
`os-backup-project-attr:project_id` for an admin, under
`backup:backup_project_attribute`. The [volume
summary](volume-summary.md#query-parameters) takes `all_tenants` with
boolean words. See the [Cinder volume list controller], [Cinder snapshot
list controller], [Cinder backup list controller], [Cinder backup view],
and [Cinder filter check].

## Verification

HTTP and Gophercloud tests cover the volume type encryption routes, their
refusals, and the in-use checks.

Application tests cover type creation, renames that move quota keys,
private visibility, access grants, deletion refusals, extra spec changes,
reset, and lists across projects. Gophercloud tests run
`volumetypes.Create`, `Update`, `Delete`, `CreateExtraSpecs`,
`UpdateExtraSpec`, `DeleteExtraSpec`, `AddAccess`, `RemoveAccess`, and
`ListAccesses`, and list volumes with `AllTenants` using an admin token.
Application tests also cover each admin action and its refusals.
A Gophercloud test resets the status of a volume, snapshot, and backup of
another project, force-deletes each, and force-detaches a volume. HTTP
tests compare exact bodies for each fault above, the schema messages, the
member refusals, and the volume summary across projects.

Application tests cover each migration destination and state check, the
lock, both outcomes, deletion while a migration starts, and migration
status resets. HTTP tests compare the unmanage refusals, deletion
fault, and empty response, and Gophercloud unmanages a volume. HTTP tests
compare the volume attributes for
administrators, members, and readers in show, the detailed list, and the
update response, and Gophercloud reads `Host`, `TenantID`, and the
migration status. HTTP tests also compare the migration schema, destination,
state, and policy faults at 3.0, 3.15, and 3.16, and a locked migration
completed and failed through the controls. HTTP tests compare the QoS specs bodies, schema and
consumer faults, missing keys, markers, and filters, and Gophercloud runs
`qos.Create`, `Update`, `DeleteKeys`, `Get`, `List`, `Delete`, and the
association calls, with the in-use and forced delete faults. These
checks follow Cinder
`a04d1ae208d2fb1273064cce13d83e2756fc598f` and run against SandStack
without a reference OpenStack deployment.

[Cinder admin actions]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L38-L344
[Cinder admin action schemas]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/admin_actions.py#L24-L169
[Cinder status formats]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/validation/validators.py#L320-L395
[Cinder statuses]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/objects/fields.py#L113-L196
[Cinder volume deletion]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L417-L519
[Cinder backup deletion]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/api.py#L83-L147
[Cinder attachment deletion check]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2591-L2663
[Cinder detach]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L866-L934
[Cinder exception faults]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/openstack/wsgi.py#L598-L615
[Cinder QoS specs controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/qos_specs_manage.py#L59-L408
[Cinder QoS specs schemas]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/qos_specs.py
[Cinder QoS specs API]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/qos_specs.py#L36-L240
[Cinder type manage controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/types_manage.py#L54-L181
[Cinder type view]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/views/types.py#L21-L34
[Cinder type deletion]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_types.py#L110-L148
[Cinder extra specs controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/types_extra_specs.py#L36-L181
[Cinder create type lookup]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L396-L497
[Cinder retype]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1883-L1901
[Cinder type access controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_type_access.py#L38-L122
[Cinder type list controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/types.py#L41-L127
[Cinder volume list controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L154-L221
[Cinder snapshot list controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/snapshots.py#L122-L181
[Cinder backup list controller]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/backups.py#L101-L140
[Cinder backup view]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/backups.py#L24-L40
[Cinder filter check]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L455-L500
[attaches the destination volume]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5561-L5564
[Cinder migrated attachments]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2652-L2658
[Cinder migration action]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L162-L183
[Cinder migration destination]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L363-L392
[Cinder migration checks]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1726-L1802
[Cinder host attribute]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_host_attribute.py#L20-L39
[Cinder migration attribute]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_mig_status_attribute.py#L20-L40
[Cinder tenant attribute]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_tenant_attribute.py#L20-L39
[Cinder attribute policies]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/volumes.py#L170-L213
[Cinder unmanage action]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_unmanage.py#L29-L60
[Cinder encrypted unmanage refusal]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L465-L474
[Cinder unmanage policy]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/manageable_volumes.py#L52-L61

[Cinder action peek]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/openstack/wsgi.py#L565-L579
[QoS name check]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/validation/validators.py#L150-L163
