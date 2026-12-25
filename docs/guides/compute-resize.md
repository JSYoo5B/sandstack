# Resize servers in the Compute sandbox

[Compute sandbox](compute.md)

Use Nova v2.1 `resize` to move a server to another flavor, then keep the
new flavor with `confirmResize` or return to the original with
`revertResize`. Start with a server from
[Boot and delete servers](compute-servers.md). The
[flavor fixture](compute.md#read-the-server-flavor) offers `m1.tiny`
(`1`) and `m1.small` (`2`).

## Resize a server

Use `servers.Resize` with `servers.ResizeOpts{FlavorRef: "2"}` in
Gophercloud v2.15.0. It sends `POST /servers/{server_id}/action` with
`{"resize":{"flavorRef":"2"}}`. `flavorRef` is required and can be a
non-empty string or an integer. Nova uses its string form as the flavor
ID without parsing links. `OS-DCF:diskConfig` is optional and accepts
`AUTO` or `MANUAL`. Other fields return `400`. A successful request
returns `202` with an empty body and records a `resize`
[server action](compute-actions.md). See the [Nova resize schema], [Nova
resize handler], and [Gophercloud resize].

Resize, confirm, and revert decode the server ID in the action URL once,
for both base and project-prefixed URLs. An equivalent encoded UUID
targets the same server; double-encoded text keeps its literal percent
sequence and returns `404`. JSON `flavorRef` remains literal: `%32` is
not flavor `2` and returns `400`. See [URI equivalence] and [URI decoding].

Resize requires an `ACTIVE` or `SHUTOFF` server with no task in progress.
The new flavor replaces the server's flavor at once. The server then
reports `VERIFY_RESIZE` with `OS-EXT-STS:vm_state` `resized` and keeps
its power state: `1` for a server that was running and `4` for one that
was stopped. The `flavor` field shows the new flavor ID and bookmark, or from 2.47
the new [embedded flavor](compute-microversion-changes.md#embedded-flavor). See
the [Nova resize API], [Nova resize completion], [Nova status mapping],
and [Nova flavor view].

### Rejected resize requests

Nova checks the request in this order:

| Condition | Status and message |
| --- | --- |
| Unknown server | `404` |
| Server with [accelerators](compute-servers.md#servers-with-guest-security-settings) | `400` `Feature not supported with instances that have accelerators.` |
| Locked server | `409` `Instance {server_id} is locked` |
| Server not `ACTIVE` or `SHUTOFF` | `409` `Cannot 'resize' instance {server_id} while it is in vm_state {state}` |
| A task in progress, such as a held snapshot | `409` with `task_state {task}` |
| No compute host, such as a shelved server whose state was reset to `active` | `409` `Instance {server_id} is not ready`. See the [Nova host check]. |
| `AUTO` disk config on an image with `auto_disk_config` `disabled` | `400` `Requested image {image_id} has automatic disk resize disabled.` |
| Unknown flavor | `400` `Flavor {flavor_ref} could not be found.` |
| Flavor with `accel:device_profile` | `400` `Feature not supported with instances that have accelerators.` |
| Zero-disk flavor for a server with a local root disk | `400` `Server disk was unable to be resized because: Resize to zero disk flavor is not allowed.`, for administrators too. See the [Nova zero disk resize check]. |
| The current flavor | `400` `When resizing, instances must change flavor!` |
| Flavor RAM below the image `min_ram` | `400` `Flavor's memory is too small for requested image.` |
| Image-backed server whose image `min_disk` exceeds the flavor's root disk | `400` with both sizes in bytes |
| Flavor extra specs that conflict with the image's [guest settings](compute-servers.md#flavor-and-image-guest-settings) | `400` with Nova's message |
| A malformed CPU list, an unknown memory encryption model, or an `img_config_drive` other than `optional` or `mandatory` on an image-backed server | `400` `Invalid instance image.` |
| `hw:numa_mem.N` that is not a number, or a PCI alias without a count | `500` naming `ValueError` |
| A conflicting `hw:pmu` or `hw:vif_multiqueue_enabled` | `500` naming `NotImplementedError`, because the server keeps no image name for the message |
| Two flavors with an emulated TPM, one of them with `hw:tpm_secret_security` `deployment` | `400` `Resize between 'deployment' TPM secret security and other TPM secret security modes is not supported.` |

Some settings are accepted and [refused while
scheduling](compute-servers.md#settings-refused-while-scheduling).

An image-backed server's `img_config_drive` is checked before `min_ram`, and its
packed ring before `min_disk`. A volume-backed server's guest settings are
checked before `min_ram`. The guest settings come from the image properties that
the server kept when it was built or rebuilt. See [Nova's resize image
checks](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4532-L4558)
and [resize errors](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L1175-L1211).

The current flavor is the one the server was built or resized with, not its
ID. A flavor created again under the ID of a deleted one is a change. See the
[Nova resize flavor comparison].

[Nova resize flavor comparison]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4503-L4518

`{state}` is `building`, `error`, `paused`, `suspended`, or `resized`.
Nova compares against the `min_ram` and `min_disk` it recorded when it
built the server. `min_disk` is the larger of the image's value and the
boot flavor's root disk, so a server booted with `m1.small` cannot be
resized to `m1.tiny`. A server that boots from a volume skips the disk
check. A rejected request leaves the server unchanged and records no
action. See the [Nova state check], [Nova lock check], [Nova state
conflict], [Nova flavor image check], and [Nova system metadata mapping].

### Resizes that would shrink a local disk

The compute host refuses to shrink a local disk after the API has answered
`202`, before it powers the guest off. A smaller root disk is refused for an
image-backed server only, and a smaller flavor ephemeral disk for every server.
Swap may shrink. The server keeps its `ACTIVE` or `SHUTOFF` status, its flavor
and its volume attachments. The migration ends in `error`, the event
`compute_resize_instance` fails, and the fault `Resize error: Unable to resize
disk down.` appears once the server is in `ERROR`. Most smaller root disks never
reach the host, because the image properties the server kept already make the
API return `400`. See [Nova's disk
check](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L12735-L12753)
and [Nova's
rollback](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L11487-L11499).

## Confirm or revert

Use `servers.ConfirmResize` to keep the new flavor. It sends
`{"confirmResize":null}`, and Nova returns `204` with an empty body. The
server returns to `ACTIVE`, or to `SHUTOFF` if it was stopped before the
resize, and keeps the new flavor. See the [Nova confirm handler] and
[Nova confirm completion].

Use `servers.RevertResize` to restore the original flavor. It sends
`{"revertResize":null}`, and Nova returns `202` with an empty body. The
server returns to its original flavor and to `ACTIVE` or `SHUTOFF` as it
was before the resize. See the [Nova revert handler] and [Nova revert
completion].

Both actions accept any value for their key and record `confirmResize`
or `revertResize`. A locked server returns `409` `Instance {server_id} is
locked`. A server that is not in `VERIFY_RESIZE` returns `409` `Cannot
'confirmResize' instance {server_id} while it is in vm_state {state}`, or
the `revertResize` equivalent. See the [Nova confirm and revert checks].

Reverting a resize to a smaller flavor takes back the difference, so
Nova checks the `cores` and `ram` quota again. Its revert handler does
not expect the refusal: SandStack answers Nova's `500` `computeFault`
naming `nova.exception.TooManyInstances` and leaves the server in
`VERIFY_RESIZE`, where it can still be confirmed. When the exceeded
resource is one the revert does not increase, the fault names `KeyError`
instead. The lock and state checks run first, and a refused revert records
no action. See the [Nova revert quota check], [Nova revert handler errors],
and [Nova over-quota detail].

[Nova revert quota check]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4143-L4158
[Nova revert handler errors]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L1104-L1126
[Nova over-quota detail]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/utils.py#L1233-L1243

## Volumes of a resized server

A resize and a revert replace the Cinder attachment of every volume, also on
the same host, so `attachment_id` changes while `bdm_uuid`, the device, and the
`in-use` volume status stay. A confirmation keeps the attachments. See the
[Nova volume reconnection].

Cinder reserves a volume again only while it is `in-use` or `reserved`. With a
volume in another status, such as `extending` or `backing-up`, the accepted
resize or revert leaves the server in `ERROR` with fault code `400` and the
migration in `error`. Nova takes the volumes in the order they were mapped to
the server: the refused volume and those after it keep their attachments, and
those before it are left `reserved` with new ones. After a state reset, a
resize that succeeds connects them all again. See the [Cinder reservation].

A volume whose attachment an administrator [reset
away](volume-attach-actions.md) is reserved and connected again too, because
Nova ignores the attachment it cannot delete. If that volume was deleted, the
fault code is `404`.

[Cinder reservation]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2446-L2470
[Nova volume reconnection]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6461-L6487

## Wait for the resize

SandStack completes a resize, confirm, or revert before it answers, as it
does for [builds](compute-servers.md#wait-for-the-server). Wait with
`servers.WaitForStatus` for `VERIFY_RESIZE`, then for `ACTIVE` or
`SHUTOFF` after confirming or reverting. Nova moves through `RESIZE` and
`REVERT_RESIZE` while its compute service works. SandStack reports them
only while [actions are held](compute-actions.md). See [Gophercloud WaitForStatus].

## Actions during VERIFY_RESIZE

A server in `VERIFY_RESIZE` accepts volume attachment and detachment,
lock and unlock, rename, and deletion. `os-stop`, `os-start`, soft and
hard `reboot`, `pause`, `suspend`, `createImage`, `rebuild`, another
`resize`, and metadata writes return `409`. Use `?status=VERIFY_RESIZE`
to find resized servers in lists. See the [Nova stop state check], [Nova reboot
state checks], [Nova snapshot state check], and [Nova attachment state
checks].

[Reset the sandbox](reset.md) removes created servers, which also ends
their pending resizes.

## Omissions

A resized server waits for `confirmResize` or `revertResize`, as with Nova's
default `resize_confirm_window` of `0`. SandStack does not
model another confirm window or disabled flavors. Of the flavor extra specs, only
those that [the scheduler refuses](compute-servers.md#settings-refused-while-scheduling)
affect where a server can go. A cold migration finds no second host; see
[Compute migrations](compute-migrations.md). Creating an image-backed server with a flavor of
zero root disk, or resizing one between two such flavors, needs the `admin`
role and otherwise returns `403` `Only
volume-backed servers are allowed for flavors with zero disk.`, as [Nova's
default](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L876-L893)
does.

## Verification

Run `go test ./internal/api/server -run 'Resize|Flavor' -count=1` and
`go test ./internal/app/compute -run 'TestServersSuite/.*Resiz' -count=1`.
The Gophercloud tests resize a running server, wait for `VERIFY_RESIZE`,
check the new flavor, power state, and actions, and confirm. They also
resize a stopped server, check the `409` for `os-stop`, and revert to
`SHUTOFF` with the original flavor. Raw HTTP checks the schema `400`
cases, the flavor `400` messages, the `409` messages for locked and
wrong-state servers, the `202` and `204` empty responses, the flavor
link, and the action record. The application tests check the disk,
memory, and disk config checks, the volume-backed exception, and the
actions accepted during `VERIFY_RESIZE` against the pinned Nova source.

Encoded-path regressions exercise resize and confirm on a running server,
and resize and revert on a stopped server, through Gophercloud. HTTP
checks cover both URL layouts, response statuses and empty bodies,
authorization, lock and state guards, double encoding, and literal body
references. Pending detail failures remain armed across the actions.
These checks follow Nova `d215fcbb9b1b4912938db7f1fac96b21c3876f66`,
verified as the latest upstream commit when added. They run against
SandStack without a reference OpenStack deployment.

[Nova zero disk resize check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4492-L4501
[Nova host check]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L215-L236
[Nova resize schema]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/schemas/servers.py#L467-L482
[Nova resize handler]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L1149-L1216
[Gophercloud resize]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L819-L882
[Nova resize API]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L4304-L4513
[Nova resize completion]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/manager.py#L6520-L6648
[Nova status mapping]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/common.py#L76-L82
[Nova flavor view]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/views/servers.py#L665-L683
[Nova state check]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L142-L180
[Nova lock check]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L247-L253
[Nova state conflict]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/common.py#L330-L346
[Nova flavor image check]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L781-L898
[Nova system metadata mapping]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/utils.py#L536-L561
[Nova confirm handler]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L1081-L1103
[Nova confirm completion]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/manager.py#L5112-L5130
[Nova revert handler]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L1105-L1127
[Nova revert completion]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/manager.py#L5694-L5790
[Nova confirm and revert checks]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L4019-L4180
[Gophercloud WaitForStatus]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/util.go#L11-L30
[Nova stop state check]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L2882-L2885
[Nova reboot state checks]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L3655-L3686
[Nova snapshot state check]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L3454-L3460
[Nova attachment state checks]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L5225-L5230
[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
