# Boot and delete servers in the Compute sandbox

[Compute sandbox](compute.md)

Use the project token from the [Identity fixture](identity.md) to boot a
server from the [Glance fixture image](image.md) with a
[fixture flavor](compute.md#read-the-server-flavor), wait until it is
`ACTIVE`, and delete it with Nova v2.1. SandStack creates or binds the
server's Neutron ports in the [Networking sandbox](network.md).

## Prepare a network

Nova attaches a server only to a network with a subnet. The
`fixture-network` starts without one, so create a subnet first, for
example with `subnets.Create` and CIDR `10.20.0.0/24`. A server can also
use a network that the client creates, or an existing port that has a
fixed IP. See [Neutron subnets](network-subnets.md) and
[Neutron ports](network-ports.md).

## Create a server

Use `servers.Create` in Gophercloud v2.15.0. Wrap the options in
`keypairs.CreateOptsExt` to set `key_name`. It sends `POST /servers`
with a `server` object. SandStack accepts these fields:

| Field | Rule |
| --- | --- |
| `name` | Required. The same rules as a [rename](compute.md#rename-a-server) |
| `imageRef` | Required unless `block_device_mapping_v2` names the root disk. UUID of an `active` image the caller can see; an administrator sees every project's images, also for rebuild, rescue, and volumes built from an image |
| `flavorRef` | Required. Flavor ID, integer, or a link whose last segment is the ID |
| `networks` | Optional. See [Choose networks](#choose-networks) |
| `security_groups` | Optional. Array of `{"name": ...}` objects with a group name or ID |
| `key_name` | Optional. Key pair of the token's user |
| `metadata` | Optional. Up to 128 items with the [metadata rules](compute-metadata.md) |
| `adminPass` | Optional. Any string |
| `OS-DCF:diskConfig` | Optional. `AUTO` or `MANUAL` |
| `user_data` | Optional. Base64 text up to 65535 characters, accepted and not exposed at v2.1 |
| `min_count`, `max_count` | Optional. See [Create several servers](#create-several-servers) |
| `return_reservation_id` | Optional. Nova boolean or boolean string |
| `config_drive` | Optional. Nova boolean or boolean string. See [Config drive](#config-drive) |
| `personality` | Optional below microversion 2.57. See [Personality files](#personality-files) |
| `block_device_mapping_v2` | Optional. See [Boot from a volume](#boot-from-a-volume) |

Put a server in a [server group](compute-server-groups.md#add-a-server-to-a-group)
with the top-level `os:scheduler_hints` object, which also carries the other
[scheduler hints](compute-server-groups.md#scheduler-hints).

SandStack checks the body with Nova's schema for the requested microversion
before the create policy. A violation, including an unknown field, returns
`400` with Nova's message. A repeated key keeps its last value. `user_data`
and personality `contents` are decoded as leniently as Python decodes base64:
characters outside the alphabet and data after complete padding are ignored.
Only `/compute/v2.1` is served, so the v2.0 schemas that accept leading and
trailing spaces in names do not apply. A missing or
empty `imageRef` returns `400` with `Missing imageRef attribute`. See the
[Nova create schema], [Nova create handler], and [Gophercloud create
options].

Nova v2.1 answers `202` with a `Location` header that holds the server's
`self` link. The `server` object contains `id`, `links`,
`OS-DCF:diskConfig`, `security_groups`, and `adminPass`. The
`security_groups` value echoes the request, or `[{"name":"default"}]`
when the request omits it. Without `adminPass`, SandStack generates a
12-character password from Nova's symbol groups, as Nova does with its
default `enable_instance_password` and `password_length`. See the [Nova
create view] and [Nova password generation].

The server belongs to the token's project and records the token's user
as `user_id`. Nova records a `create` action with the request ID. See
[Server action history](compute-actions.md).

### Rejected requests

SandStack checks a valid request in Nova's order and records no server or
port when it rejects one.

| Condition | Status |
| --- | --- |
| Unknown flavor | `400` |
| Unknown image | `400` |
| `OS-DCF:diskConfig` `AUTO` with an [image that disables it](compute-image-disk-config.md#create-a-server) | `400` |
| Unknown security group | `400` |
| Security group name that matches more than one group | `409` |
| Unknown port, or a port without a fixed IP | `400` |
| Port bound to a device | `409` |
| Fixed IP in use on the requested network | `400` |
| Unknown network, or a network without a subnet | `400` |
| Omitted networks with more than one available network | `409` |
| Project ports already over the port quota | `403` |
| Unknown image in the boot image's `kernel_id` or `ramdisk_id` | `400` |
| Unknown key pair | `400` |
| Unknown `hw_architecture` on the image or boot volume | `400` |
| [CPU, memory, NUMA, or PCI settings](#flavor-and-image-guest-settings) that conflict | `400` |
| Port quota below `min_count` servers | `403` |
| More than 128 metadata items | `403` |
| Image that is not `active`, including a [deactivated image](image.md) | `400` |
| Unknown server group | `400` |
| Server group with 10 servers of the same user | `403` |

See the [Nova create errors], [Nova create checks], [Nova network
checks], and [Nova image status check]. An image property
with a [value Nova cannot read](#image-property-values) answers `Invalid image
metadata. Error: {reason}`, as in the [Nova image metadata check]. An unknown
kernel or ramdisk answers `Can not
find requested image`, as an unknown image does; see [Nova's kernel and ramdisk
check](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L608-L651).
Ports over the quota, which a lowered quota leaves, answer `The number of
defined ports: {ports} is over the limit: {quota}`, as [Nova's network
validation](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L2692-L2705)
does.

## Config drive

A server reports `config_drive` as `"True"` when it was requested or when
it is built from an image whose `img_config_drive` property is `mandatory`,
and as `""` otherwise. SandStack creates no drive. For other
`img_config_drive` values create answers `400`, because it [reads the image
properties](#image-property-values) first, and rebuild answers `500`.
See the [Nova config
drive request check] and [Nova config drive requirement].

## Access IP addresses

Server create, update, and rebuild accept `accessIPv4` and `accessIPv6`.
Each must be a string holding an address of its family without a zone;
`null` and `""` return `400`. SandStack stores the canonical form, and an
omitted field keeps its value. It does not fill them from a network, as Nova
does only with `default_access_ip_network_name`. See the [Nova access IP
schema] and [Nova access IP handling].

## Personality files

Below microversion 2.57, create and rebuild accept `personality`, an array
of objects with a `path` and base64 `contents`. SandStack checks the files
against the injected file quotas and discards them. More files than
`injected_files`, a longer path than `injected_file_path_bytes`, or longer
encoded contents than `injected_file_content_bytes` return `403`. As in
Nova, an item without `path` or `contents` returns `500`. See the [Nova
personality schema] and [Nova injected file quota].

## Create several servers

`min_count` defaults to `1` and `max_count` to `min_count`. Integer fields
also take integral JSON floats such as `2.0`, which [Nova converts with
`int()`](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L753-L762).
A float `flavorRef` is looked up by its text, such as `1.0`. SandStack creates
as many servers up to `max_count` as the port and instance quotas allow, and
rejects the request when that is below `min_count`. With more than one
server, names and hostnames end in `-1`, `-2`, and so on. Each server has its
own ports, and its own volume for an image-to-volume block device. All of
them share the admin password and a `reservation_id`, which the
[server list](compute-pagination.md) filters by regular expression.

The response holds the first server. With `return_reservation_id`, it is
`{"reservation_id": "r-..."}` without a `Location` header. As Nova does,
SandStack treats every accepted string, including `"false"`, as true.

| Condition | Status and message |
| --- | --- |
| `fixed_ip` with `max_count` above `1` | `400` `Failed to launch instances: max_count cannot be greater than 1 if an fixed_ip is specified.` |
| `port` with `max_count` above `1` | `400` `Failed to launch instances: Unable to launch multiple instances with a single configured port ID. Please launch your instance one by one with different ports.` |
| Volume source with more than one server | `400` `Cannot attach one or more volumes to multiple instances` |
| Port quota below `min_count` servers | `403` `Maximum number of ports exceeded` |
| Instance quota below `min_count` servers | `403` `Quota exceeded for instances: Requested {min}-{max}, but already used ...` |
| Server group member quota below the count | `403` |

An anti-affinity group that the single host cannot satisfy for the whole
request leaves every server in `ERROR`. This also holds for
[held builds](#wait-for-the-server): the first one completed or failed
decides for all, and the others report `ERROR` when they are finished. A server
deleted before that still counts. A
volume that the volume quota refuses fails only its own server. As in Nova, only
quotas limit the number of servers per request. See the [Nova multiple create
checks], [Nova instance naming], [Nova instance quota check], and [Nova port
quota check].

## Choose networks

At v2.1 the `networks` array selects networks and ports. Gophercloud sends
it from `servers.CreateOpts.Networks` as a slice of `servers.Network`.

- `{"uuid": network_id}` creates a port on the network. Add `fixed_ip`
  to request an address. A network UUID that is not UUID-shaped, or an
  item without `uuid` or `port`, returns `400`.
- `{"port": port_id}` binds an existing unbound port. The port keeps its
  security groups. Repeating a port or combining it with `fixed_ip`
  returns `400`.
- An omitted or empty array selects the project's only network that is
  not external. Without such a network the server boots without ports.
  Nova chooses among the project's own networks that are not shared and
  every shared network. The external `public` network belongs to another
  project. See the [Nova available
  networks] and [Compute projects](compute.md#projects).

Nova creates each new port with the server ID as `device_id`,
`compute:nova` as `device_owner`, and the requested security groups, or
the project's `default` group when none are requested. A bound port gets
the same `device_id` and `device_owner`. See the [Nova port creation] and
[Nova requested network checks].

Network and port lookups follow the caller's Neutron view. A member sees
its own and shared networks and its own ports, and a network owner also
sees every port on its networks. An administrator sees every network and
port, so it may boot a server, or attach an interface, on another
project's network. The new port belongs to the server's project and takes
that project's `default` security group. A port of another project is
never bound: Nova's compute service refuses the port after the API accepts
it, and the server reaches `ERROR`. Nova retries such a build on another
host, so with one compute host the fault is `Exceeded maximum number of
retries. Exhausted all hosts available for retrying build failures for
instance {server_id}.` A build with a forced host or node is not retried, and
its fault is `Port {port_id} not usable for instance {server_id}.` The
server's volumes are detached and kept, even those with
`delete_on_termination`, until the server is deleted. This follows Nova's
source and has not been checked against a reference deployment. See the
[Nova port ownership check], [Nova build retry], and [Neutron port policies].

Two cases pass Nova's API checks and fail later on the compute host:
selecting a network without a subnet by omitting `networks`, and
requesting an external network that is not shared, which an administrator
may use. SandStack
accepts the request and reports the server in `ERROR` with a code `500`
fault whose message starts with `Build of instance {server_id} aborted:`
followed by Nova's exception message. No port remains. SandStack also
reports a port creation failure, such as an exhausted allocation pool,
this way. The fault wording follows Nova's build abort exception and has
not been checked against a reference deployment. See the [Nova build
network checks].

## Boot from a volume

Set `servers.CreateOpts.BlockDevice` in Gophercloud v2.15.0. It sends
`block_device_mapping_v2` with one item per `servers.BlockDevice`, and
always sends `boot_index` and `delete_on_termination`. Each item with
`destination_type` `volume` names one of these sources:

| `source_type` | `uuid` | `volume_size` in GiB |
| --- | --- | --- |
| `volume` | Available Cinder volume of the project. See [Volume sources](volume-sources.md) | Ignored |
| `snapshot` | Cinder snapshot of the project | Defaults to the snapshot size |
| `image` | Glance image | Required |
| `blank` | Omitted | Required |

The device with `boot_index` `0` is the root disk, also beside `imageRef`:
the server then boots from the volume and still shows that image, without
a bootable check on the volume. Boot indexes of `0`
and above must be consecutive and unique. A negative, `null`, or omitted
value marks a data volume. A `volume` root must be bootable, and a
`snapshot` root needs a bootable source volume.

To boot from an image on a local disk and attach data volumes, set
`imageRef` and add an item with `source_type` `image`, `destination_type`
`local`, `boot_index` `0`, and that image as `uuid`, as
python-openstackclient does. Without that item Nova rejects the boot
sequence. From microversion 2.67, `volume_type` selects the Cinder volume
type of a new volume; see [Block device volume
type](compute-microversion-changes.md#block-device-volume-type).

`delete_on_termination` is optional and defaults to `false`. An item
also accepts `tag` where the microversion allows it, `boot_index` and
`volume_size` as strings, and `delete_on_termination` as one of the v2.1
boolean strings, as the [Nova block device schema] does.

The guest device attributes are accepted as follows:

| Field | Effect |
| --- | --- |
| `device_name` | Ignored for naming, as Nova's libvirt driver does. Beside `imageRef`, `vda` or `/dev/vda` on another device is refused unless the image sets `root_device_name` |
| `disk_bus` | Empty or a Nova disk bus. Selects the [device name](#device-names) and is kept for [`createImage`](compute-snapshots.md) |
| `device_type`, `guest_format` | Kept for `createImage` without validation of their values; a volume's unknown `device_type` becomes `disk` |
| `no_device` | A true value attaches nothing |

An invalid `disk_bus` returns `Block Device Mapping is Invalid.`. With an
`imageRef` whose image names no root device, a request volume on `vda` returns
`The volume cannot be assigned the same device name as the root device vda`.
An image that names its root device is not checked, as in Nova. See the
[Nova root device name check] and [Nova libvirt device names].

A `no_device` or blank local item at `boot_index` `0` is accepted with or
without `imageRef`. Without it the server boots no image and is not
volume-backed, so its `image` is an empty string.

`virtual_name` belongs to the legacy form and returns `Block Device Mapping
is Invalid: Following fields are invalid: virtual_name`. `connection_info` is
checked for format and otherwise ignored. `uuid` names the entry's source and
replaces the `image_id`, `volume_id`, or `snapshot_id` of the same kind. As in
Nova, the other two are read too: a `volume_id` must name a volume of the
caller, the entry is checked by its image, else its volume, else its snapshot,
and an entry on a volume that carries a `volume_id` uses that volume.

### Device names

The bus of a disk is its `disk_bus` when that is `virtio`, `scsi`, `sata`,
`usb`, `ide`, or `fdc`, and otherwise the image's `hw_disk_bus` or `virtio`.
It gives the prefix `vd`, `sd`, `hd`, or `fd`. The root disk takes the
image's `root_device_name`, or the first name of its bus. Local disks and
then data volumes take the next free name of their bus, and later
attachments use the bus of the image, also after a rebuild with another one.
`vdaa` follows `vdz`. An attach request can name only `/dev/vdb` through
`/dev/vdz`. See the [Nova disk mapping].

An image with `disk_format` `iso` boots from a CD-ROM drive. The bus of a CD-ROM
is the image's `hw_cdrom_bus`. Without it the bus is `scsi` for the
architectures `aarch64`, `ppc*` and `s390*`, `sata` for a `hw_machine_type` with
`q35`, and `ide` otherwise. A data volume with `device_type` `cdrom` and no
`disk_bus` uses the same bus. A config drive is also a CD-ROM and holds the
first name that the other disks leave free. See the [Nova CD-ROM bus].

A volume with `device_type` `floppy` and no `disk_bus` uses the image's
`hw_floppy_bus`, or `fdc`. One with `lun` has no default bus, so the server goes
to `ERROR` with `Build of instance {server_id} aborted: Failure prepping block
device.` See the [Nova device bus]. An image whose `hw_disk_bus` or
`hw_cdrom_bus` is `xen`, `lxc` or `uml` aborts every build the same way, because
QEMU and KVM have no such bus. `hw_floppy_bus` does so when a floppy volume uses
it.

A volume attached while the server is [shelved and
offloaded](compute-shelve.md) has no name until the server is unshelved. Nova then maps every
unnamed volume, [the one to name included][Nova missing names], before it looks
for a free name. The first such volume of a server with only `/dev/vda` thus
becomes `/dev/vdc`. A server that runs out of names stays `SHELVED_OFFLOADED`.

A resize to a flavor with swap or ephemeral space adds a disk, and one to a flavor
without swap [removes the swap disk][Nova resized swap]. An added disk
takes the first names after the root disk, so a later attachment gets the name
after it. An added ephemeral disk gives way to a volume with its name, and an
added swap disk shares it. A rebuild or an unshelve of an offloaded server gives
the swap disk [a name of its own][Nova missing names], usually `/dev/vdc`, which
leaves `/dev/vdb` free.

A volume whose Cinder attachment was [removed behind Nova's
back](volume-attachments.md) keeps its name, and no later attachment receives it.

An `ide` bus takes [four disks][Nova disk limit], and the config drive counts. A
server with more goes to `ERROR` with `Build of instance {server_id} aborted:
The maximum allowed number of disk devices (4) to attach to a single instance
has been exceeded.` before any volume is attached or created. One more
attachment to a running server returns `403` with the same limit.

An item whose `destination_type` is neither `volume` nor a host disk (the
`imageRef` entry or a blank disk with `local`) passes the source checks and
attaches nothing. An existing volume named by it stays `reserved`, also
after the server is deleted, as Nova's compute service never picks the
mapping up. An empty array is ignored, so `imageRef` is then required. See
the [Nova block device processing] and [Gophercloud block device options].

### Swap and ephemeral disks

An item with `source_type` `blank` and `destination_type` `local` is a disk
on the host: swap with `guest_format` `swap`, and ephemeral otherwise.
`volume_size` is in MiB for swap and GiB for ephemeral disks, and defaults
to the flavor value. A flavor with swap or ephemeral space adds that disk
when the request names none. Such an item is refused at `boot_index` `0`.

| Condition | Message |
| --- | --- |
| Ephemeral sizes above the flavor's ephemeral GiB | `Ephemeral disks requested are larger than the instance type allows. ...` |
| Two swap items | `Block Device Mapping is Invalid: More than one swap drive requested.` |
| Swap size above the flavor's swap MiB | `Swap drive requested is larger than instance type allows.` |
| More than 3 local disks, counting the `imageRef` entry | `Block Device Mapping is Invalid: You specified more local devices than the limit allows` |

Local disks take device names before data volumes, so volumes attached at
boot or later do not reuse them. They have no volume and appear in no API
response other than the image that [`createImage`](compute-snapshots.md)
makes of a volume-backed server. SandStack uses Nova's default `max_local_block_devices` of 3.
See the [Nova flavor block devices] and [Nova local disk limits].

### Images with block device mappings

The image of `imageRef`, or of a root entry with `source_type` `image`,
can carry `block_device_mapping` with `bdm_v2` set, as
[`createImage`](compute-snapshots.md) of a volume-backed server writes it.
SandStack merges those entries with the request as Nova does:

- A request entry with the `device_name` of an image entry replaces it.
- When an image entry has `boot_index` `0`, request entries with
  `source_type` `image` and `boot_index` `0` are dropped. The server boots
  from the image's root entry.
- A request without `block_device_mapping_v2` keeps the local root disk
  when the image has no root entry. A request with it must still name the
  root disk itself.

`swap` and `ephemeralN` entries of the image's `mappings` property add
disks of the flavor's size, unless the flavor has none or an image block
device uses the same device. Image entries pass the same size, limit, and
reference checks as request entries, and unknown fields or a missing
`source_type` return `Block Device Mapping is Invalid: ...`. Without
`bdm_v2` the entries use the [legacy form](#legacy-block_device_mapping),
and the root entry is the one on the image's root device. Image entries
follow the same destination rules.

Image entries need no source. A server with such an entry on a volume goes to
`ERROR` when it is built, except that a `source_type` `image` entry with a
`volume_size` gets an empty volume. An entry without `destination_type`
attaches nothing. See the [Nova image block devices], [Nova image mappings],
and [Nova block device build].

The image that `createImage` makes records the flavor disk as `min_disk`,
so a mapped root snapshot smaller than it is rejected, as in Nova.

### Source keys beside uuid

An entry may also carry `volume_id`, `snapshot_id`, and `image_id`, each a
UUID. `uuid` replaces the key of its own `source_type`, and the other keys
count as Nova counts them:

- Every `volume_id` must name a volume, also on a `no_device` entry.
- Each entry has one checked source: `image_id` before `volume_id`, and
  `volume_id` before `snapshot_id`.
- An entry on a volume that names a `volume_id` attaches that volume,
  whatever its `source_type`.
- Otherwise `source_type` decides what the volume is built from. A `blank`
  entry with `image_id` and no `volume_size` puts the server into `ERROR`.

The entries of an image and of the legacy form follow the same rules. See the
[Nova source checks] and [Nova block device build].

### Legacy block_device_mapping

`block_device_mapping` accepts `virtual_name`, `volume_id`, `snapshot_id`,
`volume_size`, `device_name`, `delete_on_termination`, `no_device`, and
`connection_info`, at every microversion. Gophercloud has no option for it.
SandStack converts it as Nova does:

- `virtual_name` `swap` or `ephemeralN` is a local disk that is deleted
  with the server. Otherwise `snapshot_id` or else `volume_id` names the
  source. An entry with none of these and no true `no_device` returns
  `Block Device Mapping is Invalid: Unrecognized legacy format.`
- The volume or snapshot entry whose `device_name` is the root device is
  the root disk. The root device is the image's `root_device_name`, or
  `vda`. Without such an entry, `imageRef` is the root disk.
- Without `imageRef`, the first volume or snapshot on device letter `a`
  supplies the boot metadata.

A request with both non-empty syntaxes returns `400` with `Using different
block_device_mapping syntaxes is not allowed in the same request.` See the
[Nova legacy mapping] and [Nova block device processing].

### Rejected block device requests

Nova rejects these requests with `400`. SandStack checks them in Nova's
order and records no server and no volume change:

| Condition | Message |
| --- | --- |
| `volume_size` given as a float, such as `1.0` | `Block Device Mapping is Invalid: Invalid volume_size.` |
| Missing `uuid` | `Block Device Mapping is Invalid: Missing device UUID.` |
| `uuid` with `source_type` `blank` | `Block Device Mapping is Invalid: Invalid device UUID.` |
| `source_type` `image` with `destination_type` `local` | `Block Device Mapping is Invalid: Mapping image to local is not supported.` |
| Blank source without `volume_size` | `Blank volumes (source: 'blank', dest: 'volume') need to have non-zero size` |
| Unknown data snapshot | `Block Device Mapping is Invalid: failed to get snapshot {id}.` |
| Unknown `snapshot` at `boot_index` `0` | `Snapshot {id} could not be found.` |
| Unknown boot volume | `Block Device Mapping is Invalid: failed to get volume {id}.` |
| Boot volume that is not bootable | `Block Device {id} is not bootable.` |
| Unknown boot image | `Block Device Mapping is Invalid: failed to get image {id}.` |
| Boot image that is not `active` | `Image None is not active.` |
| `volume_size` below the image `min_disk` | `Volume is smaller than the minimum size specified in image metadata. ...` |
| Unknown volume outside the boot sequence | `Volume {id} could not be found.` |
| No device with `boot_index` `0` | `Block Device Mapping is Invalid: Boot sequence for the instance and image/block device mapping combination is not valid.` |
| Image source without `volume_size` | `Images with destination_type 'volume' need to have a non-zero size specified` |
| Volume that is not `available` | `Invalid volume: Invalid input received: Invalid volume: Volume {id} status must be available or downloading to reserve, but the current status is {status}. (HTTP 400)` |

A volume named twice reports the status `reserved`. See the [Nova create
block device faults].

An item with a `uuid` and no `source_type` returns `500` naming
`TypeError`, because Nova builds a field name from the missing value. See
the [Nova API block device format].

The boot volume, snapshot, and image lookups run after the flavor check and before
the security group, network, key pair, and metadata checks. The image
status and minimum disk checks follow the metadata quota. The boot
sequence and volume state checks follow the server group lookup and
precede the server group member quota. Nova reports `None` as the
image ID because a volume-backed request has no `imageRef`. Nova checks
the image `min_disk` against `volume_size` and does not check the flavor
disk for a volume root disk. The last message wraps Cinder's attachment
error. A real deployment appends Cinder's request ID, which SandStack
omits. See the [Nova volume boot metadata], [Nova boot image checks],
[Nova block device validation], and [Cinder attachment reservation].

### Image and flavor limits

After the metadata and injected file quotas, Nova checks the boot image,
or the image metadata of a boot volume, against the flavor:

| Condition | Response |
| --- | --- |
| `imageRef` naming an image with `cinder_encryption_key_id` | `400` `Image {id} is unacceptable: Direct booting of an image uploaded from an encrypted volume is unsupported.` |
| Image not `active` | `400` `Image {id} is not active.` |
| Flavor RAM below the image `min_ram` | `400` `Flavor's memory is too small for requested image.` |
| `hw:virtio_packed_ring` and `hw_virtio_packed_ring` with different values | `400` |
| Image size above the flavor's root disk | `400` `Flavor's disk is too small for requested image.` with both sizes in bytes |
| Image `min_disk` above the flavor's root disk | `400` `Flavor's disk is smaller than the minimum size specified in image metadata.` with both sizes in bytes |
| Flavor without a root disk, for a member | `403` `Only volume-backed servers are allowed for flavors with zero disk.` |
| Conflicting [device settings](#flavor-and-image-guest-settings) | `400` |

The two size checks and the root disk check do not apply to a volume root
disk, and the two size checks do not apply to a flavor without a root disk.
See the [Nova flavor and image checks].

### Image property values

Create and rebuild refuse an image, or the metadata of a boot volume, that has a
known property with a value Nova cannot read. The answer is `400` with
`Invalid image metadata. Error: {reason}`:

| Property | Reason |
| --- | --- |
| A choice, such as `hw_disk_bus`, `hw_cpu_policy`, or `os_type` | `Field value {value} is invalid` |
| A number, such as `hw_cpu_cores` or `hw_video_ram` | `invalid literal for int() with base 10: '{value}'` |
| `hw_architecture`, `hw_emulation_architecture` | `Architecture name '{value}' is not valid` |
| `hw_vm_mode` | `Virtual machine mode '{value}' is not valid` |
| `img_hv_type` | `Hypervisor virt type '{value}' is not valid` |
| `img_hv_requested_version` | `Version {value} is not a valid predicate in field img_hv_requested_version` |

Older names, such as `architecture` and `vmware_adaptertype`, are read the same
way. Text and boolean properties take any value. See [Nova's image
properties](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/image_meta.py#L342-L702)
and [their fields](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/fields.py#L119-L892).

### Flavor and image guest settings

SandStack runs no guest, but it compares the flavor's extra specs with the
image properties as Nova's API does, and answers `400` with Nova's message.
The metadata of a boot volume counts as image properties. Below microversion
2.86 a flavor can store [extra specs with invalid
values](compute-flavors.md#extra-spec-validation), which are then refused here.

These settings are checked after the key pair and the image property values, as [Nova's
topology check](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2387-L2600)
does:

| Extra specs, and their image properties | Refused when |
| --- | --- |
| `hw:cpu_policy`, `hw:cpu_thread_policy`, `hw:emulator_threads_policy` | The flavor's value is unknown, the image changes the flavor's policy, or a thread or `isolate` emulator policy is set without CPU pinning |
| `hw:cpu_realtime`, `hw:cpu_realtime_mask`, `hw:cpu_dedicated_mask` | The mask does not fit the flavor's VCPUs or the CPU policy |
| `resources:VCPU`, `resources:PCPU`, `trait:HW_CPU_HYPERTHREADING` | They are combined with the policy they replace, or the PCPU count does not match the flavor |
| `hw:numa_nodes`, `hw:numa_cpus.N`, `hw:numa_mem.N` | Flavor and image both set one, the resources do not divide evenly, or the nodes do not cover the flavor's CPUs and memory exactly |
| `hw:mem_page_size`, `hw:locked_memory` | The size is invalid, the image sets a size that the flavor does not leave open, or memory is locked without a page size |
| `hw:mem_encryption`, `hw:mem_encryption_model` | Flavor and image differ, or the image lacks what the model needs: `hw_firmware_type` `uefi`, a `q35` machine type if it sets one, `hw_firmware_stateless` for `amd-sev-snp` and `intel-tdx`, and `hw_video_model` `none` for `intel-tdx` |
| `pci_passthrough:alias` | Always, with `PCI alias {name} is not defined`, because no alias is configured |

After the disk checks, `hw:pmu`, `hw:serial_port_count`, `hw:cpu_sockets`,
`hw:cpu_cores`, `hw:cpu_threads`, their `hw:cpu_max_` limits, and
`hw:vif_multiqueue_enabled` are compared with the image, as [Nova's device
checks](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L920-L952)
do. Create then compares `hw:ephemeral_encryption` and, when encryption is
requested, `hw:ephemeral_encryption_format`, as [Nova's disk encryption
check](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L3094-L3161)
does. SandStack encrypts neither memory nor disks. See [Nova's memory
encryption check](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1397-L1546).

Nova's create handler [lists the errors it
expects](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L54-L92).
The others keep their own status: a malformed CPU list or an unknown memory
encryption model or disk encryption format answers `500` naming
`nova.exception.Invalid`, a flavor `hw:numa_mem.N` that is not a number or an
alias without a count `500` naming `ValueError`, an unknown
`hw:pci_numa_affinity_policy` `500` naming
`nova.exception.InvalidPCINUMAAffinity`, and an image that changes that policy
`403`. The metadata of a boot volume has no image name, which the refusal of an
`hw:pmu`, `hw:vif_multiqueue_enabled` or `hw:ephemeral_encryption` conflict
[needs](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2130-L2227),
so such a conflict answers `500` naming `NotImplementedError`.

A [rebuild](#rejected-rebuild-requests) uses the extra specs the server was
built or resized with. It makes the packed ring and device checks and then the
others, except for the PCI alias, `hw:pci_numa_affinity_policy` and disk
encryption, as [Nova's
shared check](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L780-L952)
does. With another image it also fails when the resulting NUMA topology differs:
the nodes with their CPUs and memory, the dedicated CPUs, the page size, or the
CPU policies. Settings that lead to the same topology, such as page sizes of
`2MB` and `2048`, are accepted. A [resize](compute-resize.md#rejected-resize-requests)
compares the new flavor with the properties the server kept. See [Nova's NUMA
rebuild check](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4051-L4091).

### Settings refused while scheduling

Nova's API accepts some guest settings that its scheduler then refuses. The
create answers `202`, and the server goes to `ERROR` without a compute host or
ports. The settings are read from the flavor and the image:

| Setting | Allowed values |
| --- | --- |
| `hw:tpm_version`, `hw_tpm_version` | `1.2`, `2.0` |
| `hw:tpm_model`, `hw_tpm_model`, read when a TPM version is set | `tpm-tis`, and `tpm-crb` with version `2.0` |
| `os:secure_boot`, `os_secure_boot` | `required`, `disabled`, `optional` |
| `hw:maxphysaddr_mode`, `hw_maxphysaddr_mode` | `passthrough`, `emulate` |

An unknown value leaves a fault with code `400`, such as `Invalid TPM version
'3.0'. Allowed values: 1.2, 2.0.` A flavor and an image that disagree leave
code `500` with the message that names both. For a volume-backed server, whose
image metadata has no name, that message is `NotImplementedError`. The
`conductor_schedule_and_build_instances` event of the create action fails.

A resize to such a flavor also answers `202`, and `hw:sound_model` is compared
there too. The server keeps its status and flavor, the migration is in `error`,
and the fault is [recorded](compute-faults.md#fault-fields-and-history). See
[Nova's scheduler checks](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/utils.py#L185-L203)
and [how the conductor buries the server](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L1703-L1712).

### Servers with guest security settings

Nova refuses some actions on a server by the extra specs it was built or
resized with and the image properties it kept. The refusal is a `400` and
comes before the lock and state checks:

| Server | Refused actions | Message |
| --- | --- | --- |
| Emulated TPM: `hw:tpm_version` or `hw_tpm_version` | `rebuild`, `shelve`, `rescue`, `evacuate`, and `os-migrateLive` unless `hw:tpm_secret_security` is `host` | `Operation '{operation}' not supported for vTPM-enabled instance ({server_id}).` |
| Memory encryption: `hw:mem_encryption` or `hw_mem_encryption` | `suspend`, `os-migrateLive` | `Operation '{operation}' not supported for mem encryption enabled instance ({server_id}).` |
| Accelerators: `accel:device_profile` | `suspend`, `resize`, `migrate`, `os-migrateLive` | `Feature not supported with instances that have accelerators.` |

A live migration is named `live-migration`. A server cannot be resized to a
flavor with `accel:device_profile` either, nor between two TPM flavors when only
one has the `deployment` secret security. SandStack emulates no TPM and binds no
accelerators, so a server with these settings still builds. See
[Nova's refusals](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L255-L396)
and the [TPM secret check](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4393-L4425).

### Server volumes

Nova reserves an existing volume when it accepts the request. Cinder
then reports it as `reserved` and lists no attachments. When the build
completes, SandStack attaches the root volume at its [device
name](#device-names) and Cinder
reports it `in-use` with the attachment. For an image source, SandStack creates a
volume with an empty name and description in the default volume type,
provisions it as [Cinder does for an image source](volume-sources.md), and
attaches it the same way. The new volume is bootable and exposes the
image metadata. See the [Nova volume creation] and [Cinder attachment
view].

Data volumes follow the root and local disks: existing volumes first, then the
volumes created from snapshots, images, and blank sources, each group in
request order. A blank volume is named `{server_id}-blank-vol` and the
other new volumes have an empty name.

A build creates and connects all volumes in that order, the root volume
included, and stops at the first failure. A root volume built from an image is
therefore not created when an existing data volume cannot be connected. See the
[Nova block device attach order].

A volume-backed server shows `"image": ""` at v2.1, which Gophercloud
reads as a nil `Server.Image`. The root volume appears in
`os-extended-volumes:volumes_attached` and `volumeattach.List`, and more
volumes attach after it. Detaching the root volume returns `400`
with `Cannot detach a root device volume` after the volume and attachment
lookups. Data volumes detach like any attached volume. See the [Nova server image view] and [Nova root detach check].

Deleting the server detaches its volumes. For each one with
`delete_on_termination` set, SandStack then deletes it, unless
Cinder refuses, for example because the volume has snapshots. Otherwise
the volume becomes `available`. See the [Nova BDM cleanup].

With [held builds](#wait-for-the-server), an existing volume stays
`reserved` and no new volume is created until `complete-create`.
`fail-create` models Nova's scheduling failure. The server keeps its
reserved volumes until it is deleted, and no new volume is created. It
holds no ports: SandStack deletes the ones it created for the server and
unbinds the ones the request named. See the [Nova cell0 block devices].
A build that fails on the compute host, such as a [network
failure](#choose-networks), detaches the server's volumes and deletes
those with `delete_on_termination` set. Nova [creates the
volumes](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2906-L2998)
before it meets a network failure, so new volumes without that flag
remain in Block Storage, and a volume failure is reported ahead of a
network failure.
Like Nova, the server still lists the volumes it did not delete, the root
volume included, in `os-extended-volumes:volumes_attached` and
`os-volume_attachments` although they are `available` again. Detaching the
root volume still returns `400` with `Cannot detach a root device
volume`. Attaching one to another server returns `400` with `Invalid
volume: volume {volume_id} is already attached to instances: {server_id}`
until the first server is deleted. An assisted snapshot of one answers `400` with `Instance
{server_id} is not ready`. Deleting the server leaves them.
If Cinder rejects a new volume, the server reports `ERROR` and releases
its ports. The fault is `Build of instance {server_id} aborted: {reason}`,
where the [reason carries Cinder's
message](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2215-L2240):

| Cinder's refusal | Reason |
| --- | --- |
| Volume quota | `VolumeLimitExceeded: Maximum number of volumes allowed (1) exceeded for quota 'volumes'.` |
| Deactivated image | `Invalid input received: Invalid input received: Image {image_id} is not active. (HTTP 400)` |
| Snapshot not `available` | `Invalid input received: Invalid snapshot: Originating snapshot status must be one of 'available' values (HTTP 400)` |

If Cinder lost the attachment that the build reserved, the reason is
`Volume attachment {attachment_id} could not be found.`, and for a deleted
volume `Volume {volume_id} could not be found.` Nova does not try another
host. It deletes a remaining volume marked `delete_on_termination` and keeps
listing the others.

A real deployment appends Cinder's request ID to the `400` messages.
Other failures give `Failure prepping block device.` See the [Nova build
cleanup] and [Nova block device preparation failure].

## Wait for the server

SandStack completes a build before it answers the create request. The
first `GET /servers/{server_id}` reports `ACTIVE`, so
`servers.WaitForStatus` returns on its first poll. Nova builds
asynchronously. See [Gophercloud WaitForStatus].

To observe `BUILD`, hold the builds of servers created afterwards with the
dedicated admin token. Then complete or fail each held build.

```sh
controls="http://127.0.0.1:8080/_sandstack/compute"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$controls/hold-builds"
# Create the server with the Compute API, then:
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" \
  "$controls/servers/${server_id}/complete-create"
```

While held, the server reports `BUILD` with `OS-EXT-STS:vm_state`
`building`, `OS-EXT-STS:task_state` `scheduling`, and
`OS-EXT-STS:power_state` `0`. Nova hides `addresses` while the server
builds, so they read `{}`. Its ports already exist in Neutron, although
Nova allocates them only once a compute host starts the build.
The server has no compute host yet, so `os-start`, `os-stop`,
`os-getConsoleOutput`, and the remote consoles return `409` `Instance
{server_id} is not ready`, as [Nova's host
check](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L215-L236)
does. Actions that require a `vm_state` return `409` for `vm_state
building`. The server can be deleted.
`complete-create` makes it `ACTIVE`. `fail-create` makes it `ERROR` with a
code `500` fault and Nova's scheduler message `No valid host was found.
There are not enough hosts available.` It also deletes the ports created
for the server and unbinds the supplied ones, because [Nova stops at the
scheduler](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L1703-L1712)
before it allocates networks. Each control returns `204`, also when it
repeats the outcome. Requesting the other outcome afterwards
returns `409`, and an unknown server returns `404`. Send `DELETE` to
`hold-builds` to complete later builds immediately again. See the [Nova
build state], [Nova address hiding], and [Nova scheduler failure].

The `complete-create` and `fail-create` control URLs decode their server
ID once. Escaped unreserved characters select the same server; a
double-escaped or unknown ID returns `404`. Missing, incorrect, or
repeated admin headers receive `401`. Rejected requests leave the held
build unchanged.

## Read the server

Server detail and the detailed list show the server with these fields in
addition to the [fixture server fields](compute.md):

- `addresses` maps each network name to the port's fixed address and then
  its associated floating addresses. Each entry has `version`, `addr`,
  `OS-EXT-IPS:type` (`fixed` or `floating`), and
  `OS-EXT-IPS-MAC:mac_addr`.
- `security_groups` lists `{"name": ...}` for each group on each port.
  Nova omits it when the ports have no groups.
- `key_name` is the key pair name, or `null`.
- `created` and `updated` are UTC seconds with a `Z` designator, such as
  `2026-12-04T02:46:55Z`.
- `OS-SRV-USG:launched_at` is the UTC time of the last build, rebuild,
  unshelve, rescue, resize, or revert, with six fractional digits and no
  zone, such as `2026-12-04T02:46:55.353982`. It is `null` until the build
  completes. `OS-SRV-USG:terminated_at` is always `null`.
- `hostId` is the SHA-224 hex digest of the project ID followed by the
  compute host name `sandstack`, or `""` while the server has no host:
  during a held build, after a failed build, and when shelved offloaded.
- `progress` is `0` while `status` is `ACTIVE`, `BUILD`, `REBUILD`, or
  `VERIFY_RESIZE`, and absent otherwise.
- `addresses` is `{}` while the server is building.
- `fault` is present for `ERROR` servers only. `accessIPv4` and `accessIPv6` are `""` until set. See
  [Access IP addresses](#access-ip-addresses).

SandStack reads the ports when it answers, so a floating IP associated in
Neutron appears immediately. Nova reads its cached network information,
which Neutron events refresh. At v2.1 the rename response omits
`key_name`, `security_groups`, and the address extension fields. Lists
order servers by creation time, newest first. See the [Nova server view],
[Nova address view], [Nova security group bindings], and [Nova update
view].

A created server supports the same actions, metadata, volume attachments,
and [fault controls](compute-faults.md) as the fixture server. Its
[console log](compute-console.md) shows a finished boot. To snapshot a server into
an image and boot from it, see [Snapshot servers](compute-snapshots.md).
To change its flavor, see [Resize servers](compute-resize.md). To replace
its image, see [Rebuild a server](#rebuild-a-server). To change its
security groups, see [Change a server's security groups](#change-a-servers-security-groups).
To add or remove ports, see [Attach and detach interfaces](#attach-and-detach-interfaces).

## Rebuild a server

Use `servers.Rebuild` with `servers.RebuildOpts{ImageRef: imageID}` in
Gophercloud v2.15.0. It sends `POST /servers/{server_id}/action` with
`{"rebuild":{"imageRef":"..."}}`. `imageRef` is required and must be a
UUID. `name`, `adminPass`, `metadata`, and `OS-DCF:diskConfig` (`AUTO` or
`MANUAL`) are optional. Other fields return `400`. See the [Nova rebuild
schema], [Nova rebuild handler], and [Gophercloud rebuild].

The action URL decodes the server ID once in both base and
project-prefixed URLs. An equivalent encoded UUID rebuilds the same
server; double-encoded text retains its literal percent sequence and
returns `404`. The JSON `imageRef` must still be a UUID. Percent sequences
in a supplied name or metadata value remain literal. See [URI equivalence]
and [URI decoding].

Rebuild requires an `ACTIVE`, `SHUTOFF`, or `ERROR` server with no task in
progress. The server takes the new image and its `min_ram`, `min_disk`, and
properties. A supplied `name` replaces the name, and a supplied `metadata`
object replaces all server metadata. Omitted fields keep their values.
Without `OS-DCF:diskConfig`, the image's `auto_disk_config` property sets
the disk config. A running or failed server becomes `ACTIVE` with no
fault, and a stopped server stays `SHUTOFF`. The request records a
`rebuild` [server action](compute-actions.md). See the [Nova rebuild
API], [Nova rebuild image properties], and [Nova rebuild completion].

A successful request returns `202` with `Location` set to the server's
`self` link and a `server` object in the v2.1 rename shape: `accessIPv4`,
`accessIPv6`, `hostId`, `OS-DCF:diskConfig`, and `progress` are present
with `addresses` reduced to `version` and `addr`. `adminPass` holds the
supplied password, or a generated 12-character password when the request
omits it, because Nova returns it by default. See the [Nova rebuild
response schema], [Nova instance password option], and [Nova password
generation].

Below microversion 2.93, a server that boots from a volume can only be
rebuilt with the image its root volume was created from; see [Rebuild a
volume-backed server](compute-microversion-changes.md#rebuild-a-volume-backed-server).
Its `image` stays `""`. See the [Nova
volume-backed rebuild check].

### Use current image RAM requirements

See [Rebuild after changing image RAM requirements](compute-rebuild-minimum.md)
to change the existing image's minimum, observe an unchanged server after
a capacity rejection, and retry after lowering the requirement.

See [Image disk configuration annotations](compute-image-disk-config.md)
for current-image AUTO restrictions and inheritance when the rebuild omits
`OS-DCF:diskConfig`.

### Read disk configuration

See [Server disk configuration views](compute-disk-config.md) for the
required AUTO/MANUAL field in ordinary GET and detailed lists, including
live versus retained detail behavior.

### Rejected rebuild requests

Nova checks the request in this order:

| Condition | Status and message |
| --- | --- |
| Invalid request body | `400` |
| Unknown server | `404` |
| Server with an [emulated TPM](#servers-with-guest-security-settings) | `400` |
| Locked server | `409` `Instance {server_id} is locked` |
| Server not `ACTIVE`, `SHUTOFF`, or `ERROR` | `409` `Cannot 'rebuild' instance {server_id} while it is in vm_state {state}` |
| A task in progress, such as a held snapshot | `409` with `task_state {task}` |
| Unknown or invisible image, or an unknown image in its `kernel_id` or `ramdisk_id` | `400` `Cannot find image for rebuild` |
| `AUTO` disk config on an image with `auto_disk_config` `disabled` | `400` `Requested image {image_id} has automatic disk resize disabled.` |
| Unknown `hw_architecture` on the image | `400` `Architecture name '{name}' is not recognised` |
| Another image for a volume-backed server below 2.93 | `400` `Image {image_id} is unacceptable: Unable to rebuild with a different image for a volume-backed server.` |
| More than 128 metadata items | `403` `Maximum number of metadata items exceeds 128` |
| Image with `cinder_encryption_key_id` | `400` `Image {image_id} is unacceptable: Direct booting of an image uploaded from an encrypted volume is unsupported.` |
| Image not `active` | `400` `Image {image_id} is not active.` |
| `img_config_drive` other than `optional` or `mandatory` | `500` naming `nova.exception.InvalidImageConfigDrive` |
| Flavor RAM below the image `min_ram` | `400` `Flavor's memory is too small for requested image.` |
| `hw:virtio_packed_ring` and `hw_virtio_packed_ring` with different values | `400` |
| Image size or `min_disk` above the flavor's root disk | `400` with both sizes in bytes |
| Flavor without a root disk, for a member | `403` `Only volume-backed servers are allowed for flavors with zero disk.` |
| [Guest settings](#flavor-and-image-guest-settings) that conflict | `400` |
| A server volume is not `in-use` | `400` `Invalid volume: volume '{volume_id}' status must be 'in-use'. Currently in '{status}' status` |
| A server volume that was deleted after Cinder lost its attachment | `500` naming `nova.exception.VolumeNotFound` |
| Another image that changes the [NUMA topology](#flavor-and-image-guest-settings) | `400` `An instance's NUMA topology cannot be changed as part of a rebuild. The image provided is invalid for this instance.` |

A volume-backed server compares the image `min_disk` with its root volume
size instead of the flavor. A rejected request leaves the server unchanged
and records no action. See the [Nova rebuild errors], [Nova state check],
[Nova rebuild checks], and [Nova rebuild image checks].

The response reports `status` `REBUILD`, because Nova renders the server
with task state `rebuilding` before its compute service starts. SandStack
completes the rebuild before it answers, as it does for
[builds](#wait-for-the-server) and [resizes](compute-resize.md), so later
reads report the final `ACTIVE` or `SHUTOFF` status. Wait with
`servers.WaitForStatus` for `ACTIVE` or `SHUTOFF`.

### Rebuilds that fail after acceptance

A rebuild that is [held](compute-actions.md) can meet volumes that changed
after the request. Nova [reserves each volume
again](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4261-L4300)
in mapping order and stops at the first that Cinder refuses:

- The server goes to `ERROR` with Cinder's refusal under fault code `400`, or
  `404` for a deleted volume. The `compute_rebuild_instance` event fails.
- The volumes before the refused one are `reserved` with new attachments. The
  others keep theirs. A volume whose attachment Cinder lost gets a new one.
- The server keeps its host, ports and launch time. [Placement](placement.md)
  drops its allocation, as for [every failed
  rebuild](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4050-L4058).

## Change a server's security groups

Use `secgroups.AddServer` and `secgroups.RemoveServer` from
`openstack/compute/v2/secgroups` in Gophercloud v2.15.0 with a group name
or ID. They send `POST /servers/{server_id}/action` with
`{"addSecurityGroup":{"name":"..."}}` or
`{"removeSecurityGroup":{"name":"..."}}`. A successful request returns
`202` with an empty body. `name` is a required nonempty string and the
action object accepts no other field. See the [Nova security group
action controller], [Nova security group action schema], and
[Gophercloud server security group operations].

Nova resolves the value through Neutron with the caller's token. A group
whose ID equals the value wins, including a group
[shared through RBAC](network-security-group-rbac.md) and, for `admin`, any
project's group. Otherwise the value must match exactly one group name in the
token's project, so shared groups are not found by name. Add appends the group to every port bound to the server, in
the server's port order, and remove takes it off every port that has it.
A port that also holds a group the caller cannot see makes Neutron refuse
its update, and the action returns `500` naming
`neutronclient.common.exceptions.NotFound`. Ports updated before it keep the
change. See the [Neutron port group check].
Neither action checks the lock, the server state, or a task in progress,
and neither records a [server action](compute-actions.md). See [Nova add
to instance], [Nova remove from instance], and [neutronclient name or ID
lookup].

Use `secgroups.ListByServer` to read
`GET /servers/{server_id}/os-security-groups`. It returns `200` with a
`security_groups` array that repeats each group once per port that has
it, ordered by `tenant_id` and then `name`. Each group has `id`, `name`,
`description`, `tenant_id`, and `rules`. Only ingress rules appear, each
with `id`, `parent_group_id`, `ip_protocol`, `from_port`, `to_port`,
`group`, and `ip_range`. A rule with a remote group sets `group` to the
remote group's `name` and `tenant_id` and leaves `ip_range` empty. Other
rules set `ip_range.cidr` to the remote prefix, or `0.0.0.0/0` without
one, and leave `group` empty. A TCP or UDP rule without a port range
reports `1` to `65535`, another protocol without a range reports `-1`,
and a rule without a protocol reports `null` ports. Version 2.1 ignores
query parameters. The list holds the groups the caller can read, shared
ones included. See the [Nova server security group list], [Nova
security group format], [Nova Neutron group conversion], and [Nova
instance group bindings].

The group-list read and add/remove actions decode the server ID path
segment once. Send group names or canonical UUIDs in the JSON `name` field.
The list reads current port memberships and leaves server detail read
controls untouched.

[Server detail](#read-the-server) lists the changed groups in
`security_groups` on the next read.

### Rejected security group requests

Nova checks the request in this order:

| Condition | Status and message |
| --- | --- |
| Invalid request body | `400` |
| Unknown server | `404` |
| Name of only whitespace | `400` `Security group name cannot be empty` |
| No group matches | `404` `Security group {name} is not found for project {project_id}` |
| More than one group has the name | `409` `Multiple security_group matches found for name '{name}', use an ID to be more specific.` |
| No port is bound to the server | `404` `instance_id {server_id} could not be found as device id on any ports` |
| Add to a port with port security disabled or no fixed IP | `400` `Network requires port_security_enabled and subnet associated in order to apply security groups.` |
| Add a group a port already has | `400` `Invalid input for operation: Invalid input for security_groups. Reason: Duplicate items in the list: '{group_id}'..` |
| Add a stateless group to a port with a stateful group, or the reverse | `409` with the Neutron conflict message |
| Remove a group that no port has | `404` `Security group {name} not associated with the instance {server_id}` |

Nova updates the ports one at a time, so an add rejected on a later port
leaves the group on the earlier ports. See the [Nova security group
requirements], [Nova security group exceptions], [Neutron port security
group attribute], [neutron-lib list validation], [neutron-lib input
error], and [neutronclient unique match error].

## Attach and detach interfaces

Use `openstack/compute/v2/attachinterfaces` in Gophercloud v2.15.0.
`attachinterfaces.List` reads `GET /servers/{server_id}/os-interface` and
`attachinterfaces.Get` reads `GET /servers/{server_id}/os-interface/{port_id}`.
Both return `200`. The list wraps the entries in `interfaceAttachments` and
show wraps one entry in `interfaceAttachment`. Each entry has `port_state`,
`fixed_ips`, `port_id`, `net_id`, and `mac_addr`. `fixed_ips` holds the
port's `subnet_id` and `ip_address`, or is empty for a port without an
address. `port_state` is the Neutron port `status`. Nova adds `tag` to the response only from version 2.70,
so v2.1 omits it; see [Device tags in attachment
views](compute-microversion-changes.md#device-tags-in-attachment-views). Version 2.1 ignores list and show query parameters. See
the [Nova interface controller], [Nova interface view], [Nova interface
response schema], and [Gophercloud interface operations].

The list asks Neutron for the project's ports whose `device_id` is the
server, in the Neutron port list order. Show reads the port from Neutron
and returns `404` `Instance {server_id} does not have a port with id {port_id}`
when the port belongs to another device or to none. A port that Neutron
cannot find returns `404` `Port id {port_id} could not be found.`

Interface operations decode their server ID path segment once; show and
delete also decode the port ID once. Send canonical UUIDs in JSON `net_id`
and `port_id` fields. List and show read live port state independently of
server detail controls. See [Compute path handling](compute.md) and
[Nova interface mutation identifiers].

`attachinterfaces.Create` sends `POST /servers/{server_id}/os-interface`
with `{"interfaceAttachment":{"port_id":"..."}}` or
`{"interfaceAttachment":{"net_id":"...","fixed_ips":[{"ip_address":"..."}]}}`.
`net_id` and `port_id` are UUIDs, and `fixed_ips` holds exactly one object
with an IPv4 or IPv6 `ip_address`. The schema accepts no other field, so
v2.1 rejects `tag`, which SandStack accepts from version 2.49; see
[Tagged attachments](compute-microversion-changes.md#tagged-attachments). A body without
`interfaceAttachment`, or with an empty one, selects the project's only
network. A successful request returns `200` with the new
`interfaceAttachment`, the same body as show. A refused body carries Nova's
schema validation message. See the [Nova interface
request schema].

With `port_id`, Nova binds the existing unbound port to the server. With
`net_id`, Nova creates a port on the network with the requested address
or the next free one, and the project's `default` security group. Nova
deletes the ports it created when they are detached or the server is
deleted, and unbinds the ports it was given, as [Delete a
server](#delete-a-server) describes. [Server detail](#read-the-server)
lists the port's addresses under its network on the next read. See [Nova
attach interface], [Nova port validation], [Nova network validation], [Nova
port creation], and [Nova port deallocation].

`attachinterfaces.Delete` sends `DELETE /servers/{server_id}/os-interface/{port_id}`
and returns `202` with an empty body. Nova queues the detach for the
compute service and answers before it runs. SandStack completes attach and
detach before it responds, so the next read shows the result. The compute
service fails a detach of a port that is not attached to the server
without changing it. The API has already returned `202`, so SandStack also
returns `202`. The `compute_detach_interface` event reports `Error` with
`Port {port_id} is not attached`, and the server records a `404`
[fault](compute-faults.md#fault-fields-and-history) with that message. See [Nova detach interface], [Nova
detach cast], and [Nova compute detach].

Networking can refuse to delete a port that Nova created, for example one
holding another project's floating IP that the caller cannot disassociate.
The detach still returns `202`, but the port stays bound and listed, the
`compute_detach_interface` event reports `Error`, and the server records a
`500` `Conflict` [fault](compute-faults.md#fault-fields-and-history) without
changing its status. See [Nova port deallocation].

Attach and detach require an unlocked server that is `ACTIVE`, `PAUSED`,
or `SHUTOFF` with no task in progress. Each records an `attach_interface`
or `detach_interface` [server action](compute-actions.md) once the lock and
state checks pass. Nova records the action before it looks up the port or
network, so a later rejection still leaves the record, and a detach of a
port that is not attached records one too. See [Nova interface state
checks].

### Rejected interface requests

Nova checks the request in this order:

| Condition | Status and message |
| --- | --- |
| Invalid request body | `400` |
| Unknown server | `404` |
| Both `net_id` and `port_id` | `400` `Must not input both network_id and port_id` |
| `fixed_ips` without `net_id` | `400` `Must input network_id when request IP address` |
| Locked server | `409` `Instance {server_id} is locked` |
| Server not `ACTIVE`, `PAUSED`, or `SHUTOFF`, or a task in progress | `409` `Cannot '{action}' instance {server_id} while it is in vm_state {state}`, where `{action}` is `attach_interface` or `detach_interface` |
| Unknown or invisible port | `404` `Port id {port_id} could not be found.` |
| Visible port of another project than the server's | `400` `Port {port_id} not usable for instance {server_id}.` |
| Port bound to a device | `409` `Port {port_id} is still in use.` |
| `net_id` that names no network | `500`, ending in `<class 'oslo_messaging.rpc.client.RemoteError'>` ([Nova network lookup]) |
| Network the caller cannot see | `404` `Network {network_id} could not be found.` |
| No `net_id` or `port_id` and no project network | `400` `No specific network was requested and none are available for project '{project_id}'.` |
| No `net_id` or `port_id` and more than one project network | `400` `Multiple possible networks found, use a Network ID to be more specific.` |
| External network that is not shared, unless the caller is an administrator | `403` `It is not allowed to create an interface on external network {network_id}` |
| Network with port security and no subnet | `400` `Network requires port_security_enabled and subnet associated in order to apply security groups.` |
| Requested address outside the network's subnets | `500`, ending in `<class 'nova.exception_Remote.InvalidInput_Remote'>` |
| Requested address already allocated | `409` `Fixed IP {address} is already in use.` |
| No free address on the network | `400` `No fixed IP addresses available for network: {network_id}` |
| No port quota left for a new port | `403` `Maximum number of ports exceeded` ([Nova interface errors]) |

The `500` messages start `Unexpected API Error.`: the [Nova interface
handler](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/attach_interfaces.py#L144-L213)
does not map these errors, and nova-api receives them from nova-compute as
remote classes.

[Nova network lookup]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L2177-L2218

Detach checks only the server, the lock, and the state. See the [Nova
interface exceptions] and [Nova invalid state conflict].

## Delete a server

Use `servers.Delete`, which sends `DELETE /servers/{server_id}`. Nova
v2.1 returns `204` with an empty body and `Content-Type: application/json`
in any server state, including `BUILD` and `ERROR`. A locked server
returns `409` and an unknown server returns `404` `Instance {server_id}
could not be found.`, the message every server-scoped request uses.
`os-start` and `os-stop` on an ID that no server ever had return `404`
`Instance {server_id} has no mapping to a cell.` instead, because Nova
looks up the instance mapping first and keeps the mappings of deleted
servers. On a server with no host, such as one whose build is held or failed,
or a shelved server whose state was reset to `active`, `os-start` and
`os-stop` return `409` `Instance {server_id} is not ready`,
as [Nova's host check](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L215-L236)
does before the state check. Fault responses use `application/json; charset=UTF-8`, as
Nova's fault wrapper does; other responses use `application/json`. See the [Nova delete handler] and [Nova delete checks].

The URL's server ID is decoded once. An equivalent encoded UUID deletes
the same server and performs the cleanup below. Double-encoded ID text
keeps its literal percent sequence and receives `404`.

SandStack completes the deletion before it responds:

- Attached volumes become `available`.
- Bound ports that existed before the server lose their `device_id` and
  `device_owner` and keep their floating IPs.
- Ports created for the server are deleted, which disassociates their
  floating IPs. As [Nova
  does](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L1834-L1858),
  SandStack finds them by `device_id`. A port whose `device_id` was changed
  in Networking survives, and one that was pointed at the server there is
  deleted too.

A server that was never scheduled to a host, such as one in a held build, is
deleted even if Networking refuses to delete one of its ports, for example a
trunk parent. That port is kept and unbound, since [Nova's delete while
booting](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2489-L2513)
deletes no ports.

Networking can refuse to delete a port that was created for the server, for
example when the caller is not an administrator and another project's
floating IP is associated with it. SandStack releases the other ports and
keeps the refused one, along with the server's volumes and shares. As
[Nova's port cleanup](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L1818-L1858)
and [compute delete](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L3138-L3167)
do, the result depends on where the delete runs:

- For a server on a compute host, the request still returns `204`. The server
  becomes `ERROR` with a fault of code `500` and message `Conflict`, and the
  `delete` action and its `compute_terminate_instance` event are marked as
  failed. The server can be deleted again once the port can be.
- For a shelved offloaded server, or while the compute service is down, the
  [API runs the delete](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2738-L2764).
  It returns `500` naming `neutronclient.common.exceptions.Conflict`, keeps
  the server with task state `deleting`, and records no `delete` action. A
  shelved server's image is already deleted. Once the compute service is up
  again, a server on its host [ignores further
  deletes](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2602-L2622)
  with `204` until its state is reset.

SandStack leaves the fault's `details` out, which Nova shows to
administrators as a traceback.

Subsequent detail reads, actions, and deletes return `404`, and lists omit
the server. Nova shows actions of deleted servers only from microversion
2.21, so no `delete` record is observable at v2.1. See the [Nova network
deallocation].

[Reset the sandbox](reset.md) removes created servers, restores the
fixture server if it was deleted, and stops holding builds.

## Soft deletion

`SANDSTACK_RECLAIM_INSTANCE_INTERVAL` stands for Nova's
[`reclaim_instance_interval`](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conf/compute.py#L1155-L1168)
and is `0` by default, so servers are deleted at once as described above. With
a positive number of seconds, `DELETE` makes a server `SOFT_DELETED` with
`OS-EXT-STS:vm_state` `soft-delete`. Nova [powers the guest
off](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3636-L3681),
so the power state becomes `4`. The server keeps its ports,
floating IPs, volumes and shares, and `GET /servers/{server_id}` still returns
it. Its `delete` action has the event `compute_soft_delete_instance`. As in
[Nova's delete](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2473-L2660):

- Deleting a `VERIFY_RESIZE` server confirms the resize first, and deleting a
  `SHELVED` server deletes its shelve image.
- Repeating the `DELETE` records another action and restarts the interval.
- A server that never became `ACTIVE` is deleted at once. So is a server that
  is `SHELVED_OFFLOADED` or whose compute service is down, but its record keeps
  the state `SOFT_DELETED` in lists of deleted servers.

[`restore`](compute.md#force-delete-and-restore) returns the server to `ACTIVE`
with power state `1`, even if it was stopped, and `forceDelete` deletes it.
Volumes can still be attached and detached; most
other actions return `409`.

A soft-deleted server counts toward neither the instance, core and RAM quotas
nor the server group member quota. It is absent from its group's `members` and
does not occupy the host for `anti-affinity`. Lists treat it as a
[deleted server](compute-pagination.md#deleted-servers).

Once the server has been deleted for longer than the interval, SandStack
deletes it before it answers the next service request. [Nova's periodic
task](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L11132-L11158)
runs about once a minute instead. As there, reclaiming records no action, and
waits while the compute service is down. If Networking refuses to delete a
port, such as a trunk parent, the server becomes `ERROR` without a fault and is
[not reclaimed again](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3138-L3167).

## Omissions

SandStack validates and stores every [scheduler
hint](compute-server-groups.md#scheduler-hints), but only `group` affects
placement, and a non-empty array of group IDs returns `400`.
`availability_zone` accepts only the listed `nova` zone; see
[Availability zones in the Compute sandbox](compute-availability-zones.md). Fields added
after v2.1, such as `description`, `tags`, or network `tag`, and the
`auto` and `none` network values also return `400`, as Nova v2.1 does.

A true `preserve_ephemeral` is accepted and the rebuild then fails in compute,
as [Nova's default rebuild](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L3811-L3814)
does: the server goes to `ERROR` with fault code `400`. Fields added
after v2.1, such as `description`, `key_name`, `user_data`, and
`hostname`, also return `400` below their microversion, as Nova does. On
rebuild, SandStack does not verify image signatures against trusted
certificates.

The security group actions answer the duplicate and connection state
cases with the Neutron message alone. Nova appends the Neutron request IDs
to these messages, which SandStack omits because no separate Neutron
request takes place. Schema errors return `400` with Nova's validation message.
A server create takes a shared group by ID, not by name. An `admin` create may
name the ID of another project's unshared group, and the build then fails with
the same faults as another project's port. The reason for a forced host is
`Security group {security_group_id} not found.` Without networks, the build
never reads the group and succeeds. See the [Nova create lookup].

Interface attachments have no `tag` at v2.1. An address outside the
network's subnets returns `500` naming
`nova.exception_Remote.InvalidInput_Remote`, as Nova does not expect that error. Virtual interface records, PCI and accelerator ports, QoS resource
requests, and DNS names are not modeled.

## Verification

### Reference run

The conformance scenarios `compute-server-lifecycle` and
`compute-flavors-keypairs` were compared with DevStack (Nova
`20e4cd8ba54b624cddadc720573483972b8ff528`, `VIRT_DRIVER=fake`, Neutron
ML2/OVN) at the default microversion 2.1 through Gophercloud v2.15.0. They
boot a server with a key pair and metadata, read it through detail, the
detailed list with name and status filters, the summary list, and its
addresses, rename it, merge, read, write, delete, and replace metadata,
stop, start, and soft reboot it with the wrong-state conflicts, list its
actions, reject an unknown flavor and image, hide it from the second
project's show, delete, stop, and list, and delete it. They also read the
`m1.tiny` flavor and its extra specs, the availability zones, and import,
read, list, duplicate, hide from the second user, and delete a key pair.

Observations that shaped this behavior: server detail at 2.1 carries
`OS-SRV-USG:launched_at` with six fractional digits and no zone,
`OS-SRV-USG:terminated_at` `null`, empty access IPs and `config_drive`,
a 56-digit `hostId`, and `progress` `0`; `created` and `updated` have no
fraction; an empty `204` carries `application/json`; faults carry
`charset=UTF-8`; and `rxtx_factor` is `1.0`. The remaining differences
are DevStack's `hw_rng:allowed` extra spec on its default flavors and the
database-assigned key pair `id`, both allow-listed as deployment values.

The raw HTTP regressions are `go test ./internal/api/server -run
'TestNovaServerViewWireFields|TestNovaServerDeleteAndNotFoundWire|TestNovaComputeNotFoundMessagesWire|TestNovaPowerActionConflictAndMappingWire|TestNovaKeyPairConflictAndFlavorFactorWire' -count=1`.

The scenarios `compute-server-states`, `compute-server-resize-rebuild`,
`compute-server-networking`, `compute-server-groups-limits`, and
`compute-server-volumes` were compared with the same deployment, which
also runs Cinder with LVM. They pause, suspend, lock, and rescue a server
and reverse each action, with the repeated-action, wrong-state, locked,
second-project, and unknown-server errors; read console output and the
action list; reject resizes to the same or an unknown flavor, then resize
and revert, resize and confirm, rebuild with a new name and metadata,
reject an unknown rebuild image, snapshot the server, and shelve and
unshelve it. They attach and detach an existing port through
`os-interface`, add and remove a Neutron security group, create an
anti-affinity server group, boot a member into it, read limits, reject an
unknown policy, and probe volume attachment errors for unattached,
unknown, and second-project requests and an invalid device.

Observations that shaped this behavior: locked servers return `Instance
{server_id} is locked`; a rebuild response reports `REBUILD`; `createImage`
answers with the bare `text/html; charset=UTF-8` response; a
`SHELVED_OFFLOADED` server reports an empty availability zone; an unknown
server group policy and an invalid attachment device return Nova's schema
messages; and attachment lookups return `Instance {server_id} is not
attached to volume {volume_id}` or `Volume {volume_id} could not be found.`
The remaining differences are allow-listed: the fake driver's power states
for paused, suspended, and rescued servers and its fixed console text,
DevStack's `NoopQuotaDriver` limits of `-1`, and the `//images` snapshot
`Location` from its Glance endpoint. The fake driver never uploads snapshot
data, so the scenario checks the snapshot's properties without waiting for
`active`. DevStack's LVM backend failed to export volumes over iSCSI, so a
successful attachment and boot from volume were not observed; the duplicate
attachment `400` follows the Nova source.

The raw HTTP regressions for these scenarios are `go test
./internal/api/server -run
'TestNovaLockedServerConflictMessagesWire|TestNovaDuplicateVolumeAttachmentWire|TestNovaVolumeAttachmentErrorMessagesWire|TestNovaServerGroupPolicyEnumMessageWire|TestNovaRebuildWire|TestNovaShelveWire|TestNovaCreateImageWire'
-count=1`.

### Unit and HTTP checks

Run `go test ./internal/api/server -run 'Boots|ServerCreateAndDelete|BuildControls|BootFromVolume|HeldVolume' -count=1`
and `go test ./internal/app/compute -run TestServers -count=1`. The
Gophercloud tests boot servers on the default network, a network UUID,
and an existing port, wait with `servers.WaitForStatus`, and check detail,
lists, addresses with floating IPs, security groups, key name, metadata,
and the Neutron ports. They delete the servers and check the `404`, the
deleted and unbound ports, floating IP disassociation, and the detached
volume. Raw HTTP checks the `202` response fields and `Location`, the
`400`, `403`, and `409` cases, the locked delete, the `204` delete, and the
build controls before and after each outcome. The volume boot tests use
Gophercloud to boot from an existing volume and from an image, and check
the root attachment, the volume state, the image metadata, the rejected
root detach, and `delete_on_termination` on delete. Raw HTTP checks the
block device `400` cases, `"image": ""`, and the reserved volume of a
held build. The application tests check the validation order, build
failures, and port and volume release against the pinned Nova source.

Encoded build-control tests observe held builds through Gophercloud,
finish each outcome using an encoded control URL, and check same-outcome
retries and opposite-outcome conflicts. Rejected admin headers and
double-escaped IDs preserve the complete pending server response. These
checks exercise SandStack's own completion API.

For rebuild, run `go test ./internal/api/server -run Rebuild -count=1`
and `go test ./internal/app/compute -run 'TestServersSuite/.*Rebuild' -count=1`.
The Gophercloud test snapshots a server, rebuilds it from the snapshot
with a new name, metadata, and password, and checks the response, the
detail, and the `rebuild` action. Raw HTTP checks the schema `400` cases,
the unknown image `400`, the unknown server `404`, the `409` messages for
paused and locked servers, and the `202` response fields, `Location`,
generated password, disk config, and action record for a stopped server
that stays `SHUTOFF`. The application tests check the validation order,
metadata replacement, the image properties, stopped and failed servers,
and the volume-backed image check against the pinned Nova source.

For security groups, run `go test ./internal/api/server -run 'ServerSecurityGroup' -count=1`
and `go test ./internal/app/compute -run 'TestServersSuite/.*SecurityGroup' -count=1`.
The Gophercloud test adds a group by name, checks the Neutron port, the
listed groups and rule fields, and server detail, then removes the group
by ID and checks the `404` for a second remove. Raw HTTP checks the schema
`400` cases before the server lookup, each rejection in the table, the
`202` empty bodies on a locked server, and the list fields, `null` ports,
and remote group of the default group's rules. The
application tests check two ports, the repeated and ordered list, the
rule port defaults, and that rejected requests leave the ports unchanged,
against the pinned Nova source.

For interfaces, run `go test ./internal/api/server -run 'ServerInterface' -count=1`
and `go test ./internal/app/compute -run 'TestServersSuite/.*Interface' -count=1`.
The Gophercloud test attaches a network with a fixed address and an
existing port, checks the entries, the Neutron ports, show, list, and the
three server addresses, then detaches both and checks that the created
port is gone, the existing port is unbound, and the actions are recorded.
Raw HTTP checks the list and show fields, the show `404` messages, the
schema `400` cases before the server lookup, each attach rejection in the
table and which ones record an action, the `500` for an address outside
the subnets, the empty body that selects the only network, the `202`
empty bodies of detach including a port that is not attached, and the
lock and state conflicts. The application tests
check port ownership on detach and server deletion, the rejection order,
the recorded actions, and the stopped server, against the pinned Nova
source.

Encoded live-network reads follow Nova
`1163791aba29c321054c0e08f053d2e0fb6d763b`, verified as the latest upstream
commit when added. SDK and HTTP regressions cover server and child-port
IDs, current IP/interface/group values after a new attachment, and retained
detail snapshots and failures. They also check double encoding and the
existing lookup and authentication boundaries. These checks run against
SandStack; no reference OpenStack deployment was observed for this flow.
Network mutation path regressions use the SDK to attach and detach through
encoded IDs and verify both interface removal and the Neutron port's
deletion or unbinding. They also cover literal group names in JSON,
lock/state checks, rejected body UUIDs, and detail-failure independence.

Rebuild path regressions exercise an encoded server ID through
Gophercloud and both HTTP URL layouts. They check the canonical identity
and Location, literal names and metadata, preserved attachments, detail
failure independence, and authentication, ownership, lock, and state
errors. These checks follow Nova
`d215fcbb9b1b4912938db7f1fac96b21c3876f66`, verified as the latest upstream
commit when added. They run against SandStack without a reference
OpenStack deployment.

[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Nova create schema]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/schemas/servers.py#L154-L230
[Nova create handler]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/servers.py#L700-L923
[Gophercloud create options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L441-L516
[Nova create view]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/views/servers.py#L78-L99
[Nova password generation]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/utils.py#L217-L250
[Nova image metadata check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L365-L373
[Nova create errors]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/servers.py#L835-L910
[Nova create checks]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L1140-L1162
[Nova network checks]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/network/neutron.py#L2523-L2623
[Nova image status check]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L745-L746
[Nova port creation]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/network/neutron.py#L1000-L1060
[Nova available networks]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/network/neutron.py#L424-L461
[Nova requested network checks]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/servers.py#L417-L478
[Nova build network checks]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/network/neutron.py#L976-L1046
[Nova block device schema]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/schemas/servers.py#L21-L85
[Nova block device processing]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/block_device.py#L174-L225
[Gophercloud block device options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L336-L386
[Nova volume boot metadata]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/block_device.py#L615-L695
[Nova flavor and image checks]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L749-L929
[Nova boot image checks]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L745-L869
[Nova block device validation]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L1985-L2074
[Cinder attachment reservation]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/volume/api.py#L2441-L2470
[Nova volume creation]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/virt/block_device.py#L445-L470
[Cinder attachment view]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/v3/views/volumes.py#L106-L125
[Nova server image view]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/views/servers.py#L621-L650
[Nova root detach check]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/volume_attachments.py#L411-L428
[Nova BDM cleanup]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L2695-L2724
[Nova block device attach order]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/block_device.py#L963-L971
[Nova create block device faults]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L858-L900
[Nova root device name check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1008-L1025
[Nova libvirt device names]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/libvirt/driver.py#L13548-L13567
[Nova block device build]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/block_device.py#L875-L908
[Nova source checks]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2036-L2080
[Nova image block devices]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L954-L1067
[Nova legacy mapping]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L305-L344
[Nova image mappings]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1893-L1930
[Nova disk limit]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L160-L210
[Nova missing names]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2204-L2213
[Nova resized swap]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5316-L5358
[Nova device bus]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L219-L285
[Nova CD-ROM bus]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L219-L286
[Nova disk mapping]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/libvirt/blockinfo.py#L567-L706
[Nova flavor block devices]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L977-L992
[Nova local disk limits]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2089-L2117
[Nova cell0 block devices]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/conductor/manager.py#L1650-L1655
[Nova build cleanup]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/manager.py#L3340-L3368
[Nova block device preparation failure]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/manager.py#L2963-L2969
[Gophercloud WaitForStatus]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/util.go#L11-L24
[Nova build state]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L2155-L2159
[Nova address hiding]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/views/servers.py#L609-L619
[Nova scheduler failure]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/scheduler/manager.py#L565-L572
[Nova server view]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/views/servers.py#L263-L345
[Nova address view]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/views/ips.py#L27-L53
[Nova security group bindings]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/network/security_group_api.py#L521-L563
[Nova update view]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/servers.py#L1046-L1076
[Nova rebuild schema]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/schemas/servers.py#L408-L430
[Nova rebuild handler]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L1239-L1423
[Gophercloud rebuild]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L751-L815
[Nova rebuild API]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L3694-L3913
[Nova rebuild image properties]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L691-L706
[Nova rebuild completion]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/manager.py#L4082-L4094
[Nova rebuild response schema]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/schemas/servers.py#L1798-L1919
[Nova instance password option]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/conf/api.py#L351-L358
[Nova volume-backed rebuild check]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L3758-L3800
[Nova rebuild errors]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L1338-L1371
[Nova state check]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L142-L180
[Nova rebuild checks]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L1077-L1092
[Nova rebuild image checks]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L723-L894
[Nova delete handler]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L925-L957
[Nova delete checks]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L2818-L2824
[Nova network deallocation]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/network/neutron.py#L1841-L1876
[Neutron port group check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py#L1204-L1234
[Nova security group action controller]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/security_groups.py#L401-L468
[Nova security group action schema]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/schemas/security_groups.py#L106-L144
[Gophercloud server security group operations]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/secgroups/requests.go#L182-L193
[Nova create lookup]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L851-L903
[Nova add to instance]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/network/security_group_api.py#L587-L647
[Nova remove from instance]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/network/security_group_api.py#L650-L709
[neutronclient name or ID lookup]: https://github.com/openstack/python-neutronclient/blob/11.6.0/neutronclient/v2_0/client.py#L418-L492
[Nova server security group list]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/security_groups.py#L368-L398
[Nova security group format]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/security_groups.py#L46-L135
[Nova Neutron group conversion]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/network/security_group_api.py#L257-L290
[Nova instance group bindings]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/network/security_group_api.py#L521-L575
[Nova security group requirements]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/network/security_group_api.py#L578-L584
[Nova security group exceptions]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/exception.py#L1131-L1158
[Neutron port security group attribute]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/extensions/securitygroup.py#L288-L295
[neutron-lib list validation]: https://github.com/openstack/neutron-lib/blob/5.0.0/neutron_lib/api/validators/__init__.py#L194-L209
[neutron-lib input error]: https://github.com/openstack/neutron-lib/blob/5.0.0/neutron_lib/api/attributes.py#L208-L237
[neutronclient unique match error]: https://github.com/openstack/python-neutronclient/blob/11.6.0/neutronclient/common/exceptions.py#L258-L260
[Nova interface controller]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/attach_interfaces.py#L67-L142
[Nova interface mutation identifiers]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/attach_interfaces.py#L149-L241
[Nova interface view]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/attach_interfaces.py#L34-L49
[Nova interface response schema]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/schemas/attach_interfaces.py#L70-L143
[Gophercloud interface operations]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/attachinterfaces/requests.go
[Nova interface request schema]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/schemas/attach_interfaces.py#L19-L50
[Nova attach interface]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/attach_interfaces.py#L144-L214
[Nova port validation]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/network/neutron.py#L713-L789
[Nova network validation]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/network/neutron.py#L914-L998
[Nova port creation]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/network/neutron.py#L472-L561
[Nova port deallocation]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/network/neutron.py#L1878-L1918
[Nova detach interface]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/attach_interfaces.py#L216-L243
[Nova detach cast]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/rpcapi.py#L706-L711
[Nova compute detach]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L8725-L8752
[Nova port deallocation]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L8405-L8418
[Nova interface exceptions]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/exception.py#L895-L1019
[Nova interface state checks]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L5492-L5552
[Nova invalid state conflict]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/common.py#L330-L346
[Nova multiple create checks]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2235-L2280
[Nova instance naming]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2120-L2160
[Nova instance quota check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L1134-L1230
[Nova interface errors]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/attach_interfaces.py#L149-L214
[Nova port quota check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L2674-L2711
[Nova config drive request check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L707-L720
[Nova config drive requirement]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/configdrive.py#L156-L181
[Nova access IP schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L484-L492
[Nova access IP handling]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/helpers.py#L91-L94
[Nova personality schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L499-L512
[Nova injected file quota]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L479-L528
[Nova build retry]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2535-L2609
[Nova port ownership check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L706-L770
[Neutron port policies]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/port.py#L380-L396
[Nova API block device format]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L174-L223
