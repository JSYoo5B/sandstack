# Manage Cinder volume attachments

[Block Storage sandbox](volume.md)

Cinder's attachments API reserves a volume for a consumer, records its
host connector, and marks the attachment complete. Nova has used it
instead of the [attach actions](volume-attach-actions.md) since Queens.
Use the project token and endpoint from the [Block Storage
sandbox](volume.md) with `OpenStack-API-Version: volume 3.27` or later,
and 3.44 or later to complete an attachment. Behavior follows Cinder
`e44a02bac805e89eacaf0cf0c0837396c1d94f75`, the latest upstream commit
when this was added.

| Request | Gophercloud v2.15.0 `attachments` | Response |
| --- | --- | --- |
| `POST /attachments` | `Create` | `200` with the detailed attachment |
| `GET /attachments` | none; use `ServiceClient.Get` | `200` with summaries |
| `GET /attachments/detail` | `List` | `200` with detailed attachments |
| `GET /attachments/{id}` | `Get` | `200` with the detailed attachment |
| `PUT /attachments/{id}` | `Update` | `200` with the detailed attachment |
| `DELETE /attachments/{id}` | `Delete` | `200` with `{"attachments": []}` |
| `POST /attachments/{id}/action` with `{"os-complete": ...}` | `Complete` | `204` with no body |

Set `ServiceClient.Microversion` on the `block-storage` client. Below
3.27 every request returns Cinder's generic `404` `itemNotFound` `The
resource could not be found.`, and `os-complete` does the same below
3.44. `GET /attachments/summary` always returns that `404`, because
Cinder routes it to a controller method that does not exist. The create,
update, delete, and complete policies are member rules, which every
SandStack project token satisfies. Show, update, delete, and complete
ignore query parameters, as Cinder does. See the [Cinder attachments controller], [Cinder
attachments routes], [Cinder attachment policies], and [Gophercloud
attachments].

## Attachment fields

A summary has `id`, `status`, `instance`, and `volume_id`. A detailed
attachment adds `attached_at`, `detached_at`, `attach_mode`, and
`connection_info`. `instance` is the `instance_uuid` sent at creation,
or `null`. `attached_at` is set when a connector is recorded and is
otherwise `""`. `detached_at` is always `""` because a deleted attachment
is no longer listed. See the [Cinder attachment views].

`status` moves from `reserved` to `attaching` when a connector is
recorded and to `attached` on completion. The volume follows the same
steps through `reserved`, `attaching`, and `in-use`, and returns to
`available` when the attachment is deleted. Volume detail lists the
attachment in `attachments` only while it is `attached`. Its `device` is
the connector `mountpoint`, and `device` and `attached_at` are `null` if
the attachment was completed without a connector. See the [Cinder
attachment reservation], [Cinder attachment status update], and [Cinder
volume attachment view].

SandStack has no storage backend. When a connector is recorded it
returns this fake driver connection info instead of a driver's:

```json
{
  "driver_volume_type": "sandstack",
  "volume_id": "<volume_id>",
  "attachment_id": "<attachment_id>",
  "access_mode": "rw",
  "qos_specs": null,
  "encrypted": false,
  "cacheable": false,
  "enforce_multipath": false
}
```

`access_mode` is `ro` when the volume's
[read-only flag](volume.md#set-the-volume-read-only-flag) is `"True"`.
`enforce_multipath` copies the connector value and defaults to `false`.
`qos_specs` follows the volume type's front-end QoS spec as for
[`os-initialize_connection`](volume-attach-actions.md).
`cacheable` is `true` when the volume type's `cacheable` extra spec is
exactly `<is> True`, as in the [Cinder cacheable flag]. SandStack's backend
reports no `cacheable` capability, because Cinder adds it only for iSCSI,
Fibre Channel, and NVMe-oF backends. A new volume of such a type therefore
[cannot be scheduled](volume.md#volume-types-the-backend-cannot-host). See
the [Cinder cacheable capability].
The other keys are the ones Cinder adds around driver data. No client
can connect to the volume with this info. See the [Cinder connection
info].

## Create an attachment

Send `volume_uuid` and optionally `instance_uuid` and `connector`:

```json
{"attachment": {"volume_uuid": "<volume_id>", "instance_uuid": "<server_id>"}}
```

The volume must be `available` or `downloading`, or `in-use` and
[multiattach](#multiattach-volumes). An `instance_uuid` that already holds
an attachment can reserve another while the volume is `in-use` or
`reserved`, as a migration does, and the volume keeps that status. Cinder accepts any UUID-like
`instance_uuid` without checking Nova. Gophercloud's `CreateOpts`
always sends `instance_uuid`, so leaving `InstanceUUID` empty sends `""`
and returns `400`. Without a connector, or with `null` or `{}`, the
attachment is `reserved` with `connection_info` `{}`. From microversion
3.54 the request also accepts `mode`; see [attachment
mode](volume-microversion-changes.md#attachment-mode).

`attach_mode` is the string `"null"`, which Cinder uses to mean that the
connector chooses the mode. If the volume has any read-only flag, even
`"False"`, it is `ro`, because Cinder checks only that the flag is
non-empty. The `mode` field arrives at 3.54 and is rejected here as an
additional property. See the [Cinder attachment creation].

With a non-empty connector, SandStack records it as an update would and
leaves the volume `attaching`. The response still shows `status`
`reserved`, `attached_at` `""`, and the creation `attach_mode`, with the
new `connection_info`, because Cinder returns the object it read before
the volume service updated the record. Later reads show the recorded
`attaching` state.

## Record a connector

```json
{"attachment": {"connector": {"host": "compute-1", "mountpoint": "/dev/vdb"}}}
```

The connector needs a `host` key, which may be `null`. Cinder names its lock
after it, so an update without one returns `500` `computeFault` `Unable to
update the attachment.` and changes nothing; see the [Cinder attachment
lock]. A connector sent at creation does not need it.

The update records the connector `host`, its `mountpoint` (`"na"` if
absent), and the mode, sets `attached_at`, and moves the attachment and
the volume to `attaching`. The mode is the attachment's `attach_mode`
unless that is `"null"`; then it is the connector `mode`, which defaults
to `rw` and is not validated. Cinder stores connector values in string
columns, so a `null` value reads back as `null` and SandStack also
reads an empty `mountpoint` or `mode` back as `null`. The response keeps
the attachment's earlier `status`, `attached_at`, and `attach_mode` and
shows the new `connection_info`, for the same reason as creation. An
update can repeat, for example after completion, and moves the volume
back to `attaching`. The only status that refuses an update is an error
status, with `409`. A
volume that is not multiattach and already has several attachments, one of
them with connection info, also returns `409` `duplicate connectors detected
on volume <id>`. An `os-attach` attachment has no connection info, so it does
not count, even with a host name. See the [Cinder attachment update] and [Cinder
volume service update].

## Complete an attachment

`POST /attachments/{id}/action` with `{"os-complete": {}}` or any other
value marks the attachment `attached` and the volume `in-use`. Cinder
checks neither status first, so a `reserved` attachment
can be completed directly. Cinder picks the action from the only key of
the body:

| Body | Status | Message |
| --- | --- | --- |
| Empty, or sent without `Content-Type` | `400` | `There is no such action: None. Verify the request body and Content-Type header and try again.` |
| Not JSON, an object without exactly one key, or an array or string of other than one element | `400` | `Malformed request body` |
| A number, boolean, `null`, or an array or string of one element | `404` | `The resource could not be found.` |
| An object with another key | `400` | `There is no such action: <key>. Verify the request body and Content-Type header and try again.` |

See the [Cinder action dispatch] and [Cinder attachment completion].

## Delete an attachment

Delete removes the attachment and the `attached_mode` admin metadata, and
returns the attachments left on the volume. The volume status follows the
remaining attachments: `in-use` if one is `attached`, else `attaching`,
else `reserved`, else `available`. Attachments in `error_attaching` are
ignored. The volume status does not matter, except that an upload or a
running migration keeps its status when the last attachment goes. A server's
reserved attachment can be deleted; a connected one must be detached through
the Compute API. See the [Cinder attachment deletion] and [Cinder volume detach
update].

## Multiattach volumes

A volume is multiattach when its type's `multiattach` extra spec is
exactly `<is> True`. Volume detail reports it in `multiattach`; the legacy
`multiattach` create flag is refused. Creating one, or retyping to such a
type, requires `volume:multiattach`. A new attachment on an `in-use`
bootable multiattach volume also requires
`volume:multiattach_bootable_volume`. Both default to project members.
See the [Cinder create flow](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L488-L500)
and [attachment reservation](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2416-L2477).

A multiattach volume holds several attachments, and volume detail lists
the `attached` ones. It cannot be deleted while any of those remain. A retype that
changes `multiattach` requires an `available` volume, and an encrypted
target type cannot be multiattach. See the [Cinder retype
checks](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1905-L1938).

With more than one attachment, `os-terminate_connection`,
`os-force_detach`, and `os-detach` without `attachment_id` return `409`
`ConflictNovaUsingAttachment`, and `os-reimage` returns `409` `Cannot
re-image a volume which is attached to more than one server.`

## Nova and os-attach attachments

GET `/attachments` and
`/attachments/{id}` also show the project's
[Nova attachments](compute.md#attach-and-detach-a-cinder-volume) and
[`os-attach` attachments](volume-attach-actions.md#attach-a-volume), as
Cinder does because both create attachment records:

- A Nova attachment is `attached` with `attach_mode` `rw` (`ro` with a
  read-only flag) and the fake connection info. Its host is the compute
  host `sandstack`, which Nova names in its connector: an administrator
  sees it as `host_name` in the volume view and can filter by
  `attached_host`. A boot volume reserved
  for a building server is `reserved` with `attach_mode` `"null"`,
  `attached_at` `""`, and `connection_info` `{}`.
- An `os-attach` attachment is `attached` with the `os-attach` mode and
  `connection_info` `null`.
- Deleting a connected Nova attachment returns `409` with
  `ConflictNovaUsingAttachment: Detach volume from instance <server_id>
  using the Compute API`, as Cinder does when Nova reports the
  attachment. Deleting an `os-attach` attachment detaches it.
- A request with a
  [service token](identity-tokens.md#requests-with-a-service-token) is not
  refused, because Cinder takes it for one of Nova's own. SandStack's Compute
  is not told, so the server keeps listing the volume, as after an
  `os-reset_status` below.
- A Nova attachment without connection info can be deleted: the boot
  reservation of a building server, and every attachment of a
  [shelved offloaded server](compute-shelve.md). One made while the server
  was offloaded is `attached` with `connection_info` `{}` and `attach_mode`
  `"null"`, without a host. Nova keeps listing the volume on the server.
- Completing either sets the volume to `in-use`, as Cinder does.
- Updating either is accepted, as Cinder has no owner check: the connector
  replaces the host, mount point, and connection info, and the attachment
  and volume become `attaching`. The server still reports its own device
  name, and a Nova detach returns `400` until the attachment is completed.
  A Nova attachment can then be deleted only through Compute. SandStack
  rejects the update of a Nova or `os-attach` attachment with `400` while
  the volume has a pending operation such as an extension.

Attachments created through this API do not appear in Nova's server
views, because Nova only lists the attachments it created. `os-detach`
can remove them, as Cinder allows when Nova does not report the
attachment. A [sandbox reset](reset.md) removes all attachments.

`os-reset_status` with `attach_status` `detached` removes a Nova
attachment behind Nova's back. The server keeps listing the volume, also
after it is force-deleted or unmanaged, and its device name stays taken.
A resize, or an unshelve of an offloaded server, creates the attachment
again. A Nova detach then returns `400`
for the remaining volume and `404` for a removed one, and deleting the
server clears the reference. If the volume is `in-use` through another
attachment, the detach returns `202` and clears the reference, but Nova
ignores that its own attachment is gone and the volume stays `detaching`.
See the [Cinder status reset], [Nova volume detach], and [Nova attachment
removal].

[Cinder status reset]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L56-L126
[Nova attachment removal]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/volume/cinder.py#L789-L808
[Nova volume detach]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L390-L440

## List queries

`GET /attachments` and `/attachments/detail` list the project's
attachments. They accept `marker`, `limit`, `offset`, `sort`,
`sort_key`, and `sort_dir`, plus filters. `limit` defaults to and is
capped at 1000, and `limit=0` returns an empty list. There is no
`attachments_links` entry. Only the first of each list control is used;
a repeated one is a filter.

Below 3.31 Cinder keeps only the `volume_id`, `status`, `instance_id`,
and `attach_status` filters and drops the rest. From 3.31 the filters
must be configured for `attachment` in the default
`resource_filters.json`, which lists the same four keys; `all_tenants`
is dropped. `instance_id` matches `instance` and `attach_status` matches
`status`, exactly. `status` is not an attachment column, so any
`status` filter, including Gophercloud's `ListOpts.Status`, returns an
empty list, as does `instance_id` with an empty value.

An admin token skips both rules and may filter by any attachment column,
with `<column>~` for a substring that is matched with case and without
wildcards. With `all_tenants`, whatever its value, the list covers every
project and `project_id` narrows it; without it, `project_id` is ignored.
See the [Cinder attachment project query] and [Cinder substring filters].

The default order is `created_at` descending, then `id`. Cinder appends
`created_at` and `id` to any requested sort keys with the first
direction. The sort keys are attachment columns: `id`, `volume_id`,
`instance_uuid`, `attached_host`, `mountpoint`, `attach_status`,
`attach_mode`, `connection_info`, `connector`, `created_at`,
`updated_at`, `attach_time`, `detach_time`, `deleted_at`, and `deleted`.
Listed attachments have no deletion time. SandStack stores neither
connectors nor the update time of `os-attach` attachments and sorts them as
unset; Cinder sorts `connector` by its stored JSON text, in an
order that depends on the collation of the database. The creation and
update times of a Nova attachment are its attach time.

SandStack checks the query in Cinder's order and returns the first
error:

| Order | Condition | Status | Message |
| --- | --- | --- | --- |
| 1 | `sort` together with `sort_key` or `sort_dir` | `400` | `The 'sort_key' and 'sort_dir' parameters are deprecated and cannot be used with the 'sort' parameter.` |
| 2 | `limit` is not an integer | `400` | `limit param must be an integer` |
| 2 | `limit` is negative | `400` | `limit param must be positive` |
| 3 | `offset` is not an integer, is negative, or exceeds 2147483647 | `400` | `offset must be an integer`, `offset must be >= 0`, or `offset must be <= 2147483647` |
| 4 | From 3.31, a non-ASCII filter key | `400` | `Filter keys can only contain ASCII characters.` |
| 4 | From 3.31, a filter that is not configured | `400` | `Invalid filters <keys> are found in query options.` |
| 5 | A filter that is not an attachment column, such as `status` | `200` | empty list |
| 6 | A sort direction other than `asc` or `desc` | `400` | `Invalid input received: Unknown sort direction, must be 'desc' or 'asc'.` |
| 7 | A `marker` that names no attachment, or another project's for a member | `404` | `Volume attachment could not be found with filter: attachment_id = <marker>.` |
| 8 | A sort key that is not an attachment column | `400` | `Invalid input received: Invalid sort key` |

See the [Cinder attachment list], [Cinder sort parameters], [Cinder
pagination parameters], [Cinder filter rejection], [Cinder filter
removal], [Cinder default resource filters], [Cinder attachment query],
[Cinder sort defaults], and [Cinder pagination query].

## Errors

| Request | Status | Message |
| --- | --- | --- |
| Create or update with invalid JSON or an empty body | `400` | `Malformed request body` |
| Create or update that fails the schema | `400` | Cinder's validation message, for example `Invalid input for field/attribute instance_uuid. Value: abc. 'abc' is not a 'uuid'` |
| Create on a volume whose status contains `error` | `400` | `Invalid volume: Volume attachments can not be created if the volume is in an error state. The Volume <id> currently has a status of: <status> ` |
| Create on a volume that cannot be reserved | `400` | `Invalid volume: Volume <id> status must be available or downloading to reserve, but the current status is <status>.`, naming `available or in-use or downloading` for a multiattach volume |
| Update on a volume whose status contains `error` | `409` | `Resource conflict: Volume attachments can not be updated if the volume is in an error state. The Volume <id> currently has a status of: <status> ` |
| Unknown volume, or another project's volume for a member | `404` | `Volume <id> could not be found.` |
| Unknown attachment, or another project's attachment for a member | `404` | `Volume attachment could not be found with filter: attachment_id = <id>.` |

The create schema requires `attachment` with a `volume_uuid`. `volume_uuid`
and `instance_uuid` must be UUID-like strings, `connector` an object or
`null`, and no other fields are allowed. The update schema requires
`attachment` with a non-empty `connector` object and nothing else.
Validation reports the first failing check in schema order with the
jsonschema 4.26.0 wording from the [OpenStack dependency constraints];
errors at the top level have no field prefix, for example
`'attachment' is a required property`. See the [Cinder attachment
schemas] and [Cinder schema error format].

A create or update without a body returns `500` `computeFault`, as in
Cinder. Cinder accepts attachment changes while the volume is backing
up or extending, and so does SandStack, whose pending backup or extension
completion later sets the volume status. The [volume fault
control](volume.md#inject-and-clear-a-volume-fault) returns `409` for
`attaching` volumes.

## Verification

Application tests cover reservation, connector updates and their stale
responses, completion, deletion, the mode rules, state errors, the
records of Nova and `os-attach` attachments, and list filters, sorting,
markers, and paging. Gophercloud tests run the create, update, get,
list, complete, and delete flow at 3.44, the 3.43 and 3.26 refusals, the
volume detail attachment, and the Nova attachment conflict through
`volumeattach`. Raw HTTP tests check version gates, validation messages,
action dispatch errors, missing resources, list query errors, response
shapes, and volume detail `null` fields. These checks are derived from
the Cinder source above and run against SandStack without a reference
OpenStack deployment. A Gophercloud test shares one multiattach volume
between two servers and a Block Storage attachment, then detaches and
retypes it.

[Cinder attachments controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/attachments.py#L39-L305
[Cinder attachments routes]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/router.py#L308-L312
[Cinder attachment policies]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/attachments.py#L21-L111
[Gophercloud attachments]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/attachments/requests.go#L19-L182
[Cinder attachment views]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/attachments.py#L16-L57
[Cinder attachment reservation]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L2416-L2477
[Cinder attachment status update]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L1946-L1996
[Cinder volume attachment view]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/volumes.py#L106-L132
[Cinder connection info]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/manager.py#L1849-L1897
[Cinder cacheable capability]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2857-L2868
[Cinder cacheable flag]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L1917-L1927
[Cinder attachment lock]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2528-L2533
[Cinder attachment creation]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L2479-L2526
[Cinder attachment update]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L2528-L2589
[Cinder volume service update]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/manager.py#L4867-L4986
[Cinder action dispatch]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L852-L870
[Cinder attachment completion]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/attachments.py#L285-L305
[Cinder attachment deletion]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L2591-L2706
[Cinder volume detach update]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2202-L2287
[Cinder attachment list]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/attachments.py#L64-L106
[Cinder sort parameters]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L141-L187
[Cinder pagination parameters]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L63-L117
[Cinder attachment project query]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/attachments.py#L43-L67
[Cinder substring filters]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2290-L2328
[Cinder filter rejection]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L455-L526
[Cinder filter removal]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/api_utils.py#L69-L84
[Cinder default resource filters]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/etc/cinder/resource_filters.json#L11
[Cinder attachment query]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2399-L2590
[Cinder sort defaults]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L3158-L3229
[Cinder pagination query]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/common/sqlalchemyutils.py#L62-L181
[Cinder attachment schemas]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/attachments.py#L25-L73
[Cinder schema error format]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L439-L453
[OpenStack dependency constraints]: https://github.com/openstack/requirements/blob/5f6b132b62b19dd600725c288d5f59986e0170ee/upper-constraints.txt#L537
