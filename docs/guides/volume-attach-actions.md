# Reserve, attach, and detach volumes

[Block Storage sandbox](volume.md)

Use the project token and endpoint from the [Block Storage
sandbox](volume.md) to drive Cinder's volume attach actions directly, as
a bare-metal or other non-Nova consumer does. Each action is a
`POST /volumes/{volume_id}/action` at microversion 3.0. All but
`os-initialize_connection` return `202` with an empty body. Behavior
follows Cinder `e44a02bac805e89eacaf0cf0c0837396c1d94f75`, the latest
upstream commit when this was added; the connection actions follow
`a04d1ae208d2fb1273064cce13d83e2756fc598f`.

| Action | Gophercloud v2.15.0 | Body |
| --- | --- | --- |
| `os-reserve` | `volumes.Reserve` | any value |
| `os-unreserve` | `volumes.Unreserve` | any value |
| `os-attach` | `volumes.Attach` with `volumes.AttachOpts` | `instance_uuid` or `host_name`, `mountpoint`, optional `mode` |
| `os-begin_detaching` | `volumes.BeginDetaching` | any value |
| `os-roll_detaching` | none; use `ServiceClient.Post` with `OkCodes` `202` | any value |
| `os-detach` | `volumes.Detach` with `volumes.DetachOpts` | optional `attachment_id`, or `null` |
| `os-initialize_connection` | `volumes.InitializeConnection` with `volumes.InitializeConnectionOpts` | `connector` object or string |
| `os-terminate_connection` | `volumes.TerminateConnection` with `volumes.TerminateConnectionOpts` | `connector` object, string, or `null` |

See the [Cinder attach action controllers], [Cinder attach action
schemas], and [Gophercloud attach actions].

## Reserve and unreserve

`os-reserve` moves an `available` volume, or an `in-use`
[multiattach](volume-attachments.md#multiattach-volumes) volume, to
`attaching`. Any other status returns `400` with `Invalid volume: Volume
status must be available to reserve, but the status is {status}.`, naming
`available or in-use` for a multiattach volume. See the [Cinder reserve
checks](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L754-L776).

`os-unreserve` moves an `attaching` volume back to `available`, or to
`in-use` if it still has an attachment. In any other status it does
nothing and still returns `202`. See the [Cinder reserve and unreserve].

## Attach a volume

`os-attach` records an attachment and makes the volume `in-use`. Send
`mountpoint` with `instance_uuid`, `host_name`, or both. `mode` is `rw` or
`ro` and defaults to `rw`. The volume can be in any status, including
`reserved` by another server, `detaching`, or `error`, except these:
`maintenance`, `in-use` without
[multiattach](volume-attachments.md#multiattach-volumes) or a migration, and
a pending operation (`creating`, `downloading`, `extending`, `backing-up`,
`restoring`, `restoring-backup`, `reverting`, or a volume that was never
scheduled), which SandStack refuses with `400` so that the operation can
complete. An `attaching` volume whose `attached_mode` differs from the
requested `mode` returns `400` `Invalid volume: being attached by different
mode`. See the [Cinder attach checks].
Volume detail and the detailed list then show the attachment in
`attachments`, in the same shape as a [Nova
attachment](volume.md#read-the-attachment-state):

- `server_id` is the `instance_uuid` as sent, or `null` without one.
- `device` is the `mountpoint`.
- `host_name` is `null` because the token is not an administrator or
  service token.
- `attachment_id` identifies the attachment and `attached_at` records the
  time.

Cinder stores `host_name` after its host name cleanup: characters outside
Latin-1 are dropped, spaces and underscores become hyphens, other
characters except letters, digits, dots, and hyphens are removed, and the
result is lowercased and stripped of leading and trailing dots and
hyphens. See the [Cinder attach request], [Cinder attach completion],
[Cinder host name cleanup], and [Cinder attachment view].

Cinder does not check `instance_uuid` against Nova. Any UUID-like value is
accepted, including a server in another project or one that does not
exist. Cinder's UUID check also accepts uppercase, hyphenless, braced, and
`urn:uuid:` forms. See the [Cinder UUID format].

The attach also records two admin metadata values that volume detail
shows in `metadata`:

- `readonly` is set to `"False"` if the volume has no read-only flag yet.
  This happens before any later check, so it stays even when the attach
  is rejected.
- `attached_mode` is set to the attachment mode and removed on detach.

See the [Cinder attach mode metadata] and [Cinder detach completion].

### Read-only volumes

When the [read-only flag](volume.md#set-the-volume-read-only-flag) is
`"True"`, only `mode` `ro` is accepted. Omitting `mode` or sending `rw`
returns `400` with `Invalid attaching mode '{mode}' for volume
{volume_id}.`, and the volume is unchanged. See the [Cinder read-only
attach check] and [Cinder attach mode error].

### Repeated attachments

If the volume is already attached to the same `instance_uuid`, or, without
an `instance_uuid`, to the same cleaned `host_name`, the attach returns
`202`, keeps the existing attachment, and sets the volume to `in-use`.
Otherwise an `in-use` volume that is neither multiattach nor migrating returns
`400` with `Invalid volume: volume is
already attached and multiple attachments are not enabled`. Cinder raises
this in the volume service. Its RPC client re-raises the exception with the
remote traceback appended to the message, and SandStack returns only the
message. See the [Cinder RPC exception modules] and [Cinder invalid
request handling].

A volume in `maintenance` refuses both actions with `400` `Invalid volume:
The volume cannot be attached in maintenance mode.` or `... cannot be
detached in maintenance mode.`. See the [Cinder attach and detach checks].

## Begin and roll back detaching

`os-begin_detaching` moves an `in-use` volume with a completed attachment to
`detaching`.
Any other status returns `400` with `Invalid volume: Unable to detach
volume. Volume status must be 'in-use' and attach_status must be
'attached' to detach.` The attachment stays visible while detaching.
A migrating volume instead returns `202` and keeps its status.

`os-roll_detaching` moves a `detaching` volume back to `in-use`. In any
other status it does nothing and still returns `202`. See the [Cinder
begin and roll back detaching].

## Detach a volume

`os-detach` removes an attachment created by `os-attach`. Name it with
`attachment_id`, or omit it, send `null`, or send `{"os-detach": null}`
to use the volume's only attachment. The volume becomes `available`, its
`attachments` array is empty, and `attached_mode` is removed. Without an
attachment, `os-detach` sets an `available` or `attaching` volume to
`available`. See the [Cinder detach request] and [Cinder detach
completion].

Cinder refuses to delete an attachment that Nova still uses. Each Nova
attachment with connection info counts as in use, so
`os-detach` on it returns `409` with `ConflictNovaUsingAttachment: Detach
volume from instance {server_id} using the Compute API`. An
`attachment_id` that does not exist or belongs to another project returns
the same `409` with an empty server ID. An attachment of another volume in
the project returns `400` with `Invalid input received: Mismatched volume
and attachment`. A Nova reservation without a connection, such as that of a
[shelved offloaded server](volume-attachments.md#nova-and-os-attach-attachments),
is detached. See the [Cinder attachment deletion check], [Cinder
conflict error], and [Cinder fault wrapper].

With a [service token](identity-tokens.md#requests-with-a-service-token),
`os-detach`, `os-terminate_connection`, and `os-force_detach` skip this check.
`os-detach` then removes the Nova attachment, and an `attachment_id` that does
not exist returns `202` and changes no attachment. A volume with several
attachments and no `attachment_id` returns `400` `Error detaching volume -
InvalidVolume: Invalid volume: Detach volume failed: More than one attachment,
but no attachment_id provided.` SandStack still refuses the attachment of
another volume with the `400` above.

## Initialize and terminate a connection

`os-initialize_connection` returns `200` with the fake driver connection
info described in [Volume attachments](volume-attachments.md), split into
Cinder's legacy shape. It records no attachment and does not change the
volume status:

```json
{
  "connection_info": {
    "driver_volume_type": "sandstack",
    "data": {
      "volume_id": "<volume_id>",
      "access_mode": "rw",
      "qos_specs": null,
      "encrypted": false,
      "cacheable": false,
      "enforce_multipath": false
    },
    "enforce_multipath": false
  }
}
```

`qos_specs` is `null` unless the volume's type has an associated QoS spec
whose consumer is `front-end` or `both` (see [QoS specs](volume-administration.md#qos-specs)).
Then it holds that spec's keys, with each `<option>_per_gb` replaced by
`<option>` set to the larger of `<option>_per_gb_min` (default 0) and
`<option>_per_gb` times the volume size in GB, capped by `<option>_max`,
for the six read, write, and total IOPS and bytes options. The three values
are parsed as Python `int()` strings, so a sign, surrounding whitespace, and
underscores between digits are accepted. Any other value, such as `5.0`, fails
`os-initialize_connection` with Cinder's generic 500 body, attachment create
with `500` `Unable to create attachment for volume.`, and attachment update
with `500` `Unable to update the attachment.` Both leave the attachment in
`error_attaching` without new connection info, record a [user
message](volume-messages.md), and do not move the volume to `attaching`.
See the [Cinder attachment failure].

Both `enforce_multipath` keys copy the connector value and default to
`false`. A volume in `maintenance` returns `400` with `Invalid volume: The
volume connection cannot be initialized in maintenance mode.` A string
connector passes the schema but returns `500`, as Cinder fails reading
it. See the [Cinder connection controllers], [Cinder connection schemas],
[Cinder connection requests], and [Cinder connection info].

`os-terminate_connection` returns `202` and then acts as `os-unreserve`.
A volume attached by Nova returns `409` with `ConflictNovaUsingAttachment:
Detach volume from instance {server_id} using the Compute API`. See the
[Cinder attachment deletion check].


[Nova attachments](compute.md#attach-and-detach-a-cinder-volume) and
`os-attach` attachments share one attachment per volume:

- Nova cannot attach a volume that is `attaching`, `detaching`, or
  attached through `os-attach`, and returns `409`.
- Nova does not list, show, or detach an `os-attach` attachment, even when
  `instance_uuid` names one of its servers. The server's
  `os-extended-volumes:volumes_attached` omits it, and server deletion
  leaves it in place.
- `os-attach` with the `instance_uuid` of a Nova attachment of the same
  volume returns `202` and keeps the Nova attachment.
- `os-begin_detaching` and `os-roll_detaching` work on Nova-attached
  volumes. A Nova detach of a `detaching` volume returns `400`, as Nova
  fails its own `os-begin_detaching` call.
- `os-reserve` on a Nova-attached volume returns `400`.

## Errors

| Request | Status |
| --- | --- |
| `os-attach` that is not an object, a non-UUID `instance_uuid`, an empty, non-string, or over-255-character `mountpoint`, a non-string or over-255-character `host_name`, a `mode` other than `rw` or `ro`, a missing `mountpoint`, neither `instance_uuid` nor `host_name`, or an extra field | `400` |
| `os-detach` that is neither an object nor `null`, a non-UUID `attachment_id`, or an extra field | `400` |
| `rw` attach of a read-only volume | `400` |
| State errors described above | `400` |
| `os-attach` on a volume in a refused state, or `os-detach` while an operation is pending on the volume | `400` |
| `os-initialize_connection` or `os-terminate_connection` without `connector`, with a `connector` of another type, or with an extra field | `400` |
| `os-detach` or `os-terminate_connection` of a Nova attachment, or `os-detach` of an unknown `attachment_id` | `409` |
| Unknown volume or another project's volume | `404` |

Validation messages follow Cinder's format, for example `Invalid input
for field/attribute os-attach. Value: {'mountpoint': '/dev/vdb'}.
{'mountpoint': '/dev/vdb'} is not valid under any of the given schemas`.
They use the jsonschema 4.26.0 wording from the [OpenStack dependency
constraints], such as `'' should be non-empty`, and report the first
failing check in schema order. See the [Cinder schema error format].

`os-detach` works in any other status, as Cinder has no status rule for it:
with an attachment the status follows the remaining attachments, and without
one the volume becomes `available`. See [Cinder detach completion].

Upstream Cinder would also attach and detach while an operation is
pending. SandStack rejects both, because its pending provisioning, extension, backup, restore, and revert
completions would otherwise overwrite the status. Attach returns `Invalid
volume: Volume status must be available or attaching to attach, but the
status is {status}.` Detach in `creating`, `downloading`, `extending`,
`backing-up`, `restoring`, `restoring-backup`, or `reverting` returns `400`
`Invalid volume: Volume status must be in-use or detaching to detach, but
the status is {status}.` with an attachment, or `available or attaching`
without one. A migrating volume accepts `os-attach` while `in-use`, even
with multiattach off, so that a migration can move several attachments.

The [volume fault control](volume.md#inject-and-clear-a-volume-fault)
returns `409` for `attaching` and `detaching` volumes. A
[sandbox reset](reset.md) removes all attachments.

## Verification

Application tests cover the reserve, attach, detaching, and detach
transitions, timestamps, admin metadata, read-only mode, repeated
attachments, host name cleanup, unknown and mismatched attachment IDs,
fault-control conflicts, and the separation from Nova attachments.
Gophercloud tests run the full reserve-to-detach flow, check the volume
detail attachment, and exercise read-only attach and the Nova interaction
through `volumeattach`. Raw HTTP tests check validation messages, `404`
for unknown and foreign volumes, state errors, the `ro` and `rw` modes,
`null` attachment fields, the `409` fault, and the connection actions. These checks are derived
from the Cinder source above and run against SandStack without a
reference OpenStack deployment.

[Cinder attach checks]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L1402-L1488
[Cinder attach action controllers]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_actions.py#L52-L156
[Cinder attach action schemas]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volume_actions.py#L28-L105
[Gophercloud attach actions]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L314-L421
[Cinder reserve and unreserve]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L754-L797
[Cinder begin and roll back detaching]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L799-L830
[Cinder attach request]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L832-L864
[Cinder read-only attach check]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L847-L854
[Cinder detach request]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L866-L884
[Cinder connection controllers]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_actions.py#L158-L197
[Cinder connection schemas]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volume_actions.py#L195-L226
[Cinder connection requests]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L886-L934
[Cinder connection info]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L1849-L2019
[Cinder attachment deletion check]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L2591-L2664
[Cinder attach completion]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/manager.py#L1403-L1488
[Cinder detach completion]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/manager.py#L1490-L1575
[Cinder attach mode metadata]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/objects/volume.py#L586-L614
[Cinder host name cleanup]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/volume_utils.py#L1291-L1301
[Cinder attachment view]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/volumes.py#L106-L132
[Cinder UUID format]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L166-L168
[Cinder schema error format]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L439-L453
[Cinder attach mode error]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L185-L187
[Cinder attach and detach checks]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L799-L884
[Cinder conflict error]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L1112-L1116
[Cinder RPC exception modules]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/rpc.py#L52-L54
[Cinder invalid request handling]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L603-L605
[Cinder fault wrapper]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/middleware/fault.py#L45-L79
[OpenStack dependency constraints]: https://github.com/openstack/requirements/blob/5f6b132b62b19dd600725c288d5f59986e0170ee/upper-constraints.txt#L537
[Cinder attachment failure]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L4983-L4997
