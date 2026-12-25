# Shelve servers in the Compute sandbox

[Compute sandbox](compute.md)

Use Nova v2.1 `shelve` to release a server's host while keeping the
server, its ports, and its volumes, then bring it back with `unshelve`.
Start with a server from [Boot and delete servers](compute-servers.md).

## Shelve a server

Use `servers.Shelve` in Gophercloud v2.15.0. It sends
`POST /servers/{server_id}/action` with `{"shelve":null}`. Nova v2.1
accepts any value for `shelve` and returns `202` with an empty body. The
action requires an `ACTIVE`, `SHUTOFF`, `PAUSED`, or `SUSPENDED` server
with no task in progress, and records a `shelve`
[server action](compute-actions.md). See the [Nova shelve handler], the
[Nova shelve schema], the [Nova shelve API], and [Gophercloud shelve].

For an image-backed server, Nova snapshots the root disk into a Glance
image named `{server_name}-shelved`. The image follows the
[snapshot](compute-snapshots.md) rules: it inherits the boot image
properties, adds `image_type` `snapshot`, `instance_uuid`, and `user_id`,
is private to the server's project, and becomes `active`. A
volume-backed server creates no image. See the [Nova image creation] and
the [Nova shelve on compute].

Nova's default `shelved_offload_time` is `0`, so the compute service
offloads the server as soon as the snapshot finishes. The server then
reports `SHELVED_OFFLOADED` with `OS-EXT-STS:vm_state`
`shelved_offloaded`, power state `4`, and no task state. It no longer
holds a host, so an anti-affinity server group can place another member.
`OS-EXT-AZ:availability_zone` is empty, because Nova clears the zone with
the host, and returns to `nova` after unshelve. See the [Nova host
release]. Ports stay
on the server with their addresses and `device_id`, but lose their [host
binding](network-port-binding.md) and read `DOWN` until unshelve binds them
again. Volumes stay mapped to the server, but
offload replaces each attachment with a new `reserved` one without a
connector, so they show `reserved` until unshelve attaches them again.
[Cinder lets anyone delete](volume-attachments.md#nova-and-os-attach-attachments)
such an attachment; the server keeps the mapping, and unshelve then leaves
the server `SHELVED_OFFLOADED` with a failed `compute_unshelve_instance`
event until the volume is detached through Compute. Detaching a volume
from the offloaded server also deletes it when it was attached with
`delete_on_termination`, because the [Nova API cleans it up
itself](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5408-L5435).
See
the [Nova offload option], the [Nova offload on compute], the [Nova
connection teardown], and the [Nova status mapping].

### Rejected shelve requests

| Condition | Status and message |
| --- | --- |
| Unknown server | `404` |
| Server with an [emulated TPM](compute-servers.md#servers-with-guest-security-settings) | `400` |
| Locked server | `409` `Instance {server_id} is locked` |
| Server in another state | `409` `Cannot 'shelve' instance {server_id} while it is in vm_state {state}` |
| A task in progress, such as a held snapshot | `409` with `task_state {task}` |

`{state}` is `building`, `error`, `resized`, or `shelved_offloaded`. A
rejected request creates no image and records no action. See the [Nova
lock check], the [Nova state check], and the [Nova state conflict].

When Glance [refuses the image](compute-snapshots.md#images-that-glance-refuses),
for example because the boot image's properties and Nova's own exceed 128, the
request returns `500`. Nova has already [started the
action](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4697-L4727),
so the server keeps the task state `shelving` and the `shelve` action until an
administrator resets the server's state.

### Volumes that Cinder refuses

Offloading reserves each volume again, which Cinder refuses while a volume is,
for example, `extending`. Nova has unbound the ports and destroyed the guest by
then, and the accepted shelve [fails without an
`ERROR` status](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7252-L7422):

- An image-backed server stays `SHELVED` with its `-shelved` image. Its action
  fails with the event `compute_shelve_instance`.
- A volume-backed server keeps its state, such as `ACTIVE`. Its action fails
  with the event `compute_shelve_offload_instance`.

Both keep their host and have no task state. The ports are unbound. The
[volumes before the refused one](compute-resize.md#volumes-of-a-resized-server)
are `reserved`, and the others keep their attachments. Once the volume is
`in-use` again, `shelveOffload` finishes the `SHELVED` server, and another
`shelve` finishes the volume-backed one. Nova's power state follows at its next
periodic check; SandStack keeps the last one.

Until then the server cannot be powered on, because `os-start`, a hard
`reboot` and `restore` [create the guest
again](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L4402-L4409)
without binding its ports. The accepted action fails with
`Unexpected vif_type=unbound`. A hard reboot leaves the server in `ERROR`,
which an administrator resets before the next `shelve`. The other two keep the
state, but the restore has cleared the deletion time, so the server is
[reclaimed next](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L11444-L11448).
Other actions fail, unless noted, because [libvirt no longer finds the
guest](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/host.py#L767-L779):

- `pause` and `unpause` keep the state.
- `suspend` and a soft `reboot` leave the server in `ERROR`.
- `resume` leaves it in `ERROR` with `Unexpected vif_type=unbound`.
- `resize` leaves it in `ERROR` with `Unplug VIF failed because of unexpected
  vif_type=unbound`.
- `rescue` leaves it in `ERROR` with `Instance {id} cannot be rescued: Driver
  Error: Unexpected vif_type=unbound`.
- Attaching a volume, also to a `SHELVED` server, answers as usual, and the
  volume becomes `available` again. Detaching one works.
- Attaching an interface returns `500` `Failed to attach network adapter device
  to {id}`. A port that Nova created is deleted, and a given one is released.
  Detaching one is accepted and leaves the port.
- `changePassword` returns `409` `Failed to set admin password on {id} because
  instance {id} is not running`. While actions are held it returns `202` and
  fails once it completes.
- `trigger_crash_dump` is accepted and its event fails.
- A [volume swap](compute-microversion-changes.md#update-a-volume-attachment)
  returns `202`. The old volume then stays attached and the new one is
  `available`.

An image-backed server allows most of these only after an administrator resets
it to `active`. Its next `shelve` then fails with `Instance {id} is not running.`
and leaves a `queued` image. `createImage` and `createBackup` succeed, but Nova
takes the server for a deleted one: it [deletes the
image](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4642-L4704)
and leaves the task state `image_snapshot` or `image_backup` until another reset.

A missing guest [records no
fault](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L192-L216),
so after a failed `pause`, `suspend`, soft `reboot`, crash dump, volume swap or
attachment the server shows the one of the refused shelve. A server without ports
has nothing unbound: its `resize` also fails for the missing guest, and its `os-start`, hard
`reboot`, `resume` and `rescue` create the guest again. A port that only
names the server in `device_id`, without a `compute:` owner, does not count,
because [Nova uses the ports it attached](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L2071-L2075).

## Offload a shelved server

`servers.ShelveOffload` sends `{"shelveOffload":null}`. Nova's default
policy allows it only to administrators. For a `member` token, an
existing server returns `403` `Policy doesn't allow
os_compute_api:os-shelve:shelve_offload to be performed.`, and an unknown
server returns `404`. An administrator token gets the `409` state
conflict unless a [refused volume](#volumes-that-cinder-refuses) left the
server `SHELVED`. See [Compute
policy](compute-policy.md), the [Nova shelveOffload handler], the [Nova
shelveOffload API], and the [Nova shelve policies].

## Unshelve a server

Use `servers.Unshelve` with `servers.UnshelveOpts{}`. It sends
`{"unshelve":null}`. Nova v2.1 accepts any value for `unshelve`, and it
ignores `availability_zone` because that field takes effect from
microversion 2.77; see [Unshelve to an availability
zone](compute-microversion-changes.md#unshelve-to-an-availability-zone).
The action returns `202` with an empty body and records an `unshelve`
action. See the [Nova unshelve handler] and [Gophercloud unshelve].

The server must be `SHELVED` or `SHELVED_OFFLOADED`. A locked server
returns `409` `Instance {server_id} is locked`, and a server in another
state returns `409` `Cannot 'unshelve' instance {server_id} while it is
in vm_state {state}`. See the [Nova unshelve API].

Naming an availability zone or a host for a `SHELVED` server returns `409`,
because only a `SHELVED_OFFLOADED` server can move ([offloaded check]).
A `SHELVED` server is [started on its
host](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L1063-L1066)
without binding its ports. The ports that the failed offload unbound make that
fail with `Unexpected vif_type=unbound`, and the server stays `SHELVED`, so
offload it first.

An accepted unshelve returns the server to `ACTIVE` with power state `1`,
even if it was stopped before shelving. The `image` field keeps the
original boot image, and Nova deletes the `-shelved` image if the caller may.
See the [Nova unshelve on compute].

Exceeded quotas do not refuse an unshelve by default; see [quota
enforcement](compute-quotas.md#enforcement).

Nova can still fail after it accepts the request:

| Condition | Result |
| --- | --- |
| The `-shelved` image no longer exists | `ERROR` with fault code `404` and `Unshelve attempted but the image {image_id} cannot be found.` |
| Another member of the server's anti-affinity group holds the host | The server stays `SHELVED_OFFLOADED` |
| A port of the server has no [active binding](network-port-binding.md#several-bindings-of-one-port) | The server stays `SHELVED_OFFLOADED` with its image, and the action fails with `PortNotFoundClient` |
| A volume of the server is in an `error` status, was deleted, or lost its attachment | The server stays `SHELVED_OFFLOADED` with its image, and `compute_unshelve_instance` fails |

Nova connects the volumes in mapping order before the ports, so the volumes
before the refused one are left `in-use`. [Placement](placement.md) keeps the
allocation that the scheduler [made for this
attempt](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7443-L7514).

After a port failure, ports that were bound before it stay bound, and
`OS-DCF:diskConfig` becomes `MANUAL`, because [Nova clears
it](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7430-L7535)
before the spawn. Create
an `ACTIVE` binding for the port and unshelve again. See [Nova's port
update](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L3773-L3897).

These cases keep the `unshelve` action record. See the [Nova unshelve
conductor] and the [Nova fault code].

## Wait for the change

SandStack shelves, offloads, and unshelves before it answers, as it does
for [builds](compute-servers.md#wait-for-the-server). Wait with
`servers.WaitForStatus` for `SHELVED_OFFLOADED` or `ACTIVE`. Nova moves
through the `shelving`, `shelving_image_pending_upload`,
`shelving_image_uploading`, `shelving_offloading`, `unshelving`, and
`spawning` task states, and briefly through `SHELVED`. A [held
action](compute-actions.md#hold-server-actions) shows `shelving` or
`unshelving`; SandStack does not report the others. See [Gophercloud WaitForStatus].

## Actions while shelved

A `SHELVED_OFFLOADED` server accepts lock and unlock, rename, volume
detachment, and deletion. `resize`, `createImage`, `rebuild`, another
`shelve`, and interface changes return `409` with the `vm_state
shelved_offloaded` message. `reboot`, `pause`, `suspend`, `resume`, and
metadata writes return `409`. `os-start`, `os-stop`, and
`os-getConsoleOutput` return `409` `Instance {server_id} is not ready`
because the server has no host. Use `?status=SHELVED_OFFLOADED` to find shelved servers in lists.
See the [Nova resize state check], the [Nova console host check], and the
[Nova console conflict].

Deleting a shelved server also deletes its `-shelved` image. The image of a
server that an administrator of another project shelved belongs to that
project, so it stays when the server's own project deletes or unshelves the
server. See the [Nova shelved image cleanup].

[Reset the sandbox](reset.md) removes created servers.

## Omissions

SandStack has one compute host. The scheduler refuses it only for its service
state, an anti-affinity group, a zone or a requested host. A positive or negative `shelved_offload_time`
and accelerators are not modeled. A server with [shares](compute-server-shares.md) cannot be shelved. Volume attachment and detachment on a `SHELVED_OFFLOADED` server
return `409` below microversion 2.20; see [Attach a volume to a shelved
server](compute-microversion-changes.md#attach-a-volume-to-a-shelved-server).

## Verification

Run `go test ./internal/api/server -run 'Shelve' -count=1` and
`go test ./internal/app/compute -run 'TestServersSuite/.*Shelve' -count=1`.
The Gophercloud tests shelve an image-backed server, wait for
`SHELVED_OFFLOADED`, check the power state, ports, `-shelved` image, and
the `403` for `shelveOffload`, then unshelve and check that the image is
gone and both actions are recorded. They also shelve a volume-backed
server and check that no image is created and the root volume stays
`reserved` until deletion. Raw HTTP checks the `404`, `403`, and `409`
messages, the empty `202` responses, the detail fields, the status filter,
the action records, the actions rejected while shelved, the ignored
`availability_zone` at v2.1, and image deletion with the server. The
application tests check state and lock order, the paused and stopped
sources, the missing-image fault, and the anti-affinity conflict.

These checks follow Nova `20e4cd8ba54b624cddadc720573483972b8ff528`,
verified as the latest upstream commit when added. They run against
SandStack without a reference OpenStack deployment.

[Nova shelve handler]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/shelve.py#L38-L66
[Nova shelve schema]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/schemas/shelve.py#L17-L44
[Nova shelve API]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4566-L4607
[Gophercloud shelve]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L1325-L1337
[Nova image creation]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/utils.py#L1253-L1283
[Nova shelve on compute]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L7239-L7297
[Nova offload option]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/conf/compute.py#L1227-L1246
[Nova offload on compute]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L7324-L7393
[Nova status mapping]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L105-L110
[Nova lock check]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L247-L253
[Nova state check]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L142-L180
[Nova state conflict]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L330-L346
[Nova shelveOffload handler]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/shelve.py#L68-L90
[Nova shelveOffload API]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4609-L4627
[Nova shelve policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/shelve.py#L23-L70
[Nova unshelve handler]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/shelve.py#L92-L153
[Gophercloud unshelve]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L1339-L1377
[offloaded check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4753-L4763
[Nova unshelve API]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4729-L4837
[Nova unshelve on compute]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L7435-L7543
[Nova unshelve conductor]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/conductor/manager.py#L1033-L1172
[Nova fault code]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/utils.py#L80-L99
[Gophercloud WaitForStatus]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/util.go#L11-L30
[Nova resize state check]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4308-L4310
[Nova console host check]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5040-L5044
[Nova console conflict]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/console_output.py#L61-L62
[Nova shelved image cleanup]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L2545-L2563
[Nova host release]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L748-L766
[Nova connection teardown]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L6461-L6487
