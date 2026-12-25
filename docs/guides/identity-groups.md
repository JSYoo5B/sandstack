# Groups in the Identity sandbox

[Identity sandbox](identity.md)

Use groups to test a client that manages Keystone groups and their members,
or that grants roles through group membership. Groups live in memory for
that server instance. Obtain an administrator token from
[Administrator tokens](identity.md#administrator-tokens); fixture users hold
only a project `member` role, which Keystone's default policy does not admit
to these routes.

Behavior follows Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249` under
the default policy. See the [Keystone group handlers], the [Keystone group
manager], the [Keystone group SQL driver], and the [Keystone group
policies].

| Request | Success | Gophercloud v2.15.0 |
| --- | --- | --- |
| `GET /identity/v3/groups` | `200` with `groups` and collection `links` | `groups.List` |
| `POST /identity/v3/groups` | `201` with `group` | `groups.Create` |
| `GET /identity/v3/groups/{group_id}` | `200` with `group` | `groups.Get` |
| `PATCH /identity/v3/groups/{group_id}` | `200` with `group` | `groups.Update` |
| `DELETE /identity/v3/groups/{group_id}` | `204` | `groups.Delete` |
| `GET /identity/v3/groups/{group_id}/users` | `200` with `users` and collection `links` | `users.ListInGroup` |
| `GET /identity/v3/groups/{group_id}/users/{user_id}` | `204` when the user is a member | `users.IsMemberOfGroup` |
| `PUT /identity/v3/groups/{group_id}/users/{user_id}` | `204` | `users.AddToGroup` |
| `DELETE /identity/v3/groups/{group_id}/users/{user_id}` | `204` | `users.RemoveFromGroup` |
| `GET /identity/v3/users/{user_id}/groups` | `200` with `groups` and collection `links` | `users.ListGroups` |

Every `GET` route also accepts `HEAD`, which returns the same status and
headers with an empty body.

## Group bodies

A group contains `id`, `name`, `domain_id`, `description`, a self link, and
any additional attributes stored with it:

```json
{"group": {
  "id": "0c3f5a8d6b2e4e1f9a7d3c5b8e2f4a6d",
  "name": "readers",
  "domain_id": "default",
  "description": "",
  "team": "ops",
  "links": {"self": "http://127.0.0.1:8080/identity/v3/groups/0c3f5a8d6b2e4e1f9a7d3c5b8e2f4a6d"}
}}
```

## Create a group

The body requires `group.name`, 1 to 255 characters with at least one
non-space character. `domain_id` and `description` are optional; other
attributes are stored and returned as they were sent, with `:` and `-` in
their names replaced by `_`. A given `id` is ignored. Schema failures return
`400` with `Invalid input for field/attribute {field}. Value: {value}.
{reason}`.

SandStack checks the policy against the submitted `group`, then fills in
the domain: the token's domain for a domain-scoped token, otherwise
`default`. The name is stripped as Python's `str.strip` does, and a missing
`description` becomes `""`. An unknown domain returns `404` with
`Could not find domain: {domain_id}.`. A name already used in the domain
returns `409` with `Conflict occurred attempting to store group - Duplicate
entry found with name {name} at domain ID {domain_id}.`. A `PATCH` to a taken
name returns the same `409` without ` at domain ID {domain_id}`, unless its body
also names the domain, because the [Keystone conflict message] is built from the
submitted attributes.

## List groups

The list is sorted by group ID. The `domain_id` and `name` query parameters
filter by exact value, and a repeated parameter must match every value. Both
also take the `__contains`, `__startswith`, and `__endswith` [inexact filters]
and their case-insensitive `__i` forms, as do `domain_id` and `name` on a
group's users and `name` on a user's groups. Case-insensitive forms apply
before the page is cut; case-sensitive forms narrow the page afterwards, except
on a [group's users](#paging). A domain-scoped token sees only groups in its
domain.

The list validates `domain_id`, `name`, and `sort_dir` (`asc` or `desc`)
against the [Keystone group query schema] before the policy check, and
returns `400` for an invalid value. As in Keystone, `sort_key` and `sort_dir`
do not change the order.

## Read, update, and delete a group

`GET` and `PATCH` check the policy before the lookup, with the group as the
target when it exists. An unknown group ID returns `404` with
`Could not find group: {group_id}.` to a caller the policy allows, and
`403` to others.

`PATCH` requires a nonempty `group` object; `{"group": {}}` returns `400`
with `Invalid input for field/attribute group. Value: {}. {} should be
non-empty`. The schema runs before the token is checked, so a request with
no token and an invalid body returns `400`. Given attributes replace stored
ones. An `id` other than the path ID returns `400` with `Cannot change ID`,
and a `domain_id` other than the group's returns `400` with
`Cannot change Domain ID`.

`DELETE` looks the group up before the policy check, as Keystone loads the
target from its driver, so an unknown group returns `404` to any
authenticated caller. Deleting a group removes its memberships and its
project, domain, and system role assignments.

## Members

The membership routes check the policy first, with the group and the user
as targets when they exist. The group is then looked up before the user:
`Could not find group: {group_id}.` and `Could not find user: {user_id}.`
both return `404`.

- `PUT` adds the user. Adding an existing member returns `204` again.
- `GET` and `HEAD` return `204` for a member and `404` with
  `User '{user_id}' not found in group '{group_id}'` otherwise.
- `DELETE` removes the member, or returns the same `404` message when the
  user is not a member.

`GET /identity/v3/groups/{group_id}/users` returns user bodies as the user
read does. It accepts the `domain_id`, `enabled`, `name`, and
`password_expires_at` filters. `enabled` treats `0`, `f`, `false`, `n`, `no`,
and `off` as false and any other value as true, and its inexact comparators
behave as in the [user list](identity-users.md#list). `password_expires_at`
takes `{operator}:{timestamp}`, or a bare timestamp for `eq`, with the
operators `lt`, `lte`, `gt`, `gte`, `eq`, and `neq`; a user matches when one
of its stored passwords has an expiry that satisfies the comparison, and a
password without an expiry never matches. An unparsable timestamp returns
`400` with `Timestamp not in expected format.` and Keystone's client-error
suffix, and an unknown operator returns `400` with `The given operator
{operator} is not valid. It must be one of the following: 'eq', 'neq',
'lt', 'lte', 'gt', or 'gte'.`. These checks run before the group lookup. A
domain-scoped token sees only members in its domain.

## List a user's groups

`GET /identity/v3/users/{user_id}/groups` lists the groups the user belongs
to, each with `"membership_expires_at": null`. It accepts the `name`
filter. Keystone's policy admits administrators, system readers, readers
of the user's domain, and the user itself. An unknown user returns `404`
with `Could not find user: {user_id}.` to a caller the policy allows, and
`403` to others. A domain-scoped token sees only groups in its domain.

## Paging

`GET /identity/v3/groups` sorts by ID and pages by `limit` and `marker` as
[`GET /projects`](identity-projects.md) does, and an unknown marker returns
`404`. Without a filter, a page is marked truncated only when another group
follows it, because Keystone's [truncation decorator] reads one group more. With
a filter, a page holding `limit` groups is marked truncated even if nothing
follows. `limit=0` returns no groups without a filter and every match with one.

The two membership lists apply `limit` and ignore `marker`, like the lists in
[List limits](identity-catalog.md#list-limits). The user's group list limits
direct and expiring memberships separately and then cuts the combined list. It
is marked truncated only when one of the two exceeds `limit` on its own.

Keystone's [SQL limit] waits until the driver has applied every filter. With a
case-sensitive form, a group's users are therefore cut after filtering, and the
user's group list is cut before it but never marked truncated.

A domain token's restriction applies after each of these cuts, so a page can be
short or empty while marked truncated. See the [Keystone group SQL driver].

## Roles and tokens

A role granted to a group applies to every member when it authenticates,
including implied roles and inherited assignments. Removing a user from a
group revokes every token of that user, whether or not the group holds a
role, as Keystone persists a user revocation event. The user can
authenticate again with the roles it still holds. Deleting a group revokes
the tokens of its members only when the group holds a role assignment.
Adding a member does not affect existing tokens.

[Keystone group handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/groups.py
[Keystone group manager]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py#L1434-L1688
[SQL limit]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/sql/core.py#L530-L564
[truncation decorator]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/driver_hints.py#L25-L66
[Keystone group SQL driver]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/backends/sql.py#L359-L580
[Keystone group policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/group.py
[Keystone conflict message]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/sql/core.py#L589-L614
[inexact filters]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L900-L960
[Keystone group query schema]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/schema.py#L281-L297
