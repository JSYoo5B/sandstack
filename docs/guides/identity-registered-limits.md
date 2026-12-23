# Registered limits

Registered limits define a default integer limit for a service resource,
optionally in one region. Authenticate through the [Identity API](identity.md)
and obtain an [administrator token](identity.md#administrator-tokens) for
writes. Gophercloud v2.15.0 provides `registeredlimits.BatchCreate`, `List`,
`Get`, `Update`, and `Delete` in its Identity v3 client.

| Request | Behavior |
| --- | --- |
| `POST /identity/v3/registered_limits` | Creates a nonempty batch atomically and returns `201`. |
| `GET /identity/v3/registered_limits` | Lists definitions with `service_id`, `region_id`, and `resource_name` filters. |
| `GET /identity/v3/registered_limits/{id}` | Returns one definition or `404`. |
| `PATCH /identity/v3/registered_limits/{id}` | Updates the supplied fields and returns `200`. An empty object is allowed. |
| `DELETE /identity/v3/registered_limits/{id}` | Removes a definition and returns `204`, or `404` when missing. |

GET routes also accept HEAD with the same status and headers and no body.
Each definition includes `id`, `service_id`, nullable `region_id`,
`resource_name`, integer `default_limit`, nullable `description`, and a
`links.self` URL. The POST response contains `registered_limits` without
top-level collection links. GET collections include `links.self`,
`links.next` and `links.previous`; the latter two normally contain null.

## Values, references and atomicity

Each create entry requires a UUID-format `service_id`, `resource_name`,
and `default_limit`. Limits range from `-1` through `2147483647`, including
zero. Booleans and fractional numbers are rejected. Resource names contain
one through 255 Unicode characters and at least one character outside
Python's whitespace class. Values retain surrounding whitespace.
Descriptions allow at most 255 Unicode characters or null. Regions accept
a nonempty ID of at most 255 characters or null. Omitted region and
description values appear as null; PATCH null clears them and omission
preserves them. Unknown request fields, including caller-supplied IDs,
return `400`.

Referenced services and non-null regions must exist. Invalid references
return `400` before the backend looks up a PATCH target. The entire batch
is checked before any definition is published: duplicate tuples or a late
invalid reference leave every previous definition unchanged.

The unique tuple is `(service_id, region_id, resource_name)`, including
regionless definitions. Duplicate tuples return `409` with
`Conflict occurred attempting to store registered_limit - Duplicate entry.`
The pinned SQL backend also checks this tuple against the current row on
PATCH. Explicitly resubmitting an unchanged service, resource name or
region can therefore return `409`. Description/default-only updates and
empty PATCHes do not perform that tuple check. Associated [project or domain
limits](identity-limits.md) block all updates and deletion with `403`.
A changed tuple can move a
definition to another existing service or region when it is unique.

Deleting a referenced service or region succeeds with `204`, and the
registered limit keeps the deleted ID: Keystone's [database
migration](https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/sql/migrations/versions/27e647c0fad4_initial_version.py#L328-L342)
creates no foreign key for either column. Later updates check only the
service and region named in the request.
Reset discards runtime registrations alongside the other Identity data.

## Filtering and list limits

Supported filter keys combine with AND, including repeated values.
Keystone-style inexact comparators use the existing Identity list-filter
behavior. Unsupported query keys are ignored; the declared scalar filters
still undergo schema validation. No project owner is attached to a
registration. Valid project-, domain-, system-scoped and unscoped tokens
can read registrations through the empty read-policy check. Creation,
updates and deletion require the default administrator policy with a
project or system scope; domain-admin and unscoped tokens cannot write.

A nonempty `limit` query uses its first value, Python decimal conversion,
and the default maximum of 1000. A zero limit returns no records. A result
that actually loses records includes `truncated: true`; an exactly full
result is not marked truncated. The collection self URL retains the raw
query. A truncated nonempty result has a next URL that collapses query
keys to their first values and replaces `marker` and the effective limit.

The pinned registered-limit SQL list **ignores the marker**. Following that
next link can return the same first records again. Use an unbounded SDK
list or stop after one limited response instead of treating it as working
cursor traversal. A zero-record truncated response has no next link.
Invalid integer conversion produces the local generic `500` after policy
enforcement. An unfiltered `limit=-1` returns an empty truncated list; see
[Negative limits](identity-catalog.md#negative-limits).
Configured default list limits are not exposed by the sandbox.

## Contract sources

This resource group follows Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249`. The [handlers] define the
routes, wrappers and enforcement order; the [schemas] define the integer,
nullable and closed-object constraints. The [backend] implements batch
transactions and tuple checks. The [manager] validates references before
backend operations. The [policies] allow reads through the empty policy
check and restrict writes to administrators. List limiting and links follow
the [common resource wrapper] and the [SQL limit helper].

The SDK, raw HTTP and app/store tests cover CRUD, both nullable fields,
boundary values, bulk rollback, filtering, truncation, policy ordering,
reference failures, tuple conflicts, detached records and reset. The
`identity-registered-limits` conformance scenario runs the same client flow
against configured targets. Local in-process comparisons establish local
behavior; they do not establish a reference-cloud result. [Project and domain limits](identity-limits.md) store overrides separately;
registrations here do not enforce Compute, Networking or Storage quotas.

[handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/registered_limits.py
[schemas]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/limit/schema.py#L21-L183
[backend]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/limit/backends/sql.py#L164-L241
[manager]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/limit/core.py
[policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/registered_limit.py
[common resource wrapper]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L701-L765
[SQL limit helper]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/sql/core.py#L474-L493
