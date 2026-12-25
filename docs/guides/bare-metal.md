# Bare Metal sandbox

SandStack can serve Ironic's v1 API. It is off by default. Start SandStack with
`SANDSTACK_BAREMETAL=true` to serve it at `/baremetal` and to add a `baremetal`
entry to the catalog. Gophercloud v2.15.0 reaches it with
`openstack.NewBareMetalV1`. The behavior follows Ironic's [controllers],
[conductor], [state machine], and [policy rules].

SandStack stands in for the hardware. No management controller, image server, or
other address in a request is ever contacted.

Paths below are relative to `/baremetal/v1`. `GET /baremetal/` and
`GET /baremetal/v1` describe the versions without a token.

| Request | Result |
| --- | --- |
| `GET`, `POST /nodes` and `GET /nodes/detail` | Lists nodes, or enrolls one. |
| `GET`, `PATCH`, `DELETE /nodes/{node}` | Shows, changes with a JSON Patch, or removes a node by UUID or name. |
| `GET /nodes/{node}/validate`, `/nodes/validate?node={node}` | Reports the result of each interface. |
| `PUT`, `DELETE /nodes/{node}/maintenance` | Sets or clears maintenance. |
| `GET /nodes/{node}/states` | Shows the power and provision states. As in Ironic, the node may also follow `states`, `maintenance`, `management`, or `vendor_passthru`, as in `/nodes/states/console/{node}`. Without a node, `GET /nodes/states` returns `400`. |
| `PUT /nodes/{node}/states/power` | Changes the power state and returns `202`. |
| `PUT /nodes/{node}/states/provision` | Starts a provision state change and returns `202`. |
| `GET`, `PUT /nodes/{node}/states/console` | Shows the console or turns it on or off. `console_info` is empty, since nothing serves a console. While it is enabled, [a node patch cannot change the driver](https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/node.py#L2732-L2752) and returns `409`. |
| `PUT /nodes/{node}/states/raid` | Stores a target RAID configuration. |
| `PUT /nodes/{node}/states/boot_mode`, `/secure_boot` | Returns `202`, then records in `last_error` that the driver lacks the operation. |
| `GET`, `PUT /nodes/{node}/management/boot_device` | Reads or sets the boot device, which is always `pxe`. `/supported` lists it. |
| `GET`, `POST`, `DELETE /nodes/{node}/vmedia` | Attaching or detaching returns `204`, then records in `last_error` that the driver lacks the operation. Reading returns `400`. |
| `PUT /nodes/{node}/management/inject_nmi` | Returns `400`, since the driver lacks the operation. |
| `GET /nodes/{node}/management/indicators` and `GET`, `PUT` `/{indicator}` below it | Lists two lights, both on. Setting one returns `400`, since the driver lacks the operation. |
| `GET`, `PUT`, `DELETE /nodes/{node}/traits` and `PUT`, `DELETE /nodes/{node}/traits/{trait}` | Manages traits. |
| `GET`, `POST /nodes/{node}/vifs` and `DELETE /nodes/{node}/vifs/{vif}` | Accepts attachments and lists none, as `noop` networking does. |
| `GET /nodes/{node}/vendor_passthru/methods` | Lists no methods. Calling one returns `400`. |
| `GET /nodes/{node}/bios`, `/firmware` | Lists no settings and no components. |
| `GET /nodes/{node}/inventory` | Returns `404`, since inspection finds no data. |
| `GET /nodes/{node}/history` and `GET /nodes/{node}/history/{event}` | Shows the failures of a node and the start and end of its cleaning, deployment, and servicing. |
| `GET /nodes/{node}/children` | Lists the nodes whose `parent_node` is this one. |
| `GET /nodes/{node}/ports`, `/portgroups` | Lists the ports or port groups of a node, which is named by its UUID. |
| `GET`, `DELETE /nodes/{node}/allocation` | Shows or removes the allocation of a node. |
| `GET`, `POST /ports`, `GET /ports/detail`, and `GET`, `PATCH`, `DELETE /ports/{port}` | Manages ports. |
| `GET`, `POST /portgroups`, `GET /portgroups/detail`, and `GET`, `PATCH`, `DELETE /portgroups/{portgroup}` | Manages port groups. `GET /portgroups/{portgroup}/ports` lists the members by the UUID of the group. |
| `GET`, `POST /chassis`, `GET /chassis/detail`, and `GET`, `PATCH`, `DELETE /chassis/{chassis}` | Manages chassis. `GET /chassis/{chassis}/nodes` lists the nodes of one. |
| `GET /volume`, `GET`, `POST /volume/connectors`, `/volume/targets`, and `GET`, `PATCH`, `DELETE` on one of them | Manages volume connectors and targets. A change needs a node that is powered off, and so does a removal unless the node is `enroll`, `manageable`, or `adopt failed`. |
| `GET /nodes/{node}/volume`, `/volume/connectors`, `/volume/targets` | Lists the ones of a node. The last two take its UUID. |
| `GET`, `POST /deploy_templates` and `GET`, `PATCH`, `DELETE /deploy_templates/{template}` | Manages deploy templates. |
| `GET`, `POST /runbooks` and `GET`, `PATCH`, `DELETE /runbooks/{runbook}` | Manages runbooks. `/traits` below one manages its traits. |
| `GET`, `POST /inspection_rules` and `GET`, `PATCH`, `DELETE /inspection_rules/{rule}` | Checks and stores inspection rules. No inspection runs them. |
| `GET /shards` | Counts the nodes of each shard. |
| `GET`, `POST /allocations` and `GET`, `PATCH`, `DELETE /allocations/{allocation}` | Manages allocations. |
| `GET /drivers` and `GET /drivers/{driver}` | Describes `fake-hardware`, the only driver. `/properties` and `/raid/logical_disk_properties` are below it. `/vendor_passthru/methods` lists no methods, and calling one returns `400`. |
| `GET /conductors` and `GET /conductors/{host}` | Describes the conductor `sandstack`. |

## First steps

With the [`openstack` CLI set up](../../README.md#use-the-openstack-cli)
with a system-scoped token, enroll a node and deploy it:

```sh
openstack baremetal node create --driver fake-hardware --name node-1
openstack baremetal node manage node-1 --wait
openstack baremetal node provide node-1 --wait
openstack baremetal node deploy node-1 --wait
openstack baremetal node show node-1 -c provision_state
```

[Hold an operation](#hold-and-fail-operations) to see its transitional state, then
fail it:

```sh
NODE=$(openstack baremetal node show node-1 -f value -c uuid)
CONTROL=http://127.0.0.1:8080/_sandstack/bare-metal
curl --fail -X PUT -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$CONTROL/hold-operations"
openstack baremetal node rebuild node-1
openstack baremetal node show node-1 -c provision_state -c reservation
curl --fail -X PUT -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$CONTROL/nodes/$NODE/fail-operation"
openstack baremetal node show node-1 -c provision_state -c last_error
curl --fail -X DELETE -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$CONTROL/hold-operations"
```

A node can be deleted once it is `available` again:

```sh
openstack baremetal node undeploy node-1 --wait
openstack baremetal node delete node-1
```

## Microversions

`X-OpenStack-Ironic-API-Version` or `OpenStack-API-Version: baremetal` selects a
microversion from 1.1 to 1.115, or `latest`. The default is 1.1. With
Gophercloud, set `Microversion` on the service client. Fields, filters,
and paths that are newer than the microversion are hidden or refused as in
Ironic.

## Provision states

A new node is in `enroll` from microversion 1.11 and in `available` before it.
These targets are accepted, each only in the states from which Ironic allows it.

| Target | From | To |
| --- | --- | --- |
| `manage` | `enroll`, `available`, or a failed clean, inspection, or adoption | `manageable` |
| `inspect` | `manageable`, `inspect failed` | `manageable` |
| `clean`, `provide` | `manageable` | `manageable`, `available` |
| `adopt` | `manageable`, `adopt failed` | `active` |
| `active` | `available`, `deploy failed` | `active` |
| `rebuild` | `active`, `deploy failed`, `error` | `active` |
| `rescue`, `unrescue` | `active`, `rescue`, or a failed one of the two | `rescue`, `active` |
| `service` | `active`, `service failed`, `service hold` | `active` |
| `deleted` | `active`, `rescue`, a waiting state, or a failed one | `available` |
| `abort` | a waiting or held state except `inspect wait`, `service failed` | the failed state, or `active` |
| `unhold` | a held state | the waiting state |

`abort` in `inspect wait` returns `400`, since the `fake` inspection of Ironic
lacks it. `complete-operation` and `fail-operation` below end such a wait.

A request in another state returns `400`, and one for a locked node returns
`409`. A node in maintenance refuses `active` and `rebuild`. The state change
finishes before the next request.

Manual cleaning knows the steps of the `fake` BIOS and firmware interfaces. A
step that the driver lacks leaves the node in `clean failed`. No service step
exists apart from Ironic's reserved ones, so any other ends in `service failed`.

`clean` and `service` take a `runbook` instead of steps. The node needs a trait
of the runbook, or before microversion 1.112 a trait with the name of the
runbook. `service` with a runbook needs microversion 1.108, since Ironic then
always sets `disable_ramdisk`.

## Hold and fail operations

Hold operations to observe the transitional states. The controls take
`SANDSTACK_ADMIN_TOKEN` in the `X-SandStack-Admin-Token` header. `{node}` is a
UUID.

| Request | Result |
| --- | --- |
| `PUT /_sandstack/bare-metal/hold-operations` | Holds later provision and power operations. |
| `DELETE /_sandstack/bare-metal/hold-operations` | Stops holding later operations. |
| `PUT /_sandstack/bare-metal/nodes/{node}/complete-operation` | Finishes the held operation. |
| `PUT /_sandstack/bare-metal/nodes/{node}/fail-operation` | Fails the held operation and records it in `last_error`. |
| `PUT /_sandstack/bare-metal/nodes/{node}/await-callback` | Moves held work to its waiting state, such as `wait call-back`. |
| `PUT /_sandstack/bare-metal/nodes/{node}/enter-hold` | Moves held work to its held state, such as `clean hold`. |

A held operation keeps the node locked: `reservation` is `sandstack`, and other
changes return `409`. The waiting and held states release the lock, so that
`abort`, `unhold`, and `deleted` can be tested. The last four controls return
`404` for an unknown node and `409` for one without an operation that can reach
the outcome. Completing a held `deleted` starts a held cleaning, which needs a
second completion. [Reset](reset.md) removes everything and stops holding.

## Allocations

`POST /allocations` answers in state `allocating`, and the next request shows
`active` with a node or `error` with a reason in `last_error`. A node is
suitable when it is `available`, has the resource class and traits, has no
instance, is not in maintenance, and has a known power state. SandStack knows
the power state only after a power request.

## Access

A token for the whole system reads and manages every node. A project sees the
nodes whose `owner` or `lessee` it is, and a project administrator can enroll
nodes that the project then owns. Drivers, conductors, and chassis need a
system-scoped token. Ironic answers a project token with `500` for drivers and
chassis and `403` for conductors, and so does SandStack.

The `service` role is limited to its own project, even in a project named
`service`, as Ironic does unless `rbac_service_role_elevated_access` is set.

A project administrator or manager can create runbooks that the project then
owns. Only the owner and the whole system see such a runbook, but a public one is
readable and usable by everyone. Only a system-scoped token makes a runbook
public, which removes its owner, or changes the owner. Deploy templates and
inspection rules need a system-scoped token.

Passwords and other secrets in `driver_info`, `instance_info`, the `properties`
of a volume target, and the arguments of a step are shown as `******`. A
sensitive inspection rule hides its conditions and actions.

## Differences from Ironic

- Attaching virtual media never reads the image, so the recorded failure is
  always that of the driver.
- History keeps every record until the node is removed. The steps in a record
  list their members in alphabetical order.
- The deeper structure of a configuration drive is not checked.
- Messages that quote a request body list its members in alphabetical order, and
  some schema messages are shorter.
- A JSON Patch error does not quote the stored `driver_info`, `instance_info`,
  volume properties, steps, or sensitive rules, where Ironic shows the
  credentials in them.
- A `boot_index` outside 32 bits returns `400`.
- Every error is JSON, whatever the `Accept` header asks for.
- The calls of a ramdisk, and `/events`, which Neutron calls, return `404`.

As in Ironic, the links of an inspection rule and of the next page of a list of
them point below `/inspection`, which serves nothing, and the `phase` argument
does not filter the list.

[controllers]: https://github.com/openstack/ironic/tree/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1
[conductor]: https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/conductor/manager.py
[state machine]: https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/states.py
[policy rules]: https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/policy.py
