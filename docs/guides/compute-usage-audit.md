# Instance usage audit log in the Compute sandbox

[Compute sandbox](compute.md)

`GET /os-instance_usage_audit_log` reports the audit tasks of the month
most recently completed, and
`GET /os-instance_usage_audit_log/{before}` of the month completed before
a timestamp such as `2026-03-15 12:00:00`, with optional microseconds.
Another timestamp gets `400`. Gophercloud v2.15.0 has no call for either.

Both need the `admin` role on a project-scoped token, under
`os_compute_api:os-instance-usage-audit-log:list` and `:show`.

Nova's periodic audit task is off by default, and SandStack runs none.
`log` is therefore empty, every count of done and running hosts,
instances, and errors is `0`, and the one compute host `sandstack` is in
`hosts_not_run`. Periods are calendar months in UTC from the sandbox
clock. See the [Nova audit log], [Nova audit periods], and [Nova audit
policies].

[Nova audit log]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_usage_audit_log.py#L34-L130
[Nova audit periods]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/utils.py#L120-L220
[Nova audit policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/instance_usage_audit_log.py
