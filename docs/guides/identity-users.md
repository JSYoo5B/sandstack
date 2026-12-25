# Users in the Identity sandbox

[Identity sandbox](identity.md)

Use these routes to test a client that reads its own user or manages
Keystone users. Users live in memory for that server instance. Obtain an
administrator token from
[Administrator tokens](identity.md#administrator-tokens); fixture users hold
only a project `member` role, which Keystone's default policy admits to
their own user and token routes only.

Behavior follows Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249` under
the default policy and the default `[security_compliance]` and `[identity]`
configuration. See the [Keystone user handlers], the [Keystone identity
manager], the [Keystone identity SQL driver], the [Keystone user model],
and the [Keystone user policies].

| Request | Success | Gophercloud v2.15.0 |
| --- | --- | --- |
| `GET /identity/v3/users` | `200` with `users` and collection `links` | `users.List` |
| `POST /identity/v3/users` | `201` with `user` | `users.Create` |
| `GET /identity/v3/users/{user_id}` | `200` with `user` | `users.Get` |
| `PATCH /identity/v3/users/{user_id}` | `200` with `user` | `users.Update` |
| `DELETE /identity/v3/users/{user_id}` | `204` | `users.Delete` |
| `DELETE /identity/v3/users/{user_id}/tokens` | `204` | none |
| `POST /identity/v3/users/{user_id}/password` | `204` | `users.ChangePassword` |

`GET` routes also accept `HEAD`, which returns the same status and headers
with an empty body.

## User bodies

A user contains `id`, `name`, `domain_id`, `enabled`, `options`,
`password_expires_at`, a self link, `default_project_id` when set, and any
additional attributes stored with it, such as `description`:

```json
{"user": {
  "id": "<user_id>",
  "name": "alice",
  "domain_id": "default",
  "enabled": true,
  "description": "first user",
  "options": {"lock_password": true},
  "password_expires_at": null,
  "links": {"self": "http://127.0.0.1:8080/identity/v3/users/<user_id>"}
}}
```

Passwords never appear. `password_expires_at` stays `null` because the
default configuration sets no password expiry. `options` lists only the
options that are set. The `PATCH` response also carries an `extra` object
with the additional attributes, as Keystone returns its storage
dictionary there; Gophercloud reads `Extra` from it.

## Create

`POST` takes `user` with a required `name` and optional `domain_id`,
`password`, `default_project_id`, `enabled`, `description`, `federated`,
`options`, and additional attributes. Without `domain_id` the user goes to
the domain of a domain-scoped token, otherwise to `default`, which
is [Keystone bug 1283539]. The name is
trimmed. Additional attribute names have `:` and `-` replaced by `_`, and
`extra` and `password_expires_at` keys are ignored. A `null` option is not
stored. A name already used in the domain returns `409`, an unknown domain
`404`, and a `default_project_id` naming a domain project `400`.
The `federated` field links the local user to existing identity providers
and protocols; see [Stored federated identities](identity-user-federation.md).

## Update

`PATCH` takes `user` with at least one attribute from the create schema.
Keystone checks the policy against the stored user first, so a member
receives `403` for an unknown user ID and an administrator `404`. Then:

| Condition | Response |
| --- | --- |
| `id` differs from the path | `400` with `Cannot change ID` |
| `id` is `null` | `400` with `Cannot change user ID` |
| `domain_id` differs from the stored one | `400` with `Cannot change Domain ID` |
| `default_project_id` names a domain project | `400` with `User's default project ID cannot be a domain ID: {id}` |
| `federated` references a missing provider or protocol | `400`; see [Stored federated identities](identity-user-federation.md) for replacement and failure behavior |
| `name` used by another user in the domain | `409` with `Duplicate entry found with name {name}`, plus ` at domain ID {domain_id}` when the body names the domain |

Additional attributes are merged: named ones are replaced and others kept.
`options` are merged the same way, and a `null` option removes it.
`enabled: null` keeps the current state.

`multi_factor_auth_rules` and `multi_factor_auth_enabled` options control
[MFA token issuance and auth receipts](identity-mfa.md).

Changing `enabled`, or setting a non-null `password`, revokes every token
of the user, including application credential tokens. Re-enabling a user
does not restore tokens revoked by disabling it. A token issued in the same
second as either change is [refused as well](identity-revocation-events.md#tokens-issued-in-the-same-second). A `null` password removes
the password without revoking tokens. An administrator reset ignores
`lock_password`.

## Delete

`DELETE` removes the user, its group memberships, project, domain, and
system role assignments, application credentials, EC2 credentials, and
tokens.

## Revoke a user's tokens

`DELETE /users/{user_id}/tokens` follows the `admin_or_owner` rule, so an
administrator or the user itself may call it. The policy check runs before
the lookup: an unknown user returns `403` to a member and `404` to an
administrator. All the user's tokens, including the calling token, become
invalid.

## List

`GET /users` follows the `identity:list_users` policy. A domain-scoped
token lists only users of its domain. Query parameters are validated first,
even without a token:

| Parameter | Behavior |
| --- | --- |
| `domain_id`, `name` | Exact match. `name` must be non-empty. |
| `enabled` | Keystone's boolean strings; `0`, `f`, `false`, `n`, `no`, and `off` select disabled users, others enabled users. |
| `{attribute}__contains`, `__startswith`, `__endswith` | Case-sensitive substring match on `name` or `domain_id`. |
| `{attribute}__icontains`, `__istartswith`, `__iendswith` | Case-insensitive SQL `LIKE` match, where `%` and `_` in the value are wildcards. |
| Other comparators | Ignored. |
| `enabled__contains` | `400` when any user is left to compare. `enabled__startswith` and `enabled__endswith` return `500`. Case-insensitive comparators match no user; in Keystone the database decides, and PostgreSQL refuses them. The values of a repeated parameter apply together, at its first position. See [inexact match]. |
| `idp_id`, `protocol_id`, `unique_id` | Select stored associations on the same row; see [Federation filters](identity-user-federation.md#list-filters). |
| `password_expires_at` | `{op}:{timestamp}` with `lt`, `lte`, `gt`, `gte`, `eq`, or `neq`, or a bare timestamp for `eq`. Matches users with any stored password expiry that satisfies it. |
| `limit`, `marker` | Page through users ordered by ID. |

Keystone compares `password_expires_at` against every retained password
row. A replaced password expires at the moment of replacement, so after a
password change the user matches `lt:{later time}` although its current
password has no expiry. An unknown operator returns `400` with
`The given operator {op} is not valid. It must be one of the following: 'eq', 'neq', 'lt', 'lte', 'gt', or 'gte'.`,
and an unparsable timestamp `400` with `Timestamp not in expected format.`
followed by Keystone's client error sentence. The timestamp takes the ISO 8601
forms of oslo.utils, such as `2030`, `20300102T0304Z` or an offset like
`+0900`, and is UTC without an offset. It is checked before the operator.

Without `limit` or `marker`, users appear in creation order. With either,
they are ordered by ID, as Keystone's SQL driver paginates by ID. A
`limit` above 1000 is capped. When the page is cut short the response adds
`"truncated": true` and a `next` link carrying the last ID as `marker`.
Without other filters that happens only when more users exist; with a
filter, whenever the page is full. The case-sensitive comparators and the
domain of a domain-scoped token apply after the page is cut, so a page can be
short or empty while marked truncated. `limit=0` returns no users, marked truncated
when any user follows the `marker`. With a filter it returns every match, marked
truncated even without one, as Keystone's
[SQL driver](https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/backends/sql.py#L209-L248)
reads a zero limit as the largest page. An unknown `marker` returns `404` with
`Marker {marker} could not be found.`. A `limit` that is not an integer returns
`500`; see [Negative limits](identity-catalog.md#negative-limits).

## Read

`GET /users/{user_id}` admits administrators, system readers, domain
readers for users of their domain, and the user itself. An unknown user
returns `403` to a member and `404` to an allowed caller. The user ID path
segment is decoded once; a double-escaped ID remains subject to the owner
policy.

## Change a password

`POST /users/{user_id}/password` works for every stored user as described
in [Password changes](identity-passwords.md). The original password is
checked first, then the user state:

| Condition | Response |
| --- | --- |
| Wrong original password, unknown user, or no password | `401` with `The request you have made requires authentication.` |
| Disabled user | `401` with `The account is disabled for user: {user_id}.` |
| `lock_password` option set | `400` with `You cannot change your password at this time due to password policy disallowing password changes. Please contact your administrator to reset your password.` |

The default configuration keeps no password history
(`unique_last_password_count = 0`) and no minimum age
(`minimum_password_age = 0`), so the same password may be set again
immediately. `ignore_change_password_upon_first_use`,
`ignore_password_expiry`, `ignore_lockout_failure_attempts`,
`ignore_user_inactivity`, and the multi-factor options are stored and
returned but change nothing, because the features they exempt are disabled
by default.

[inexact match]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/server/flask/common.py#L804-L835

## Not modeled

- MySQL's case-insensitive collation for exact `name` filters; SandStack
  compares exactly.
- Database rules for a case-insensitive `LIKE` on the boolean `enabled` column.
  SandStack matches no user.
- Non-default `[security_compliance]` settings such as lockout, password
  expiry, history, and change on first use.

## Verification

Run `go test ./...`. Application tests cover create normalization, update
merging and errors, token revocation on enable changes and password resets,
password change states, list filters, password expiry history, and paging.
Raw HTTP tests cover list filters, links, paging, query validation, policy,
update responses and errors, password change errors, and token revocation.
Gophercloud checks create, update, filtered list, get, and delete. The
`identity-admin-users` conformance scenario runs the same flow; no reference
OpenStack deployment was observed for it.

[Keystone bug 1283539]: https://bugs.launchpad.net/keystone/+bug/1283539
[Keystone user handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py
[Keystone identity manager]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py
[Keystone identity SQL driver]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/backends/sql.py
[Keystone user model]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/backends/sql_model.py
[Keystone user policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/user.py
