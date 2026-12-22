# Compute security group proxy

[Compute sandbox](compute.md)

Nova's `os-security-groups` and `os-security-group-rules` routes manage
the same [security groups](network-security.md) as the Networking API. Use
the Networking API for new code. From microversion 2.36 the routes return
`404`.

| Path | Methods |
| --- | --- |
| `/os-security-groups` | `GET`, `POST` |
| `/os-security-groups/{id}` | `GET`, `PUT`, `DELETE` |
| `/os-security-group-rules` | `POST` |
| `/os-security-group-rules/{id}` | `DELETE` |

A group shows its ingress rules only, and every rule created here is an
ingress rule. The list holds the project's own groups ordered by project
and name; `offset` and `limit` apply, and an administrator sees every
project with `all_tenants`.

A CIDR rule needs `ip_protocol`, `from_port`, and `to_port`; the protocol
is `tcp`, `udp`, or `icmp`, and a missing `cidr` means `0.0.0.0/0`. A rule
for a remote `group_id` opens every port when the ports are omitted.
Netmask notation such as `10.0.0.0/255.0.0.0` is rejected.

Errors follow Nova's translation of Networking errors:

- A duplicate CIDR rule gets `400`; a duplicate group rule or an exceeded
  quota gets `403`.
- Deleting the default or a bound group gets `400`.
- Renaming the default group gets `500`.
- Deleting a shared group of another project returns `202` and keeps it.

See the [Nova security group API], [Nova Networking calls], and
[Nova security group policy].

[Nova security group API]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/security_groups.py
[Nova Networking calls]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/security_group_api.py
[Nova security group policy]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/security_groups.py
