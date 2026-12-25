# Rescue servers in the Compute sandbox

[Compute sandbox](compute.md)

Use Nova v2.1 `rescue` to put a server into rescue mode, then return it
with `unrescue`. Start with a server from
[Boot and delete servers](compute-servers.md). A volume-backed server needs
[microversion 2.87](#rescue-a-volume-backed-server).

## Rescue a server

Use `servers.Rescue` in Gophercloud v2.15.0 with `servers.RescueOpts`. It
sends `POST /servers/{server_id}/action` with `{"rescue":{...}}`, where
`adminPass` and `rescue_image_ref` are omitted when empty, and reads
`adminPass` from the response. See [Gophercloud rescue].

Nova accepts `null` or an object with only these optional fields:

| Field | Rule |
| --- | --- |
| `adminPass` | String |
| `rescue_image_ref` | UUID string |

Another field or type returns `400` before Nova looks up the server. See
the [Nova rescue schema].

An accepted rescue returns `200` with `{"adminPass": "..."}`. The value is
the requested `adminPass`, or a generated 12-character password when the
request omits it, because Nova's `enable_instance_password` defaults to
`true` and `password_length` to `12`. SandStack draws generated passwords
from the same injected generator as server creation and rebuild. See the
[Nova rescue handler], the [Nova password option], and the [Nova password
length].

The server then reports `RESCUE` with `OS-EXT-STS:vm_state` `rescued`,
power state `1`, and no task state, whether it was `ACTIVE`, `SHUTOFF`, or
`ERROR` before. Nova shows a fault only for `ERROR` and `DELETED`
servers, so a rescued server's detail has no `fault`. The `image` field
keeps the boot image. The request records a `rescue`
[server action](compute-actions.md). Use `?status=RESCUE` to find rescued
servers in lists. See the [Nova rescue API], the [Nova rescue on
compute], the [Nova status mapping], and the [Nova fault statuses].

### Rejected rescue requests

After the schema, Nova checks these conditions in order:

| Condition | Status and message |
| --- | --- |
| Unknown server | `404` |
| Server with an [emulated TPM](compute-servers.md#servers-with-guest-security-settings) | `400` |
| Locked server | `409` `Instance {server_id} is locked` |
| Server not `ACTIVE`, `SHUTOFF`, or `ERROR` | `409` `Cannot 'rescue' instance {server_id} while it is in vm_state {state}` |
| A task in progress, such as a held snapshot | `409` with `task_state {task}` |
| `rescue_image_ref` names an image with a [property value Nova cannot read](compute-servers.md#image-property-values) | `500` naming `ValueError`, or `nova.exception.Invalid` for a malformed `hw_numa_cpus.N`. See the [rescue image check](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5030-L5060). |
| `rescue_image_ref` names no visible image, or an image with a `block_device_mapping` property | `400` `Requested rescue image '{image_id}' is not supported` |
| The root volume or an attached volume is not `in-use` | `409` `Invalid volume: volume '{volume_id}' status must be 'in-use'. Currently in '{status}' status` |
| A server volume that was deleted after Cinder lost its attachment | `500` naming `nova.exception.VolumeNotFound` |
| Volume-backed server below 2.87, or a rescue image without `hw_rescue_bus` and `hw_rescue_device` | `400` `Instance {server_id} cannot be rescued: Cannot rescue a volume-backed instance` |

`{state}` is, for example, `paused`, `suspended`, `resized`,
`shelved_offloaded`, or `rescued`. A volume snapshot from
[`createImage`](compute-snapshots.md) carries `block_device_mapping`, so
it cannot be a rescue image. A rejected request records no action. See the
[Nova rescue API], the [Nova lock check], the [Nova state check], the [Nova
state conflict], the [Nova unsupported rescue image], the [Nova volume status
check], the [Nova unrescuable instance], and the [Nova image property names].

### Rescue image lookup

After Nova accepts the request, the compute service looks up the rescue
image again. It uses `rescue_image_ref`, or, without one, the
`base_image_ref` kept for the server, and then the server's own image. The
first boot keeps the `base_image_ref` property of the boot image, so a server
booted from a snapshot is rescued with the image that the snapshot was made
from. Without that property, `base_image_ref` is the boot image. A rebuild,
resize, cold migration, or shelve sets it to the server's current image. See
the [Nova rescue image lookup], the [Nova boot base image], the [Nova rebuild
base image], the [Nova resize base image], and the [Nova shelve base image].

When Glance does not find that image, the request still returns `200`, but
the server does not change. Its `rescue` action has the message `Error`, the
`compute_rescue_instance` event fails, and a `404` `Image {image_id} could
not be found.` [fault](compute-faults.md#fault-fields-and-history) is
recorded. This happens when the base image was deleted, or when an image
named in `rescue_image_ref` is deleted while the action is
[held](compute-actions.md).

The lookup sees the images that the caller can see. Nova raises its own
context to administrator first, but still sends the caller's token to Glance.
An image that its owner made private therefore fails the rescue for another
project's member, while an administrator can use it. See the [Nova elevated
context], the [Nova image client], and the [Glance image visibility].

A deactivated image is found, so SandStack rescues the server with it. Glance
refuses its data to non-administrators, so Nova fails such a rescue in the
driver when the host has no cached copy, which SandStack does not model. See
the [Glance deactivated download].

## Rescue a volume-backed server

From microversion 2.87, a volume-backed server can be rescued when the image
properties include both `hw_rescue_bus` and `hw_rescue_device`. They come
from the `rescue_image_ref` image, or, without one, from the image metadata
kept for the server. See the [Nova 2.87 rescue handler] and the [Nova
volume-backed rescue check].

Nova also requires the server's host to report the `COMPUTE_RESCUE_BFV`
trait, which comes from the virt driver's `supports_bfv_rescue` capability.
SandStack follows the libvirt driver for what happens to a guest, including
the running power state during rescue, and that driver always has the
capability. The trait is therefore present, and SandStack never returns
`400` `Instance {server_id} cannot be rescued: Host unable to rescue a
volume-backed instance`. Nova's `fake.FakeDriver`, which SandStack follows
for the [hypervisor totals](compute-hypervisors.md#the-compute-node), lacks
the capability, so a deployment that runs it, such as DevStack with
`VIRT_DRIVER=fake`, refuses the same request with that message. See the
[Nova rescue trait], the [libvirt rescue capability], the [Nova fake driver
capabilities], and the [Nova volume-backed rescue tests].

Rescue and unrescue leave the volume attachments as they are. The root and
data volumes stay `in-use`, `os-volume_attachments` lists the same entries,
and a data volume can be detached again after unrescue. See the [Nova rescue
and unrescue on compute] and the [Nova volume detach states].

A server booted from an existing volume keeps that volume's [image
metadata](volume-sources.md#set-and-remove-volume-image-metadata) as its
image properties, so the two properties may come from the source image or
from `os-set_image_metadata` before the server is created.

A volume-backed server normally has an empty `base_image_ref` and an empty
image reference, which Glance does not find, so a rescue without
`rescue_image_ref` fails in the [rescue image lookup](#rescue-image-lookup).
Pass `rescue_image_ref` to rescue a volume-backed server. See the [Glance
image routes] and the [Nova action result].

## Unrescue a server

Use `servers.Unrescue`. It sends `{"unrescue":null}`. Nova v2.1 accepts
any value for `unrescue` and returns `202` with an empty body. The server
must be `RESCUE`. A locked server returns `409` `Instance {server_id} is
locked`, and a server in another state returns `409` `Cannot 'unrescue'
instance {server_id} while it is in vm_state {state}`. See the [Nova
unrescue handler], the [Nova rescue schema], and the [Nova unrescue API].

An accepted unrescue returns the server to `ACTIVE` with power state `1`,
even if it was stopped before rescue, and records an `unrescue` action.
See the [Nova unrescue on compute].

## Wait for the change

SandStack rescues and unrescues before it answers, as it does for
[builds](compute-servers.md#wait-for-the-server). Wait with
`servers.WaitForStatus` for `RESCUE` or `ACTIVE`. To observe the `rescuing` and
`unrescuing` task states that Nova moves through, [hold the
action](compute-actions.md#hold-server-actions).
See [Gophercloud WaitForStatus].

## Actions while rescued

A `RESCUE` server accepts lock and unlock, rename, security group changes,
`os-getConsoleOutput`, and deletion. `resize`, `createImage`, `rebuild`,
`shelve`, and another `rescue` return `409` with the `vm_state rescued`
message. `os-start`, `os-stop`, `reboot`, `pause`, `suspend`, metadata
writes, interface changes, and volume attachment and detachment return
`409`. See the state checks for
[stop and start][Nova stop and start],
[`createImage`][Nova snapshot state],
[`reboot`][Nova hard reboot state],
[`rebuild`][Nova rebuild state],
[`resize`][Nova resize state],
[`shelve`][Nova shelve state],
[`pause` and `suspend`][Nova pause and suspend state],
[volume attachment][Nova volume attach state],
[volume detachment][Nova volume detach state],
[interfaces][Nova interface state], and
[metadata][Nova metadata state], and the [Nova console host check].

[Reset the sandbox](reset.md) removes created servers.

## Omissions

SandStack does not run a hypervisor driver, and Compute does not ask
[Placement](placement.md) for room, so the
vDPA rejection, driver failures during rescue, and a disabled
`enable_instance_password` are absent. `hw_rescue_bus` and
`hw_rescue_device` decide only whether a volume-backed server can be
rescued. The guest's rescue disk is not modeled. A
generated password is drawn only after the request is accepted.

## Verification

Run `go test ./internal/api/server -run 'Rescue' -count=1` and
`go test ./internal/app/compute -run 'TestServersSuite/.*Rescue' -count=1`.
The Gophercloud tests rescue an image-backed server, check the generated
password, wait for `RESCUE`, check the detail fields, the status filter,
and the `409` for a repeated rescue, then unrescue and check both action
records, and rescue again with a chosen password and rescue image. They
also check the `400` for a volume-backed server, and from 2.87 rescue and
unrescue one while its root and data volumes stay attached. Raw HTTP checks
the 2.86 and 2.87 boundary, each missing rescue property, the order of the
image, volume status, and volume-backed checks, and the accepted responses at
2.87 and 2.104. It also checks a rescue whose image was deleted, deleted
while the action was held, hidden from the caller, or deactivated, and the
`404`, `400`, and `409` statuses and messages, the schema errors, the
`200` body with only `adminPass`, the empty `202` from unrescue, the
detail fields, the action records, the status filter, and the actions
rejected or accepted while rescued. The application tests check the state
and lock order, the stopped and `ERROR` sources, the missing-image and
volume-snapshot rejections, the volume-backed rejection, and volume
detachment while rescued.

These checks follow Nova `20e4cd8ba54b624cddadc720573483972b8ff528`,
verified as the latest upstream commit when added, and
`f965b100c43f86fb9a92da68223ce60fce532bcb` for volume-backed servers. They
run against SandStack without a reference OpenStack deployment.

[Gophercloud rescue]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L1249-L1294
[Nova rescue schema]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/schemas/rescue.py#L18-L56
[Nova rescue handler]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/rescue.py#L42-L85
[Nova password option]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/conf/api.py#L350-L359
[Nova password length]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/conf/base.py#L31-L35
[Nova rescue API]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4908-L4972
[Nova rescue on compute]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L4880-L4943
[Nova status mapping]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L90-L92
[Nova lock check]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L247-L253
[Nova state check]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L142-L180
[Nova state conflict]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L330-L346
[Nova fault statuses]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/views/servers.py#L61-L63
[Nova unsupported rescue image]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/exception.py#L1596-L1597
[Nova unrescuable instance]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/exception.py#L518-L519
[Nova image property names]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/objects/image_meta.py#L678-L681
[Nova unrescue handler]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/rescue.py#L87-L105
[Nova unrescue API]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4974-L4983
[Nova unrescue on compute]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L4945-L4975
[Gophercloud WaitForStatus]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/util.go#L11-L30
[Nova stop and start]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L2884-L2892
[Nova snapshot state]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3457-L3459
[Nova hard reboot state]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3676-L3678
[Nova rebuild state]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3699-L3701
[Nova resize state]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4308-L4310
[Nova shelve state]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4571-L4573
[Nova pause and suspend state]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4852-L4889
[Nova volume attach state]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5226-L5230
[Nova volume detach state]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5329-L5333
[Nova interface state]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5496-L5501
[Nova metadata state]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5567-L5570
[Nova console host check]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5040-L5044
[Nova 2.87 rescue handler]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/rescue.py#L62-L67
[Nova volume-backed rescue check]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5065-L5087
[Nova volume status check]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4039-L4048
[Nova rescue image lookup]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4864-L4901
[Glance image routes]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/router.py#L402-L437
[Nova action result]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L4025-L4033
[Nova rescue trait]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/driver.py#L241
[libvirt rescue capability]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L442
[Nova fake driver capabilities]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/fake.py#L106-L132
[Nova volume-backed rescue tests]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/tests/functional/test_server_rescue.py#L106-L168
[Nova rescue and unrescue on compute]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4886-L4981
[Nova volume detach states]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5452-L5462
[Nova boot base image]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2182-L2191
[Nova rebuild base image]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3964-L3971
[Nova resize base image]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4469-L4475
[Nova shelve base image]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4705-L4711
[Nova elevated context]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/context.py#L239-L253
[Nova image client]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/image/glance.py#L55-L70
[Glance image visibility]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/utils.py#L44-L74
[Glance deactivated download]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/image_data.py#L494-L497
