# Nova fault controls

Use these controls to test server faults, stale detail, and one-shot read
failures. See the [Compute sandbox](compute.md) for authentication and
server queries. The stale attachment example uses the
[Cinder volume attachment workflow](compute.md#attach-and-detach-a-cinder-volume).

## Inject and clear an instance fault

The server initially reports `ACTIVE`. Send a `PUT` with the SandStack admin
token to set its fault state.

```sh
server_id=d8ba25c2-8224-4e09-88ef-fab16c654770
fault_url="http://127.0.0.1:8080/_sandstack/compute/servers/${server_id}/fault"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$fault_url"
```

The control returns `204`. The server detail and the `ERROR` list now show
an instance fault with code `500`, a message, and its creation time. The
`ACTIVE` list is empty. Repeating the control preserves the current fault.
Send `DELETE` to the same URL to remove the fault and reveal the current
power state. Injecting and clearing an instance fault on a stopped server
shows `ERROR` and then `SHUTOFF`.

## Fault fields and history

A fault appears only while the status is `ERROR`, and shows the latest recorded
one. Some failed operations record a fault without changing the status, so it
appears after a later state reset to `error`. A [deleted server] shows none:
Nova's view allows one for `DELETED`, but deletion [soft-deletes the faults]
and the [fault query] skips soft-deleted rows. The operations are:

| Failed operation | Fault code and message |
| --- | --- |
| [Resize or cold migration](compute-migrations.md#move-a-server) ([conductor fault]) | `500` `No valid host was found. `; for a resize, also the refusal of a [setting refused while scheduling](compute-servers.md#settings-refused-while-scheduling) |
| [Live migration](compute-migrations.md#move-a-server) ([conductor fault]) | `500` for no valid host; `400` with the refusal for the current or a down host |
| [Evacuation](compute-migrations.md#move-a-server) ([conductor fault]) | `500` `No valid host was found. `; the server also goes to `ERROR` |
| [Interface detach](compute-servers.md#attach-and-detach-interfaces) ([`wrap_instance_fault`]) | `500` `Conflict` when Networking refuses to delete the port; `404` `Port {port_id} is not attached` |
| [Rescue](compute-rescue.md) whose image is missing ([`wrap_instance_fault`]) | `404` `Image {image_id} could not be found.` |
| [Interface attach](compute.md) ([`wrap_instance_fault`]) | The attach error; `413` `Maximum number of ports exceeded` over the port quota; `500` `Conflict` when the host reaches no segment |
| [Held snapshot or backup](compute-snapshots.md#wait-for-the-snapshot) ([snapshot fault]) | `500` `Injected action failure` after `fail-image`; `500` `Conflict updating instance ...` after a state reset |

A volume-backed snapshot that fails records no fault, because Nova's API
service takes it and answers with the error.

Resetting, rebooting, rebuilding or rescuing a server hides its fault and
keeps it recorded. Deleting the injected fault control removes that fault.

Faults with code `500` also carry `details` for administrators
([fault view]). Nova puts a Python traceback there; SandStack returns a
traceback header and the exception line.

## Make a detail read stale

Start with an `ACTIVE` server. Send `PUT` to the `stale-detail` control to
capture its current detail, then inject the instance fault.

```sh
stale_url="${fault_url%/fault}/stale-detail"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$stale_url"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$fault_url"
```

Both controls return `204`. `GET /servers/{server_id}` keeps returning the
captured `ACTIVE` detail, including its original timestamp. The detailed
list shows `ERROR` and the current instance fault. Repeating `PUT` on
`stale-detail` keeps the original snapshot. Send `DELETE` to `stale-detail`
to resume live detail reads. The live fault can then be cleared separately.

The snapshot also retains the attached volume IDs. Capture an unattached
server and then attach a volume to exercise a stale read. The detail still
shows an empty array, while the detailed list and standalone attachment
endpoints show the new attachment. Clearing `stale-detail` exposes the
current attachment IDs in the detail response.

## Fail the next detail read

Use a one-shot outage to exercise a client's retry after HTTP `503`. Send
`PUT` to the `unavailable-detail` control for the listed server ID.

```sh
outage_url="${fault_url%/fault}/unavailable-detail"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$outage_url"
```

The next authorized detail request for that server receives `503` with a
`serviceUnavailable` error. A retry reads the same server state with the
same token. List requests, subresource reads such as the server topology, and
rejected detail requests leave the outage pending. Repeating `PUT` while the outage is pending keeps one failure
scheduled. `DELETE` or a [sandbox reset](reset.md) clears it.

An active stale-detail snapshot is used on retry after the outage is
consumed.

Inspect [recent requests](requests.md) to check that the attempted detail
read received `503` before the same route returned `200`.

## Verification

Run `go test ./...` to check catalog discovery and the `ACTIVE` → `ERROR` →
`ACTIVE` sequence through Gophercloud. The stale-detail test also checks
that list and detail diverge while the snapshot is active and agree after
it is cleared. The transient-outage test verifies one failure followed by
recovery. The attachment tests check both Nova and Cinder through the SDK
and verify the status codes and response fields directly over HTTP. They
also check the attached volume IDs in server detail and detailed list
through attach, detach, and stale snapshot recovery.

The raw HTTP checks use the [Compute list reference],
[Compute detail reference], [Compute fault guide], and [Nova fault response]
for the OpenStack response shapes.

[deleted server]: compute-pagination.md#deleted-servers
[soft-deletes the faults]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L1344-L1365
[fault query]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L3816-L3860
[snapshot fault]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4585-L4693
[`wrap_instance_fault`]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L192-L217
[conductor fault]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/utils.py#L957-L997
[fault view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L701-L725
[Compute list reference]: https://docs.openstack.org/api-ref/compute/#list-servers-detailed
[Compute detail reference]: https://docs.openstack.org/api-ref/compute/#show-server-details
[Compute fault guide]: https://docs.openstack.org/api-guide/compute/faults.html
[Nova fault response]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L877-L938
