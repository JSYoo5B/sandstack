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
| Locked server | `409` `Instance {server_id} is locked` |
| Server not `ACTIVE`, `SHUTOFF`, or `ERROR` | `409` `Cannot 'rescue' instance {server_id} while it is in vm_state {state}` |
| A task in progress, such as a held snapshot | `409` with `task_state {task}` |
| `rescue_image_ref` names no visible image, or an image with a `block_device_mapping` property | `400` `Requested rescue image '{image_id}' is not supported` |
| The root volume or an attached volume is not `in-use` | `409` `Invalid volume: volume '{volume_id}' status must be 'in-use'. Currently in '{status}' status` |
| Volume-backed server below 2.87, or a rescue image without `hw_rescue_bus` and `hw_rescue_device` | `400` `Instance {server_id} cannot be rescued: Cannot rescue a volume-backed instance` |

`{state}` is, for example, `paused`, `suspended`, `resized`,
`shelved_offloaded`, or `rescued`. A volume snapshot from
[`createImage`](compute-snapshots.md) carries `block_device_mapping`, so
it cannot be a rescue image. A rejected request records no action. See the
[Nova rescue API], the [Nova lock check], the [Nova state check], the [Nova
state conflict], the [Nova unsupported rescue image], the [Nova volume status
check], the [Nova unrescuable instance], and the [Nova image property names].

## Rescue a volume-backed server

From microversion 2.87, a volume-backed server can be rescued when the image
properties include both `hw_rescue_bus` and `hw_rescue_device`. They come
from the `rescue_image_ref` image, or, without one, from the image metadata
kept for the server. SandStack's emulated host always supports this, so there
is no `Host unable to rescue a volume-backed instance` refusal. See the [Nova
2.87 rescue handler] and the [Nova volume-backed rescue check].

A server booted from an existing volume keeps that volume's [image
metadata](volume-sources.md#set-and-remove-volume-image-metadata) as its
image properties, so the two properties may come from the source image or
from `os-set_image_metadata` before the server is created.

Without `rescue_image_ref`, Nova looks for the `base_image_ref` image of the
server, which a volume-backed server normally lacks, and then the empty image
reference of the server, which Glance does not find. The request still returns
`200`, but the server does not change and its `rescue` action has the message
`Error`, and a `404` [fault](compute-faults.md#fault-fields-and-history) is
recorded. Pass `rescue_image_ref` to rescue a volume-backed server. See the
[Nova rescue image lookup], the [Glance image routes], and the [Nova action
result].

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
`servers.WaitForStatus` for `RESCUE` or `ACTIVE`. Nova moves through the
`rescuing` and `unrescuing` task states, which SandStack does not report.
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

SandStack does not model hypervisor drivers, compute hosts, or placement
traits, so rescue from microversion 2.87, the vTPM and vDPA rejections,
driver failures during rescue, the rescue image's `hw_rescue_bus` and
`hw_rescue_device` properties, and a disabled `enable_instance_password`
are absent. Nova also rejects a rescue when an attached volume is not
`in-use`; SandStack attachments are always `in-use`, so this check does
not apply. A generated password is drawn only after the request is
accepted.

## Verification

Run `go test ./internal/api/server -run 'Rescue' -count=1` and
`go test ./internal/app/compute -run 'TestServersSuite/.*Rescue' -count=1`.
The Gophercloud tests rescue an image-backed server, check the generated
password, wait for `RESCUE`, check the detail fields, the status filter,
and the `409` for a repeated rescue, then unrescue and check both action
records, and rescue again with a chosen password and rescue image. They
also check the `400` for a volume-backed server. Raw HTTP checks the
`404`, `400`, and `409` statuses and messages, the schema errors, the
`200` body with only `adminPass`, the empty `202` from unrescue, the
detail fields, the action records, the status filter, and the actions
rejected or accepted while rescued. The application tests check the state
and lock order, the stopped and `ERROR` sources, the missing-image and
volume-snapshot rejections, the volume-backed rejection, and volume
detachment while rescued.

These checks follow Nova `20e4cd8ba54b624cddadc720573483972b8ff528`,
verified as the latest upstream commit when added. They run against
SandStack without a reference OpenStack deployment.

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
[Nova 2.87 rescue handler]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/rescue.py#L62-L67
[Nova volume-backed rescue check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5065-L5087
[Nova volume status check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4039-L4048
[Nova rescue image lookup]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L4864-L4901
[Glance image routes]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/router.py#L402-L437
[Nova action result]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L4025-L4033
