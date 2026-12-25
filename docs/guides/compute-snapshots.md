# Snapshot servers in the Compute sandbox

[Compute sandbox](compute.md)

Use Nova v2.1 `createImage` to snapshot a server into a Glance image,
wait until the image is `active`, and boot a new server from it. Start
with a server from [Boot and delete servers](compute-servers.md).

## Create a snapshot image

Use `servers.CreateImage` with `servers.CreateImageOpts` in Gophercloud
v2.15.0. It sends `POST /servers/{server_id}/action` with a
`createImage` object. `name` is required and follows the same rules as a
[rename](compute.md#rename-a-server). `metadata` is optional and follows
the [metadata rules](compute-metadata.md). Other fields return `400`. See
the [Nova createImage schema] and [Gophercloud createImage].

The action URL decodes the server ID once in both base and
project-prefixed URLs. An equivalent encoded UUID snapshots the same
server; double-encoded text retains its literal percent sequence and
returns `404`. Percent sequences in JSON names and metadata values stay
literal. See [URI equivalence] and [URI decoding].

Nova v2.1 answers `202` with an empty body, the bare response's
`Content-Type` `text/html; charset=UTF-8`, and a `Location` header that
points to the image under the catalog's Glance endpoint, such as
`http://127.0.0.1:8080/image/images/{image_id}`. From microversion 2.45
the response is `202` with `{"image_id": "..."}` and no `Location`; see
[CreateImage response](compute-microversion-changes.md#createimage-response).
`ExtractImageID` reads the last segment of `Location` below 2.45 and the
body from 2.45. See the [Nova createImage handler]
and [Nova image URL].

Nova records a `createImage` [server action](compute-actions.md).

### Rejected requests

| Condition | Status |
| --- | --- |
| Unknown server | `404` |
| More than 128 `metadata` items | `403` with `Image metadata limit exceeded` |
| Server not `ACTIVE`, `SHUTOFF`, `PAUSED`, or `SUSPENDED` | `409` |
| Another snapshot pending on the server | `409` |

The state conflicts use Nova's message `Cannot 'createImage' instance
{server_id} while it is in vm_state {state}`, with `building` or `error`,
or `task_state image_snapshot_pending`. Nova does not check the server
lock for snapshots, so a locked server can be snapshotted. A rejected
request creates no image and records no action. See the [Nova metadata
quota check], [Nova snapshot state check], and [Nova state conflict].

A volume-backed server takes one Cinder snapshot per attached volume, also of
one whose Cinder attachment was [removed behind Nova's
back](volume-attachments.md). When
the snapshot quota cannot hold them all, the request returns `403`
`Quota exceeded for resources: snapshots` and takes none. A `gigabytes` quota
reached partway returns the same fault and keeps the snapshots already taken.
See the [Nova volume-backed snapshot] and [Nova Cinder quota translation].

For a volume-backed server, an attached volume that is neither `available`
nor `in-use` returns `400` `Invalid input received: Invalid volume: Volume
{volume_id} status must be available, in-use, but current status is:
{status}. (HTTP 400) (Request-ID: {request_id})`, the [Cinder snapshot
check](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L998-L1011)
that Nova relays.

A mapped volume that Cinder deleted, or one whose private volume type the
project can no longer access, returns `500` with `<class
'nova.exception.VolumeNotFound'>`, as [Nova unexpected errors] report the
[Cinder client translation](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/volume/cinder.py#L586-L594).

### Images that require a quiet guest

The boot image property `os_require_quiesce` asks Nova to freeze the guest's
filesystems for a snapshot, and libvirt does so only with
`hw_qemu_guest_agent`. Without that property:

- `createImage` of an `ACTIVE` volume-backed server returns `400` `QEMU guest
  agent is not enabled`, takes no snapshot and records no action.
- `createImage` and `createBackup` of an image-backed server that is not shut
  down return `202`. The image is then deleted and the server's fault has the
  same text. Only the event of `createBackup` fails, and no backup is rotated.

Other servers are copied without a freeze, and shelving powers the guest off
first. See the [Nova volume quiesce] and [Nova live snapshot].

[Nova volume quiesce]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3697-L3713
[Nova live snapshot]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L3558-L3568

### Images that Glance refuses

Glance applies its [create checks](image-properties.md) to the image that Nova
requests: four-byte characters such as emoji in a `metadata` value or a
`backup_type`, the 128 properties, and the `os_encrypt_*` rules. Nova itself
refuses such characters in a name. A snapshot of a server whose boot image has
`os_encrypt_*` properties is refused, because Nova sends it without formats,
or as `bare` with `raw` for a volume-backed server.

| Action | Glance `400` | More than 128 properties |
| --- | --- | --- |
| `createImage` | `400` with Glance's message | `500` with `<class 'glanceclient.exc.HTTPOverLimit'>` |
| `createBackup`, `shelve` | `500` with `<class 'nova.exception.Invalid'>` | `500` with `<class 'glanceclient.exc.HTTPOverLimit'>` |

The properties include the inherited ones and those that Nova adds. The
request creates no image. `createImage` and `createBackup` leave the server
unchanged, but a volume-backed `createImage` keeps the volume snapshots it
took and its action record. [Shelve](compute-shelve.md#rejected-shelve-requests)
leaves the server with its task. SandStack omits the text that
python-glanceclient adds around Glance's message. See the [Nova image request
errors], [Nova createImage errors], and [Nova unexpected errors].

### Metadata named like an image field

Nova sends the properties and the image's own fields in one flat Glance
request, so some `metadata` keys do not become properties. The same applies to
`createBackup`. See the [Nova image conversion], [glanceclient image create]
and [Glance create request].

| Key | Result |
| --- | --- |
| `name`, `visibility`, `backend`, `os_hash_algo`, `os_hash_value` | Ignored |
| `kernel_id`, `ramdisk_id` with an empty value or `none` | Left out |
| `id` | Becomes the image ID; a taken ID returns `500` `glanceclient.exc.HTTPConflict` |
| `disk_format`, `container_format` | Shown until the snapshot completes; a volume-backed image returns `400` for any `disk_format` but `raw` |
| `owner` | `403` for another project, unless the caller is an administrator |
| `instance_owner` | `403`, because Nova adds that project as a member and a private image has none; the image stays `queued`. Ignored for another project's server |
| `status`, `checksum`, `created_at`, `updated_at`, `direct_url`, `file`, `schema`, `stores` | `403` as read-only |
| `deleted`, `deleted_at`, and keys starting with `os_glance` | `403` as reserved |
| `min_ram`, `min_disk`, `size`, `virtual_size`, `protected`, `os_hidden`, `tags`, `locations`, `self`, or an invalid `id`, `status` or format | `500` `TypeError`, because the text does not fit the image schema |

The `403` message is Glance's own. A trailing newline in the image name is
removed, as [Nova name normalization] does.

[Nova image conversion]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/image/glance.py#L856-L891
[glanceclient image create]: https://github.com/openstack/python-glanceclient/blob/616dbd4bba8b36100dae6e3307426376af814d2b/glanceclient/v2/images.py#L423-L436
[Glance create request]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L1594-L1638
[Nova name normalization]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/common.py#L480-L488

## Another project's server

The snapshot or backup of another project's server, such as one taken by an
administrator, belongs to the caller's project. Its visibility is `shared`
and the server's project is added as a `pending` member. The image made by
shelving such a server is shared the same way. Backup rotation counts
the backups that the caller lists in Glance: every project's for an
administrator, otherwise its own project's and the images shared with it that
it accepted. See the [Nova snapshot metadata] and [Nova
image sharing].

## Image-backed servers

Nova creates a `queued` private image owned by the project with these
properties:

- `instance_uuid`, `user_id` of the token's user, and `image_type`
  `snapshot`.
- `base_image_ref`, the boot image ID. A server booted from a snapshot
  keeps the original `base_image_ref` until a rebuild, resize, cold
  migration, or shelve [sets it](compute-rescue.md#rescue-image-lookup) to
  the server's current image.
- The boot image's other properties, except `cache_in_nova`,
  `bittorrent`, the `cinder_encryption_*` and `img_signature*` keys, and
  keys starting with `os_glance`.
- `owner_user_name`, `owner_project_name`, and `boot_roles`, the user
  name, project name, and comma-separated role names of the token that
  created the server. Renaming the user or rebuilding the server leaves
  them unchanged. Roles keep the token's order. See the [Nova owner
  names], [Nova boot roles], and [Nova image properties from system
  metadata].
- The request `metadata`, which overrides the properties above, except for
  [image field names](#metadata-named-like-an-image-field).

[Backup](compute-actions.md) and shelve images carry the same properties.
If the boot image itself has one of the three owner properties, the
server's own value wins. Nova reads both from unordered rows, so its result
can differ, most likely after a rebuild from such an image.

`min_ram` comes from the boot image. `min_disk` is the larger of the
boot image's `min_disk` and the root disk of the server's own copy of its
flavor. Nova reads these
values from what it recorded when it built the server. See the [Nova
snapshot API], [Nova snapshot image creation], [Nova system metadata
mapping], and [Nova inherited properties].

When the snapshot completes, the image becomes `active` with
`container_format` `bare` or the boot image's container format,
`disk_format` `qcow2`, the boot image's bytes, size, and checksum, and the
libvirt driver properties `image_location` `snapshot`, `image_state`
`available`, and `owner_id`. If the boot image was deleted, the image has
no bytes. See the [libvirt snapshot metadata].

### Wait for the snapshot

SandStack completes an image-backed snapshot before it answers, as it does
for [builds](compute-servers.md#wait-for-the-server). The first
`images.Get` reports `active`. Nova snapshots asynchronously.

To observe a pending snapshot, hold snapshots started afterwards with the
dedicated admin token, then complete or fail each one.

```sh
controls="http://127.0.0.1:8080/_sandstack/compute"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$controls/hold-images"
# Snapshot the server with the Compute API, then:
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" \
  "$controls/servers/${server_id}/complete-image"
```

While held, the image is `queued` without formats, except for a
[backup](compute.md#back-up-a-server), and the server
reports `OS-EXT-STS:task_state` `image_snapshot_pending`. Another
`createImage`, `os-stop`, `os-start`, `reboot`, `pause`, `unpause`,
`suspend`, or `resume` returns `409`. `complete-image` activates the
image and clears the task state. `fail-image` deletes the image and
clears the task state, as Nova's compute manager does when the snapshot
fails. It also records a `500` [fault](compute-faults.md#fault-fields-and-history)
and leaves the server's status unchanged. Deleting the server or resetting its
state deletes the pending image, and a reset records a fault too. See [Action
events](compute-actions.md#action-events) for the action's result. Each control
returns `204`, `409` when the server has no pending snapshot, and `404`
for an unknown server. Send `DELETE` to `hold-images` to complete later
snapshots immediately again. See the [Nova snapshot manager] and [Nova
image cleanup].

The `complete-image` and `fail-image` control URLs decode their server
ID once. Escaped unreserved characters select the same server, while a
double-escaped or unknown ID returns `404`. Missing, incorrect, or
repeated admin headers receive `401` and leave the queued image and
pending server task unchanged.

## Volume-backed servers

For a server that [boots from a volume](compute-servers.md#boot-from-a-volume),
Nova forces a Cinder snapshot of each attached volume, starting with the
root volume. The server's swap and ephemeral disks come first in the
mapping, without a snapshot. Each snapshot is named `snapshot for {image name}`, takes the
volume's description, and stays `creating` until its
[Cinder control](volume-snapshots.md) completes it. Nova does not wait
for the snapshots. See the [Nova volume-backed snapshot].

The Glance image is `active` at once with size `0`, `disk_format` `raw`,
`container_format` `bare`, and the checksum of empty data, because Nova
activates it with an empty upload. Its properties are the inherited boot
properties with an empty `base_image_ref`, the three owner properties, the
request `metadata`,
`root_device_name` of the server's root disk, `bdm_v2` `True`, and
`block_device_mapping`, a JSON array with one item per local disk and
snapshot. Nova does
not add `instance_uuid`, `user_id`, or `image_type` to this image. See the
[Nova empty image activation].

A local disk item has `source_type` `blank`, `destination_type` `local`,
`device_name`, `volume_size` in MiB for swap and GiB otherwise, and
`guest_format` `swap` for swap. Each snapshot item has `source_type` `snapshot`,
`destination_type` `volume`, `snapshot_id`, `device_name`, `volume_size`
from the volume, `boot_index` `0` and the server's
`delete_on_termination` for the root volume. Other volumes keep the
`boot_index` and flag from their boot item, or `null` and the flag given
on attach. Nova writes the remaining block device fields as `null`.
Each item keeps its boot item's `disk_bus` and `device_type`. Only a local disk
item keeps its `tag` and `guest_format`, which Nova does not copy to a snapshot
item. `disk_bus` is the bus the [device
name](compute-servers.md#device-names) used. Without a type, SandStack sets `device_type` `disk`, the values
the libvirt driver records. A swap disk added by a resize has no `device_name` or
`disk_bus`. SandStack orders the keys alphabetically. Nova's key
order varies. These values have not been checked against a reference
deployment. See the [Nova snapshot mapping] and [Nova block device
fields].

## Boot from the snapshot

Wait with `images.Get` until the image is `active`, then pass its ID as
`ImageRef` to `servers.Create`. A server booted from an image-backed
snapshot reports the snapshot as its image, and its own snapshots inherit
the snapshot's properties. A volume-backed snapshot image boots a
volume-backed server from its [block device
mappings](compute-servers.md#images-with-block-device-mappings).
Glance shows additional properties as top-level image fields, which
Gophercloud reads into `Image.Properties`. See the [Glance image view].

[Reset the sandbox](reset.md) removes snapshot images and stops holding
snapshots.

## Omissions

A `location` metadata key is stored as a property, where Nova asks Glance to
register that URL as the image's data.

SandStack does not model the compute task states after
`image_snapshot_pending` (`image_snapshot`, `image_pending_upload`, and
`image_uploading`), the Glance `saving` status, or quiescing.

## Verification

Run `go test ./internal/api/server -run 'Snapshot|CreateImage' -count=1`
and `go test ./internal/app/compute -run 'TestServersSuite/.*Image' -count=1`.
The Gophercloud tests snapshot an image-backed server, wait with
`images.Get`, check the image fields and properties and the
`createImage` action, boot a server from the snapshot, and delete both
servers and the image. They also snapshot a volume-backed server and
check the image, the `block_device_mapping`, the Cinder snapshot, and the
rejected boot. Raw HTTP checks the `202` response with its empty body and
`Location`, the action record, the `400`, `403`, `404`, and `409` cases,
and the hold controls before and after each outcome. The application
tests check inherited and non-inheritable properties, the state checks
and quota, the locked server, pending snapshot cleanup, and the volume
mapping against the pinned Nova source.

Encoded completion-control tests use Gophercloud server and image reads
to observe both outcomes. They check the queued image and pending task
before completion, active-image or removed-image results afterwards,
and `409` on further completion attempts. Rejected admin headers and
double-escaped IDs preserve both pending responses. These checks exercise
SandStack's own completion API.

Encoded-path regressions exercise snapshot creation through Gophercloud
and both HTTP URL layouts. They check canonical source identity and
image Location, literal names and metadata values, locked-server
snapshots, pending snapshot conflicts and completion, and detail-failure
independence. They also cover authorization, double encoding, invalid
names, and server-state errors. These checks follow Nova
`d215fcbb9b1b4912938db7f1fac96b21c3876f66`, verified as the latest upstream
commit when added. They run against SandStack without a reference
OpenStack deployment.

[Nova volume-backed snapshot]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3640-L3761
[Nova Cinder quota translation]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/volume/cinder.py#L354-L368
[Nova createImage schema]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/schemas/servers.py#L484-L499
[Gophercloud createImage]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L1025-L1085
[Nova createImage handler]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L1425-L1488
[Nova image URL]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/image/glance.py#L1101-L1107
[Nova metadata quota check]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/common.py#L282-L289
[Nova snapshot state check]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L3454-L3459
[Nova state conflict]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/common.py#L330-L346
[Nova snapshot API]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L3454-L3511
[Nova snapshot image creation]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/utils.py#L1253-L1335
[Nova system metadata mapping]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/utils.py#L536-L590
[Nova inherited properties]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/utils.py#L64-L77
[libvirt snapshot metadata]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/virt/libvirt/driver.py#L3184-L3206
[Nova snapshot manager]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/manager.py#L4583-L4697
[Nova image cleanup]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/manager.py#L219-L237
[Nova volume-backed snapshot]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L3513-L3653
[Nova empty image activation]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/image/glance.py#L523-L675
[Nova snapshot mapping]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/block_device.py#L302-L313
[Nova block device fields]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/block_device.py#L51-L90
[Glance image view]: https://github.com/openstack/glance/blob/12.0.0/glance/api/v2/images.py#L736-L760
[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Nova image request errors]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/image/glance.py#L523-L547
[Nova createImage errors]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L1448-L1474
[Nova unexpected errors]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L765-L814
[Nova snapshot metadata]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L1286-L1336
[Nova image sharing]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/image/glance.py#L532-L543
[Nova owner names]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2182-L2196
[Nova boot roles]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2661-L2664
[Nova image properties from system metadata]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/utils.py#L550-L576
