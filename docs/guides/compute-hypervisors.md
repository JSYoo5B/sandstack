# Hypervisors in the Compute sandbox

[Compute sandbox](compute.md)

Use an administrator token to read the compute node of SandStack's single
compute host. This guide follows Nova at commit
`441df858f0e2ac98f571143797c17c40e5bf21a4`.

## The compute node

SandStack has one compute host, `sandstack`, whose node has the same
name. The node reports what Nova's fake virt driver reports: hypervisor
type `fake`, version `1000`, `1000` vCPUs, `800000` MiB of memory,
`600000` GiB of local disk, `disk_available_least` `0`, and a fixed CPU
description. `host_ip` is `127.0.0.1`. The node's `status` is `disabled`
while its `nova-compute` service is disabled and `enabled` otherwise, and
its `state` is `down` while the service is forced down and `up` otherwise.
The detail `service` carries the service's `disabled_reason`. See
[Update the compute service](compute-services.md#update-the-compute-service).
Below 2.53 the node
and its service have the ID `1`; from 2.53 they have the UUIDs
`5f2e9a77-3c1d-4b8e-a0f4-6d7c8e9b1a2f` and
`8a4b6c2d-9e1f-4a3b-b5c7-d8e9f0a1b2c3`.

Usage follows the Nova resource tracker for every server placed on the
host, which excludes servers held before scheduling, servers that failed
to build, and shelved offloaded servers. `vcpus_used` sums the flavor
vCPUs. `memory_mb_used` starts at Nova's default `reserved_host_memory_mb`,
`512`, and adds the flavor memory. `local_gb_used` adds the root disk,
which is `0` for a volume-backed server, the ephemeral disk, and the swap
in whole GiB. A server waiting for resize confirmation counts both its
new and its old flavor. `free_ram_mb` and `free_disk_gb` subtract the
usage from the totals, `running_vms` counts the placed servers, and
`current_workload` counts those with a task state. Usage reflects the
current servers at each read. See the [Nova fake driver], [Nova resource
tracker usage], [Nova resource tracker migrations], and [Nova workload].

## List and show hypervisors

Use `hypervisors.List`, `hypervisors.Get`, and `hypervisors.GetStatistics`
in Gophercloud v2.15.0. `GET /os-hypervisors` returns `id`,
`hypervisor_hostname`, `state`, and `status`. `GET /os-hypervisors/detail`
and `GET /os-hypervisors/{hypervisor_id}` add the usage, the `service`
with `id`, `host`, and `disabled_reason`, and `cpu_info`, which
describes an `x86_64` Intel Nehalem CPU, as a JSON string below 2.28 and an
object from 2.28. See the [Nova hypervisor view] and [Nova fake CPU].

From 2.88, the detailed views drop `cpu_info` and the usage fields
(`vcpus`, `vcpus_used`, `memory_mb`, `memory_mb_used`, `local_gb`,
`local_gb_used`, `free_ram_mb`, `free_disk_gb`, `disk_available_least`,
`current_workload`, and `running_vms`) and add `uptime`, which is `null`
because the emulated virt driver reports no uptime.

Below 2.53, the show route takes the integer ID, and another value
returns `404` `Hypervisor with ID '{id}' could not be found.`. From 2.53
it takes the UUID, a value that is not UUID-like returns `400`
`Invalid uuid {id}`, and another UUID returns the same `404`.

From 2.33, both lists accept `limit` and `marker`. `limit` is capped at
`1000`, and `0` returns an empty list. The marker is the node's integer
ID or UUID at any microversion, and another marker returns `400`
`marker [{marker}] not found`. When the page holds `limit` nodes, or
`1000` without a limit, the response adds `hypervisors_links` with a
`next` link whose `marker` is the last `id`; below 2.53 the link drops
parameters other than `limit`. From 2.53 the lists also
accept `hypervisor_hostname_pattern` and `with_servers`, and the show
route accepts `with_servers`. The pattern is a case-insensitive SQL
`LIKE` substring match in which `_` matches one character, `%` any run,
and `\` escapes the next character; with `limit` or a non-empty `marker`
it returns `400` `Paging over hypervisors with the
hypervisor_hostname_pattern query parameter is not supported.`, and a
pattern that matches nothing returns `404` `No hypervisor matching
'{pattern}' could be found.`. A true `with_servers` adds `servers`, the
`name` (the `OS-EXT-SRV-ATTR:instance_name`, not the display name) and `uuid`
of each placed server in creation order; with no
placed server, `servers` is omitted below 2.75 and is `[]` from 2.75.

Query parameters are validated against Nova's schemas before the policy
check: from 2.33 `limit` must be digits, and from 2.53 each parameter may
appear once, the pattern must be 1 to 255 letters, digits, `-`, `.`, or
`_`, `with_servers` must be one of Nova's boolean strings, and another
parameter returns `400` `Additional properties are not allowed (...)`.
Below 2.33 query parameters are ignored. See the [Nova hypervisor
controller], [Nova hypervisor query schemas], and [Nova collection
links].

## Statistics, search, and servers

Through 2.87, `GET /os-hypervisors/statistics` returns `hypervisor_statistics` with
`count` `1` and the node's totals and usage. Nova counts only nodes of
enabled `nova-compute` services, so while the service is disabled every
value is `0`. From 2.88 the route returns `404` `The resource could not be
found.`. Below 2.53,
`GET /os-hypervisors/{pattern}/search` returns the list view of the nodes
that match the pattern, and `GET /os-hypervisors/{pattern}/servers` adds
`servers` when the node has placed servers; a pattern that matches
nothing returns the `404` above. While they are served, these three routes
and the uptime route return `500` naming `KeyError` for any query parameter,
because Nova gives them an empty query schema. From 2.53 the search and
servers routes return `404` `The resource could not be found.`. See the [Nova hypervisor routes],
[Nova compute node statistics], and [Nova query validation].

## Uptime

Through 2.87, `GET /os-hypervisors/{hypervisor_id}/uptime` validates the ID
as the show route does, returns the same `404` for another node, and otherwise
returns `501` `The requested functionality is not supported.` with the
`notImplemented` fault, because Nova's fake virt driver reports no
uptime statistic and does not implement the host uptime call. While the
`nova-compute` service is [forced down](compute-services.md#effects-on-scheduling),
Nova refuses the call first with `400` `Compute service of sandstack is
unavailable at this time.`. In Gophercloud, `hypervisors.GetUptime` returns
the `501` error. From 2.88 the route returns `404` `The resource could not
be found.`. See the [Nova hypervisor uptime], [Nova driver uptime],
and [Nova feature not supported].

This differs from Nova with libvirt, which returns the output of the host's
[`uptime` command](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L12638-L12641).
SandStack has no host whose uptime it could report, so it keeps the answer of
a driver without the call.

## Policy

Every route requires its `os_compute_api:os-hypervisors:{list,
list-detail, show, statistics, search, servers, uptime}` rule, which defaults to
`context_is_admin`. Another token returns `403`. See [Compute
policies](compute-policy.md) and the [Nova hypervisor policies].

[Nova fake driver]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/fake.py#L136-L155
[Nova fake CPU]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/fake.py#L507-L539
[Nova query validation]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/__init__.py#L351-L376
[Nova resource tracker usage]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/resource_tracker.py#L1472-L1494
[Nova resource tracker migrations]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/resource_tracker.py#L1519-L1593
[Nova workload]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/stats.py#L70-L78
[Nova hypervisor view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L51-L127
[Nova hypervisor controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L138-L388
[Nova hypervisor query schemas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/hypervisors.py#L19-L65
[Nova collection links]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L415-L445
[Nova hypervisor routes]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L443-L553
[Nova compute node statistics]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L925-L1001
[Nova hypervisor uptime]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hypervisors.py#L381-L442
[Nova driver uptime]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/driver.py#L1710-L1718
[Nova feature not supported]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L491-L494
[Nova hypervisor policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/hypervisors.py#L37-L124
