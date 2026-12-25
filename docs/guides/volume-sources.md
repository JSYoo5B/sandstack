# Volume sources in the Block Storage sandbox

[Block Storage sandbox](volume.md)

Use the project-scoped Block Storage endpoint to create a volume from a
Glance image, a Cinder snapshot, or an existing Cinder volume.

## Create a volume from a Glance image

Use an `active` image that the project can see: its own image, a public
or community image, or an image another project shares with it, as
described in [Image visibility across
projects](image.md#image-visibility-across-projects). Pass its UUID as
`ImageID` in Gophercloud's `volumes.CreateOpts`, and specify the size
in GiB. Gophercloud sends `imageRef`. A raw request can also use
`image_id`. A URL that ends in the image's UUID also works, and so does
the exact name of an image in the project's image list. A name that
several images share returns `409` `Multiple matches found for '<name>',
use an ID to be more specific.` See the [Cinder image reference]. The size
must cover the image's stored bytes and its virtual size, each rounded up
to GiB, and its minimum disk size. A virtual size that does not fit
returns `Image <id> is unacceptable: Image virtual size is <n>GB and
doesn't fit in a volume of size <m>GB.` A missing or inactive image, an
undersized volume, or a request that also names a snapshot returns
`400`. See the [Cinder image source validation] and [Gophercloud volume
create options]. From microversion 3.46, an image that Compute's
`createImage` made from a volume-backed server creates the volume from
its boot snapshot instead; see [Volumes from Compute snapshot
images](volume-microversion-changes.md#volumes-from-compute-snapshot-images).

The `202` response shows the volume in `creating` state with
`bootable: "false"`. SandStack captures the image description on
acceptance. Use the [provisioning control](volume.md#create-and-provision-a-volume)
to set `available` and publish `bootable: "true"` and
`volume_image_metadata` together. The detail and detailed list expose
the source image's custom properties and its ID, name, formats,
checksum, size, and capacity minimums as strings. A re-image captures the
new image's the same way. Including the metadata in volume details takes
`volume_extension:volume_image_metadata:show`, which readers hold by
default; without it the field is omitted. User volume metadata continues to use its own `metadata`
object. Provisioning failure leaves the volume unbootable and omits the
source metadata. See the [Cinder image metadata capture] and
[Cinder volume image metadata projection].

To prepare a source with your own bytes, [upload a Glance
image](image-data.md#upload-a-queued-image-file).

### Read published volume image metadata directly

Send `POST /volumes/{volume_id}/action` with
`{"os-show_image_metadata":{}}`. This Cinder v3.0 action returns `200`
with a `metadata` object when image metadata is present. A provisioned
image-backed volume returns the same image metadata as its detail
response, even if its bootable flag was later cleared. An unknown volume
or a volume without published image metadata returns `404`. This
includes blank volumes and pending image-backed volumes, unless image
metadata was set on them. The `404` message is `Glance metadata for
volume/snapshot <id> cannot be found.` The action leaves scheduled detail failures pending. See the [Cinder show image
metadata action] and [Cinder image metadata lookup].

Use Gophercloud v2.15.0's `ServiceClient.Post` with the action URL and
`200` as the accepted response code.

### Set and remove volume image metadata

`os-set_image_metadata` takes a `metadata` object of string values under
keys of 1 to 255 letters, digits, `-`, `_`, `:`, `.`, `/`, or spaces. A
value holds up to 65535 bytes. It adds or overwrites those keys and
returns `200` with all image metadata of the volume. It works on any
volume, including a blank one, and does not change the bootable flag. It
checks `volume_extension:volume_image_metadata:set`, `volume:get`, and
`volume:update_volume_metadata`.

`os-unset_image_metadata` takes a `key` of 1 to 255 characters and
removes it, returning `200` with an empty body. A volume without that key
returns the `404` above. It checks
`volume_extension:volume_image_metadata:remove`, `volume:get`,
`volume:get_volume_metadata`, and then `volume:delete_volume_metadata`.
On a `maintenance` or `uploading` volume both actions return `400`
`Invalid volume: Updating volume metadata is not allowed for volumes in
<status> status.`, with `Deleting` for removal. Gophercloud v2.15.0 has
`volumes.SetImageMetadata`; remove a key with `ServiceClient.Post`.

The stored metadata is what volume details report. A snapshot or clone of
a bootable volume copies it, a volume created from that snapshot receives
the snapshot's copy, and a backup keeps it whether or not the volume is
bootable. Restoring a backup that has image metadata replaces the
target's, and a re-image replaces it with the new image's. For a server
created from a volume, Compute takes `min_disk` and `min_ram` from it and
keeps the other keys, apart from the image attributes and block device
mappings, as the server's image properties, which `createImage` copies to
the new image. A rebuild reads its `image_id`.
See the [Cinder image metadata actions].

## Create a volume from a snapshot

Use the [snapshot guide](volume-snapshots.md) to create an available snapshot.
Pass an `available` snapshot from the same project as `SnapshotID` in
Gophercloud's `volumes.CreateOpts`. Leave `Size` unset to inherit the
snapshot's size. A raw request can omit `size` or set it to JSON `null`.
An explicit size must be an integer in GiB at least as large as the
snapshot. An explicit volume type must be [compatible with the
source's](#volume-type-of-a-copy). A snapshot absent from the project returns `404`. A snapshot in
`creating` or `error` status, or an undersized request, returns `400`.

The `202` response contains a new volume in `creating` status. The create
response, volume detail, and detailed list expose the new volume's size
and the originating `snapshot_id`. Use the
[volume provisioning controls](volume.md#create-and-provision-a-volume) to complete
the new volume or simulate a provisioning failure. The new volume keeps
its `snapshot_id` in either outcome. This scenario models provisioning and
source metadata.

For a bootable source volume, the snapshot captures its published Glance
metadata when snapshot provisioning succeeds. The new volume takes the
original volume's bootable flag on acceptance, so the `202` response
already shows `bootable: "true"`. Successful volume provisioning checks
the original volume's current flag. If it is set, the restored volume
exposes the image metadata captured on the snapshot. If it was cleared
meanwhile, the restored volume stays bootable without image metadata. See
the [Cinder volume entry]. Snapshot and volume user metadata
remain independent. See the [Cinder snapshot image metadata copy] and
[Cinder snapshot restore worker].

If the snapshot is deleted while the restore is pending, the
provisioning control returns `409` and the restore enters `error`.
A completed restore retains its source ID and image metadata after
snapshot deletion. See the [Cinder restore worker failure].

## Clone an existing volume

Pass an `available` or `in-use` volume from the same project as
`SourceVolID` in `volumes.CreateOpts`. Gophercloud sends `source_volid`.
Leave `Size` unset, or send raw `null`, to inherit the source size.
An explicit size must be at least as large as the source. A missing
source returns `404`. An unsupported source state, an undersized
request, or combining source selectors returns `400`. See the [Cinder
clone validation] and [Gophercloud volume create options].

The `202` response exposes the source ID and inherited bootable flag
while the clone is `creating`. Complete it through the
[provisioning control](volume.md#create-and-provision-a-volume). The clone uses
the user metadata from its own request. Glance metadata from a bootable
source is captured on acceptance and appears on clone detail and list
after successful provisioning. Source attachments and scheduled detail
failures stay with the source volume. The clone retains its source ID
after source deletion. See the [Cinder clone record] and [Cinder clone
metadata copy].

## Volume type of a copy

A `volume_type` named with a snapshot or source volume must be the
source's type, or share its encryption and its non-empty
`volume_backend_name` extra spec. Otherwise the request returns `400`
`Invalid input received: Invalid volume_type provided: <type ID>
(requested type is not compatible; either match source volume, or omit
type argument).`, or `recommend omitting the type argument` for a
snapshot. The fixture types `standard` and `__DEFAULT__` have no backend
name, so neither can replace the other. While the volume service is
disabled, only the encryption is compared, because Cinder skips the
backend check when it finds exactly one disabled volume service. See the
[Cinder type compatibility].

## Check order

The volume type is looked up first, then the snapshot, the source volume,
the [group](volume-groups.md#volumes-in-a-group), the image, and the backup, so an unknown one is reported before any other
fault. `multiattach: true` and a missing size follow. The volume type's
`provisioning:min_vol_size` and `provisioning:max_vol_size` are checked
next, against the requested size or the size taken from the source, as the
[Cinder create API] does. The group's support for the type, naming several
sources, the source's status, its size, the group's status, the image, the
[availability zone](volume-discovery.md#limit-a-type-to-availability-zones),
and the type's encryption follow.
See the [Cinder create controller]. An image
that is not `active` returns `400` `Invalid input received: Image <id> is not
active.` The [Cinder create flow] lists the status and size messages.

[Cinder image reference]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L282-L323
[Cinder volume entry]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L571-L597
[Cinder type compatibility]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L166-L196
[Cinder create controller]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L395-L467
[Cinder create API]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L255-L272
[Cinder create flow]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L85-L232

## Verification

Run `go test ./...` to exercise source selection and provisioning through
Gophercloud. The image tests check capacity, bootable state, and metadata
after provisioning. The snapshot and clone tests check size inheritance,
source validation, and transitions through provisioning. The HTTP tests
check the [create volume reference]. See [Cinder snapshot lookup],
[Cinder size default], and [Cinder volume creation flow] for snapshot
source and size validation.

[create volume reference]: https://docs.openstack.org/api-ref/block-storage/v3/#create-a-volume
[Cinder clone validation]: https://github.com/openstack/cinder/blob/10.0.0/cinder/volume/flows/api/create_volume.py#L128-L196
[Cinder clone record]: https://github.com/openstack/cinder/blob/10.0.0/cinder/volume/flows/api/create_volume.py#L521-L547
[Cinder clone metadata copy]: https://github.com/openstack/cinder/blob/10.0.0/cinder/volume/flows/manager/create_volume.py#L483-L501
[Cinder image source validation]: https://github.com/openstack/cinder/blob/10.0.0/cinder/volume/flows/api/create_volume.py#L194-L233
[Cinder image metadata capture]: https://github.com/openstack/cinder/blob/10.0.0/cinder/volume/flows/manager/create_volume.py#L561-L595
[Cinder volume image metadata projection]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/volume_image_metadata.py#L40-L85
[Cinder show image metadata action]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/volume_image_metadata.py#L123-L127
[Cinder image metadata lookup]: https://github.com/openstack/cinder/blob/10.0.0/cinder/db/sqlalchemy/api.py#L4341-L4355
[Gophercloud volume create options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L105-L164
[Cinder snapshot lookup]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L403-L411
[Cinder snapshot image metadata copy]: https://github.com/openstack/cinder/blob/10.0.0/cinder/volume/manager.py#L883-L913
[Cinder snapshot restore worker]: https://github.com/openstack/cinder/blob/10.0.0/cinder/volume/flows/manager/create_volume.py#L446-L477
[Cinder restore worker failure]: https://github.com/openstack/cinder/blob/10.0.0/cinder/volume/flows/manager/create_volume.py#L76-L90
[Cinder size default]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L448-L454
[Cinder volume creation flow]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L163-L232
[Cinder image metadata actions]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_image_metadata.py#L87-L148
