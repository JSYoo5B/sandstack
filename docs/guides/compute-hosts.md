# Hosts in the Compute sandbox

[Compute sandbox](compute.md)

The `os-hosts` API is served below microversion 2.43 and returns `404`
from it. Every call needs the `admin` role on a project-scoped token,
under `os_compute_api:os-hosts:{list,show,update,reboot,shutdown,start}`.
Gophercloud v2.15.0 has no `os-hosts` calls.

`GET /os-hosts` lists one entry per enabled service of the host
`sandstack`, with `service` `compute`, `scheduler`, or `conductor`, and
takes a `zone` filter.

`GET /os-hosts/sandstack` returns resources for `(total)`, `(used_now)`,
`(used_max)`, and then each project with a server on the host.
`(used_max)` and the projects add the flavors' vCPUs, RAM, and root plus
ephemeral disk.

SandStack follows Nova's fake virt driver for the other calls, which
change nothing:

| Call | Response |
| --- | --- |
| `PUT /os-hosts/sandstack` with `status` `enable` or `disable` | `status` `enabled` or `disabled` |
| `PUT /os-hosts/sandstack` with `maintenance_mode` | `on_maintenance` or `off_maintenance` |
| `GET /os-hosts/sandstack/{startup,shutdown,reboot}` | `power_action` naming the call |

Another host gets `404` `Host '{host}' is not mapped to any cell`. A query
parameter on the `GET` calls for one host gets `500` naming `KeyError`,
because Nova gives them an empty query schema. To disable the compute
service, use [os-services](compute-services.md). See the [Nova hosts API], [Nova fake driver], and [Nova query validation].

[Nova hosts API]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/hosts.py
[Nova query validation]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/__init__.py#L351-L376
[Nova fake driver]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/fake.py#L656-L672
