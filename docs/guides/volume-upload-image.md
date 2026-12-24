# Upload a volume to an image

[Block Storage sandbox](volume.md)

Use the project token and endpoint from the [Block Storage
sandbox](volume.md) to upload an `available` volume into a new Glance
image. Read the image through the [Image sandbox](image.md).

## Upload a volume

Use `volumes.UploadImage` in Gophercloud v2.15.0 with
`volumes.UploadImageOpts`. It sends `POST /volumes/{volume_id}/action` with
an `os-volume_upload_image` object. At microversion 3.0 the object accepts:

- `image_name`, required, a string of 1 to 255 characters.
- `force`, a JSON boolean or one of Cinder's boolean strings such as
  `"true"` or `"off"`.
- `disk_format`, one of `raw`, `vmdk`, `vdi`, `qcow2`, `vhd`, `vhdx`, or
  `ploop`. The default is `raw`.
- `container_format`, a string of up to 255 characters or `null`. The
  default is `bare`.

Below microversion 3.1, Cinder's schema rejects `visibility`, `protected`,
and any other field with `400`. Leave `Visibility` and `Protected` unset in
`UploadImageOpts` there. See the [Cinder upload action], [Cinder upload
schema], and [Gophercloud upload options].

### Visibility and protection at microversion 3.1

From microversion 3.1 the object also accepts:

- `visibility`, one of `community`, `public`, `private`, or `shared`. The
  default is `private`.
- `protected`, a JSON boolean or one of Cinder's boolean strings. The
  default is `false`.

Set `ServiceClient.Microversion` to `3.1` or later and fill `Visibility`
and `Protected` in `UploadImageOpts`. Cinder sends both values to Glance,
so the new image and the response carry them. `visibility: public` checks
`volume_extension:volume_actions:upload_public`, an admin-only rule, after
the volume lookup and before the volume state check. A project member
receives `403` with `Policy doesn't allow
volume_extension:volume_actions:upload_public to be performed.` and no
image is created. An admin token passes the rule and uploads a public
image. An unknown volume still returns `404` first. See the
[Cinder 3.1 upload parameters], [Cinder 3.1 upload schema], [Cinder upload
public policy], and [Cinder policy fault].

Select 3.1 or later as described in [Microversions](volume.md#microversions).
This behavior follows Cinder `e44a02bac805e89eacaf0cf0c0837396c1d94f75`.

The response is `202` with an `os-volume_upload_image` object:

| Field | Value |
| --- | --- |
| `id`, `size`, `display_description` | The volume's ID, size in GiB, and description |
| `updated_at` | The volume's update timestamp before the upload |
| `status` | `uploading` |
| `volume_type` | The volume type object |
| `image_id`, `image_name` | The new image's ID and name |
| `container_format`, `disk_format` | The image's formats |
| `protected`, `visibility` | The image's values: `false` and `shared` below 3.1, the requested or default values from 3.1 |

Cinder adds `protected` and `visibility` from the image that Glance
returns, so they appear below 3.1 as well. The `volume_type` object has `id`,
`name`, `description`, `is_public`, `extra_specs`, `qos_specs_id`
(the type's associated QoS spec, or `null`), `deleted` (`false`), and `deleted_at` (`null`).
`extra_specs` holds every extra spec of the type, whichever role sends the
request. Cinder loads the type without its project access list and QoS
spec, so `projects` and `qos_specs` are absent. See the [Cinder upload
response] and [Cinder volume type loading]. Gophercloud
v2.15.0 reads the type description from `display_description`, so
`VolumeImage.VolumeType.Description` stays empty. See [Cinder copy volume
to image], [Cinder Glance translation], and the [Cinder volume type
object].

### Volume state

Cinder's `enable_force_upload` option defaults to `false`, and Cinder then
ignores `force`. The volume must be `available` even with `force: true`.
An `in-use` or other volume returns `400` with `Invalid volume: Volume
{volume_id} status must be available`. See the [Cinder force upload
option] and [Cinder copy volume to image].

Cinder moves the volume to `uploading` and its volume manager restores
`available` after the upload. SandStack completes the upload before it
answers, as it does for [image-backed server
snapshots](compute-snapshots.md#wait-for-the-snapshot). The next volume
read reports `available` with a new `updated_at`, and the transient
`uploading` status is not visible. SandStack has no hold control for
uploads. See the [Cinder upload manager].

## The Glance image

Cinder creates a `queued` image owned by the volume's project with the
requested name and formats. Below microversion 3.1 Cinder sends no
visibility, so Glance makes the image `shared` and not protected. From 3.1
the image has the requested `visibility` and `protected` values, `private`
and not protected by default. Both have `min_disk` and `min_ram` `0`. The image has no members until its owner
[adds them](image-members.md). See the [Glance image defaults]. Cinder copies the volume's
image metadata into the image properties except the Glance core
properties and reserved namespaces. The added properties are therefore
the source image's custom properties and keys added with
[`os-set_image_metadata`](volume-sources.md#set-and-remove-volume-image-metadata).
See [Cinder image metadata merge], [Cinder core properties], and [Cinder
reserved namespaces]. For an encrypted volume the properties also carry
`cinder_encryption_key_id` and `cinder_encryption_key_deletion_policy`
`on_image_deletion`. See [volume
encryption](volume-administration.md#encrypted-volumes).

The image is `active` when the response arrives. Its bytes follow the
[server snapshot](compute-snapshots.md#image-backed-servers) model: a
volume created from a Glance image, or from a snapshot or clone of such a
volume, uploads the source image's current bytes, size, and checksum. A
blank volume, or one whose source image was deleted, uploads empty data
with size `0` and the MD5 of empty data. Cinder uploads the volume's
contents, converted to `disk_format`. SandStack does not store volume
contents, so it does not model that conversion or the volume's full
size. See [Cinder upload volume].

### Formats that Glance rejects

Cinder sends `disk_format` and `container_format` to Glance, which checks
them against its configured lists. Glance defaults to the container
formats `ami`, `ari`, `aki`, `bare`, `ovf`, `ova`, `docker`,
`compressed`, and `luks` and the disk formats `ami`, `ari`, `aki`, `vhd`, `vhdx`,
`vmdk`, `raw`, `qcow2`, `vdi`, `iso`, and `ploop`, so every disk format
that Cinder accepts reaches an active image. Glance rejects an empty or
unknown `container_format`, and `luks` without the `os_encrypt_*` properties.
Cinder restores the volume status and returns
`400`. SandStack creates no image and leaves the volume unchanged. See the
[Glance format defaults] and the [Glance format schema].

### Values that Glance rejects

Glance also checks the [image properties and name](image-properties.md):

- Four-byte characters such as emoji, and more than 128 properties.
- The `os_encrypt_*` properties copied from the volume's source image.
- An encrypted volume's image that is not `private`. Below 3.1 Cinder sends no
  visibility, so every upload of an encrypted volume is refused.

Cinder returns `400` for each of them, restores the volume status, and leaves
no image. SandStack returns Glance's message without the text that
python-glanceclient adds. See the [Cinder upload errors].

### Compressed container format

Glance accepts `compressed`, but Cinder's `allow_compression_on_image_upload`
option defaults to `false`. Cinder checks it after Glance creates the
image, restores the volume status, and returns `400` with `Image
compression upload disallowed, but container_format is compressed`. Cinder
does not delete the image, so a `queued` image with the requested name and
formats remains in the volume's project. SandStack keeps that image and
leaves the volume unchanged. See [Cinder copy volume to image] and the
[Cinder compression option].

With `container_format` `null`, Glance creates the image without a
container format. The upload then fails because Glance requires both
formats before it accepts data, and Cinder's volume manager deletes the
queued image. SandStack answers `202` with `container_format` `null`,
deletes the image, and leaves the volume `available`. See the [Glance
format requirement] and [Cinder image cleanup].

The failed upload records a [user message](volume.md) for the volume with
`user_message` `copy volume to image:Failed to upload volume to image at
backend.`. See the [Cinder upload failure].

## Errors

| Request | Status |
| --- | --- |
| Missing or `null` action object, missing, empty, or non-string `image_name`, invalid `force`, unknown or `null` `disk_format`, a `container_format` longer than 255 characters, or another field | `400` |
| `visibility` or `protected` below 3.1 | `400` |
| From 3.1, an unknown or `null` `visibility` or an invalid `protected` | `400` |
| From 3.1, `visibility` `public` | `403` `forbidden` |
| `container_format` or another value that Glance rejects | `400` |
| `container_format` `compressed` | `400`, with a `queued` image left behind |
| Volume not `available` | `400` |
| Unknown volume or another project's volume | `404` |

The checks run in this order: request schema, volume lookup, an encrypted
volume's `raw` and `bare` formats, the public visibility policy, volume state, the Glance formats, then the compression
check. A rejected request
leaves the volume unchanged and, except for `compressed`, creates no image.
Cinder applies no quota to uploads, and the Glance storage quota is
unlimited by default, so SandStack has no quota error for this action. See
the [Glance storage quota].

A [sandbox reset](reset.md) removes uploaded images.

## Omissions

SandStack does not model `enable_force_upload`, `allow_compression_on_image_upload`, or the Glance `saving` status. Cinder's `volume_type` object also has
`created_at` and `updated_at`. SandStack does not store type timestamps, so it
omits both keys. The rejection message for Glance formats is not Glance's
wording. These values have not been
checked against a reference deployment.

## Verification

Run `go test ./internal/app/volume -run UploadImage -count=1` and
`go test ./internal/api/server -run 'UploadImage|UploadsCinder' -count=1`.
The application tests check the active image, data copied from an image
volume, the deleted image without a container format, the state checks
with and without `force`, the Glance format lists, `vhdx` and `ploop`
uploads, and the `queued` image that a `compressed` upload leaves. The Gophercloud
test uploads a volume created from the fixture image, reads the image
and its bytes through Glance, uploads a blank volume, and checks the
rejected forced upload of an attached volume. Raw HTTP checks the
request validation, the `400` and `404` cases, the `202` response
fields and `volume_type` object, `vhdx` and `ploop` uploads, the
compression rejection and its `queued` image, the deleted image after a
`null` container format, and reset, all against the pinned Cinder and Glance
sources. `go test ./internal/api/server -run CinderCrossProjectWire
-count=1` uploads a volume owned by an [additional
fixture](identity.md#additional-identities) project over raw HTTP and reads
the `shared` image that project owns.

`go test ./internal/app/volume -run 'UploadImage(Passes|Without)' -count=1`
checks that the requested visibility and protection reach the Glance
image and that an unset visibility keeps `shared`. `go test
./internal/api/server -run 'UploadImageVisibilityWire|VisibilityAtMicroversion31'
-count=1` covers the API. The Gophercloud test uploads with `Visibility`
`community` and `Protected` at 3.1, reads the image through Glance, checks the `private` default, and
checks the rejected public upload and the rejected 3.0 request. Raw HTTP
checks the 3.0 schema rejections, the 3.1 schema rejections, the `404`
before the `403` policy refusal, the `403` before the state check, the
negotiated version header, the response fields, and the image values.
These are source-backed checks against Cinder
`e44a02bac805e89eacaf0cf0c0837396c1d94f75`.

[Cinder upload action]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/contrib/volume_actions.py#L199-L269
[Cinder upload errors]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/volume_actions.py#L254-L268
[Cinder upload schema]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/schemas/volume_actions.py#L162-L192
[Gophercloud upload options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L538-L585
[Cinder copy volume to image]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/volume/api.py#L1483-L1552
[Cinder Glance translation]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/image/glance.py#L525-L638
[Cinder upload response]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L1534-L1543
[Cinder volume type loading]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/objects/volume.py#L305-L313
[Cinder volume type object]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/objects/volume_type.py#L43-L53
[Cinder force upload option]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/volume/api.py#L74-L80
[Cinder upload manager]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/volume/manager.py#L1752-L1803
[Cinder image metadata merge]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/volume/api.py#L1457-L1481
[Cinder core properties]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/image/glance.py#L81-L87
[Cinder reserved namespaces]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/image/image_utils.py#L1466-L1499
[Cinder upload volume]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/image/image_utils.py#L1161-L1239
[Glance image defaults]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/domain/__init__.py#L71-L94
[Glance format defaults]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/config.py#L93-L107
[Glance format schema]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1955-L1964
[Glance format requirement]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/domain/__init__.py#L159-L171
[Glance storage quota]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/config.py#L471-L495
[Cinder compression option]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/common/config.py#L227-L230
[Cinder upload failure]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L1752-L1803
[Cinder image cleanup]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/volume/manager.py#L1784-L1819
[Cinder 3.1 upload parameters]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_actions.py#L199-L269
[Cinder 3.1 upload schema]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volume_actions.py#L187-L192
[Cinder upload public policy]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/volume_actions.py#L197-L207
[Cinder policy fault]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L598-L600
