# Removed Compute resources

[Compute sandbox](compute.md)

Nova keeps the routes of APIs it has removed and answers them `410` at
every microversion. SandStack does the same, with and without the project
ID in the path:

```json
{"computeFault":{"code":410,"message":"This resource is no longer available.  No forwarding address is given."}}
```

| Path | Methods |
| --- | --- |
| `/os-agents` | `GET`, `POST` |
| `/os-agents/{id}` | `PUT`, `DELETE` |
| `/os-cells` | `GET`, `POST` |
| `/os-cells/capacities`, `/os-cells/detail`, `/os-cells/info` | `GET` |
| `/os-cells/sync_instances` | `POST` |
| `/os-cells/{id}` | `GET`, `PUT`, `DELETE` |
| `/os-cells/{id}/capacities` | `GET` |
| `/os-certificates` | `POST` |
| `/os-certificates/{id}` | `GET` |
| `/os-cloudpipe` | `GET`, `POST` |
| `/os-cloudpipe/{id}` | `PUT` |
| `/os-fixed-ips/{id}` | `GET` |
| `/os-fixed-ips/{id}/action` (`reserve`, `unreserve`) | `POST` |
| `/os-floating-ip-dns` | `GET` |
| `/os-floating-ip-dns/{id}` | `PUT`, `DELETE` |
| `/os-floating-ip-dns/{domain}/entries/{id}` | `GET`, `PUT`, `DELETE` |
| `/os-floating-ips-bulk` | `GET`, `POST` |
| `/os-floating-ips-bulk/{id}` | `GET`, `PUT` |
| `/os-fping`, `/os-fping/{id}` | `GET` |
| `/os-networks`, `/os-networks/add` | `POST` |
| `/os-networks/{id}` | `DELETE` |
| `/os-networks/{id}/action` (`disassociate`, `disassociate_host`, `disassociate_project`, `associate_host`) | `POST` |
| `/os-security-group-default-rules` | `GET`, `POST` |
| `/os-security-group-default-rules/{id}` | `GET`, `DELETE` |
| `/os-tenant-networks` | `POST` |
| `/os-tenant-networks/{id}` | `DELETE` |
| `/servers/{id}/consoles` | `GET`, `POST` |
| `/servers/{id}/consoles/{console}` | `GET`, `DELETE` |
| `/servers/{id}/os-virtual-interfaces` | `GET` |

A request needs a valid token but no particular role, and the named
resource is not looked up. Before the `410`, a `Content-Type` other than
JSON, the Compute JSON media type, or `text/plain` gets `415`, and a
`POST` or `PUT` body that is not JSON gets `400`. The action paths also
get `400` for a body without exactly one known action. A `GET` with a query
parameter gets `500` naming `KeyError`, because Nova gives these routes an
empty query schema. See the [Nova routes], [Nova request handling], and
[Nova query validation].

[Nova routes]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/routes.py
[Nova query validation]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/__init__.py#L351-L376
[Nova request handling]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L505-L660
