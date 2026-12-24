# Compute volume proxies

[Compute sandbox](compute.md)

Nova sends these calls to the Block Storage service with the caller's
token, so [volume](volume.md) policy, quotas, and states apply after the
Nova policy check. Use the Block Storage API for new code.

| Path | Methods | Nova policy, `os_compute_api:os-volumes:` |
| --- | --- | --- |
| `/os-volumes`, `/os-volumes/detail` | `GET` | `list`, `detail` |
| `/os-volumes` | `POST` | `create` |
| `/os-volumes/{id}` | `GET`, `DELETE` | `show`, `delete` |
| `/os-snapshots`, `/os-snapshots/detail` | `GET` | `snapshots:list`, `snapshots:detail` |
| `/os-snapshots` | `POST` | `snapshots:create` |
| `/os-snapshots/{id}` | `GET`, `DELETE` | `snapshots:show`, `snapshots:delete` |

Reads need `project_reader_or_admin` and writes `project_member_or_admin`
by default. From 2.36 the routes return `404`, though a `POST` body that is
not JSON still gets `400` first, as in [Nova request handling].

[Nova request handling]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L527-L565

The lists take `limit` and `offset` and return at most 1000 items. A
volume lists only its first attachment, or one empty object. Creating
returns `200`; deleting returns `202`.

A Block Storage failure answers as Nova translates it:

| Call | Failure | Response |
| --- | --- | --- |
| Show or delete a missing item | `404` | `404`, `Volume {id} could not be found.` or `Snapshot {id} could not be found.` |
| Create or delete a volume | `400` | `400`, `Invalid input received: ...` |
| Create a volume over quota | `413` | `403` |
| Create a volume of an unknown type | `404` | `500` |
| Create a snapshot over quota | `413` | `403`, `Quota exceeded for resources: snapshots` |
| Create or delete a snapshot | `400`, or `404` on create | `500` |

A Block Storage `403` stays `403`; other failures are `500`.

## Volume boot path

`/os-volumes_boot` serves the server list, create, show, update, and delete
calls under another name. Its `action` accepts only `confirmResize`,
`revertResize`, `reboot`, `resize`, `rebuild`, `createImage`, `os-start`,
`os-stop`, and `trigger_crash_dump`; others return `400`
`There is no such action: {name}`.

From 2.103, these calls return `404` `The resource could not be found.` A body
that is not JSON, or an action body without exactly one key, is still `400`,
as is an action outside the list above.

## Assisted volume snapshots

Block Storage drivers call `POST /os-assisted-volume-snapshots` and
`DELETE /os-assisted-volume-snapshots/{id}?delete_info={json}`, at every
microversion. Both need `service_or_admin` by default.

The `volume_id` must be attached to a server in any project, and that server
must have a host and no task; otherwise the response is `400`. A server that
is still building has no host and answers `Instance {id} is not ready`. A
delete with
`merge_target_file` also needs an active server. Create returns `200` with
`create_info.id`, or `null`, and delete returns `204`. SandStack has no
compute host, so neither call changes a snapshot.

A volume attached to several servers is refused, as in Nova: creating answers
`400` with `Block Device Mapping {id} is a multi-attach volume and is not
valid for this operation.` and deleting answers `500`. See the
[Nova volume mapping lookup].

See the [Nova assisted snapshot controller] and [Nova compute API].

See the [Nova volume proxy], [Nova snapshot proxy], [Nova volume boot
controller], [Nova volume client], [Nova volume policies], and [python-cinderclient errors].

[Nova volume proxy]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volumes.py
[Nova snapshot proxy]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/snapshots.py
[Nova volume boot controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volumes_boot.py
[Nova volume client]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/volume/cinder.py
[Nova volume policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/volumes.py
[python-cinderclient errors]: https://github.com/openstack/python-cinderclient/blob/4ffbbc8de8471c1c87e94fae33bd6c56b89f0ae3/cinderclient/exceptions.py#L125-L321
[Nova assisted snapshot controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/assisted_volume_snapshots.py
[Nova volume mapping lookup]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/block_device.py#L310-L320
[Nova compute API]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6121-L6169
