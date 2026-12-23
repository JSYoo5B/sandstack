# Project and domain limits

Limits override a [registered limit](identity-registered-limits.md) for a
project or domain. They are stored Identity data. They do not enforce
Compute, Networking or Storage quotas. Authenticate through the
[Identity API](identity.md); writes require an administrator with project
or system scope under Keystone's default policy.

| Request | Behavior |
| --- | --- |
| `POST /identity/v3/limits` | Creates a nonempty batch atomically and returns `201`. |
| `GET /identity/v3/limits` | Lists limits visible to the token and matching its filters. |
| `GET /identity/v3/limits/{id}` | Reads a limit after enforcing its owner policy. |
| `PATCH /identity/v3/limits/{id}` | Updates the resource limit and description; returns `200`. |
| `DELETE /identity/v3/limits/{id}` | Removes a limit and returns `204`. |
| `GET /identity/v3/limits/model` | Returns the default `flat` enforcement model. |

GET routes also support HEAD. Gophercloud v2.15.0 provides Identity v3
`limits.BatchCreate`, `List`, `Get`, `Update`, `Delete` and `GetEnforcementModel`.

## Values and references

Each create entry requires `service_id`, `resource_name`, `resource_limit`
and exactly one of the `project_id` and `domain_id` keys. The owner schemas
permit null; key presence determines the exclusive choice. A non-null
owner must exist. The pinned SQL path returns `500` for an explicitly null
`project_id` with no `domain_id`, while an explicitly null `domain_id` can
create an ownerless row. These inputs pass schema validation but follow
different backend paths. Passing a domain root as `project_id` is normalized to
`domain_id` by the manager.

The service, optional region and resource name must match a registration
exactly. A regional registration does not substitute for a regionless one.
Missing registrations return `403`. Resource limits range from `-1`
through `2147483647`. The default flat model accepts values without
comparing them to a parent, domain or registered default. The optional
`strict_two_level` model and configurable enforcement models are not
implemented.

The response includes both nullable owner fields, nullable `region_id` and
`description`, integer `resource_limit`, the service and resource name,
generated `id` and `links.self`. Batch responses omit top-level collection
links. Unknown create fields and owner/reference changes in PATCH return
`400`.

The pinned backend has a truthiness check on PATCH: `resource_limit: 0`,
`description: ""` and `description: null` leave their old values unchanged.
Nonzero values, including `-1`, and nonempty descriptions apply normally.
An empty PATCH is accepted. These update semantics differ from those of
registered limits.

Any associated project or domain limit blocks registration updates and
deletion with `403`, including description-only and default-only changes.
Deleting a project removes its limits. Domain-owned rows survive domain
deletion in the pinned backend because the cleanup selects `project_id`
only. Administrators can still read and delete those rows. Reset removes
all runtime limits.

## Read policies and lists

The default read policies distinguish listing from reading one limit.
System-scoped tokens and tokens with `admin` or `service` can list across
owners. Domain-scoped tokens list their domain's limits and the limits of
projects in that domain. Project-scoped tokens list their own project's
limits. Valid unscoped tokens receive an empty list and can read the model.
The service role's global list access does not by itself grant access to
every individual limit.

Individual reads build a policy target from the limit and its owner before
enforcement. A missing or foreign limit can return `403` to a member,
while an administrator receives `404` for a missing ID. `PATCH` and `DELETE`
on one limit look it up before policy, as the [Keystone policy enforcer] loads
their target, and return `404` to any authenticated caller.

List filters include `service_id`, `region_id`, `resource_name`,
`project_id` and `domain_id`, with the existing Identity inexact comparator
and repeated-filter behavior. Domain visibility is applied after the
backend list limit, so a limited response can contain fewer visible rows
than requested. List limits, truncation and links follow the
[registered-limit behavior](identity-registered-limits.md#filtering-and-list-limits),
including ignored markers. Avoid following limited next links repeatedly.
On every Identity collection, a next link
[keeps the query keys in request order](https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L736-L757)
and appends `marker` and `limit` when the request lacks them.

## Contract sources

This resource group follows Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249`: [handlers], [schemas],
[manager], [SQL backend], [policies] and the [flat model]. Gophercloud and
raw HTTP checks cover the stored-state API and its source-derived quirks.
The `identity-limits` conformance scenario runs against configured targets;
in-process comparisons do not establish a reference-cloud result.

[handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/limits.py
[schemas]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/limit/schema.py
[manager]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/limit/core.py
[SQL backend]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/limit/backends/sql.py
[policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/limit.py
[flat model]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/limit/models/flat.py
[Keystone policy enforcer]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/rbac_enforcer/enforcer.py#L182-L247
