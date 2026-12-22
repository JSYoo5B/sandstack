# Server usage in the Compute sandbox

[Compute sandbox](compute.md)

Use a token from the [Identity fixture](identity.md) to read how long servers
ran within a period. This guide follows Nova at commit
`441df858f0e2ac98f571143797c17c40e5bf21a4`.

## Read usage

Use `usage.AllTenants` and `usage.SingleTenant` in Gophercloud v2.15.0. They
send `GET /os-simple-tenant-usage` and
`GET /os-simple-tenant-usage/{tenant_id}`. By default an administrator can list
every project, and a project reader can read its own project. See the
[Nova usage controller], [Nova usage policies], and [Gophercloud usage].

Read a `usage.SingleTenant` pager with `EachPage`. Its `AllPages` rejects the
`tenant_usage` object.

| Parameter | Behavior |
|---|---|
| `start`, `end` | `YYYY-MM-DDTHH:MM:SS`, optionally with a fraction, or `YYYY-MM-DD HH:MM:SS.ffffff`, in UTC. Each defaults to now. `end` is capped at now. |
| `detailed` | `1` adds `server_usages` to the list of all projects. The single-project response always has them. |
| `limit`, `marker` | From 2.40. `limit` is at most 1000. `marker` is a server ID, which may belong to a deleted server. |

Another date format returns `400`, as does a `start` that is not before `end`.
From 2.75 other query parameters return `400`.

## What is counted

A server is counted when it launched before the period ends and was not deleted
before the period starts. Hours run from the later of its launch and the period
start to the earlier of its deletion and the period end. Stopped, suspended,
and shelved servers keep accruing hours. A server that never launched is not
listed. Resize, rebuild, rescue, and unshelve move the launch time, so earlier
hours are no longer counted.

Each server is billed with its current flavor: `vcpus`, `memory_mb`, and
`local_gb`, the root and ephemeral disks. A deleted server has the state
`terminated`. Other servers report their VM state.

Results are ordered by project and server ID, and the totals cover only the
returned page. From 2.40 a full page has a `next` link, in
`tenant_usages_links` for the list and `tenant_usage_links` for one project.
A project with no usage returns `{"tenant_usage": {}}`.

Deleted servers stay in usage reports until [reset](reset.md).

[Nova usage controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/simple_tenant_usage.py
[Nova usage policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/simple_tenant_usage.py
[Gophercloud usage]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/usage/requests.go
