# Roles and implied roles in the Identity sandbox

[Identity sandbox](identity.md)

Use roles to test a client that defines Keystone roles, marks them
immutable, or builds role inference rules. Roles live in memory for that
server instance; a [sandbox reset](reset.md) restores the bootstrap roles
`admin`, `manager`, `member`, `reader`, and `service` with their fixed IDs,
the `immutable` option, and the chain `admin` → `manager` → `member` →
`reader`. Obtain an administrator token from
[Administrator tokens](identity.md#administrator-tokens).

Behavior follows Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249` under
the default policy. See the [Keystone role handlers], the [Keystone role
inference handler], the [Keystone role manager], the [Keystone role SQL
driver], the [Keystone role schemas], and the [Keystone role policies] and
[Keystone implied role policies].

| Request | Success | Gophercloud v2.15.0 |
| --- | --- | --- |
| `GET /identity/v3/roles` | `200` with `roles` and collection `links` | `roles.List` |
| `POST /identity/v3/roles` | `201` with `role` | `roles.Create` |
| `GET /identity/v3/roles/{role_id}` | `200` with `role` | `roles.Get` |
| `PATCH /identity/v3/roles/{role_id}` | `200` with `role` | `roles.Update` |
| `DELETE /identity/v3/roles/{role_id}` | `204` | `roles.Delete` |
| `GET /identity/v3/roles/{prior_role_id}/implies` | `200` with `role_inference` and `links` | none |
| `PUT /identity/v3/roles/{prior_role_id}/implies/{implied_role_id}` | `201` with `role_inference` and `links` | `roles.CreateRoleInferenceRule` |
| `GET /identity/v3/roles/{prior_role_id}/implies/{implied_role_id}` | `200` with `role_inference` and `links` | `roles.GetRoleInferenceRule` |
| `HEAD /identity/v3/roles/{prior_role_id}/implies/{implied_role_id}` | `204` with an empty body | none |
| `DELETE /identity/v3/roles/{prior_role_id}/implies/{implied_role_id}` | `204` | `roles.DeleteRoleInferenceRule` |
| `GET /identity/v3/role_inferences` | `200` with `role_inferences` | `roles.ListRoleInferenceRules` |

The other `GET` routes also accept `HEAD`, which returns the same status and
headers with an empty body.

## Role bodies

A role contains `id`, `name`, `domain_id` (`null` for a global role),
`description` (`null` when not given), `options`, a self link, and any
additional attributes stored with it:

```json
{"role": {
  "id": "0c3f5a8d6b2e4e1f9a7d3c5b8e2f4a6d",
  "name": "observer",
  "domain_id": null,
  "description": null,
  "options": {},
  "links": {"self": "http://127.0.0.1:8080/identity/v3/roles/0c3f5a8d6b2e4e1f9a7d3c5b8e2f4a6d"}
}}
```

## Create a role

`POST /identity/v3/roles` takes a `role` object with a required `name` and
optional `description`, `domain_id`, and `options`. A nonempty `domain_id`
creates a domain-specific role under `identity:create_domain_role`;
otherwise the role is global under `identity:create_role`. Both admit only
administrators. Keystone does not check that the domain exists.

- The body is validated before the policy check, so an invalid body
  returns `400` even without a token. Additional top-level keys are
  rejected; additional keys inside `role` are stored and returned. Keys
  containing `-` or `:` are stored with `_`. A client-supplied `id` and an
  `extra` key are ignored.
- `options` accepts only `immutable`, as `true`, `false`, or `null`; `null`
  leaves the option unset.
- A name already used in the same namespace (global, or the same domain)
  returns `409` with
  `Conflict occurred attempting to store role - Duplicate entry found with name {name}.`,
  followed by ` at domain ID {domain_id}` for a domain-specific role.
  Names compare case-sensitively.

## List roles

Without `domain_id`, the list contains only global roles and uses
`identity:list_roles`, which also admits a domain-scoped `manager`. With
`domain_id`, it contains that domain's roles and uses
`identity:list_domain_roles`, which admits only administrators and system
readers. The `name` and `domain_id` filters match exactly, and repeated
values must all match. `name__contains`, `name__startswith`,
`name__endswith`, and their `i` (case-insensitive) variants filter by
substring; the same comparators apply to `domain_id`. As in Keystone, a
case-sensitive `domain_id` comparator over a global role returns `500`.
An empty or malformed first `name` or `domain_id` value returns `400`, for
example
`Invalid input for field/attribute name. Value: . '' should be non-empty`.

## Read, update, and delete a role

Keystone looks the role up before the policy check, so an unknown role ID
returns `404` with `Could not find role: {role_id}.` to any authenticated
caller. A global role uses `identity:get_role`, `identity:update_role`, and
`identity:delete_role`; a domain-specific role uses the `*_domain_role`
actions. `identity:get_role` also admits a token holding `manager` when the
role is `manager`, `member`, or `reader`; other reads, updates, and deletes
admit only administrators, and reads also system readers.

`PATCH` validates the body first: `role` must be a nonempty object with the
create properties. Then, in order:

- an `id` other than the path ID returns `400` with `Cannot change ID`;
- an immutable role refuses every update except a body whose only key is
  `options` with `immutable` set to `false` or `null`, with `403` and
  ``Unable to update immutable role resource: `{role_id}. Set resource option "immutable" to false first.``;
- a `domain_id` different from the stored one returns `400` with
  ``Update of `domain_id` is not allowed.``;
- a duplicate name returns `409`.

`options.immutable` set to `false` is stored and returned; `null` removes
the option. Other given keys replace stored values.

Deleting an immutable role returns `403` with
``Unable to delete immutable role resource: `{role_id}. Set resource option "immutable" to false first.``.
Deleting a role removes its assignments and every implication to or from
it, and deletes the application credentials of each user holding a direct
project assignment of the role on that project. Tokens lose the role at
once; a token left with no role on its scope stops validating.

## Implied roles

Every implied role route looks up the prior role, and the implied role when
the path names one, before the policy check. An unknown ID returns `404`
with `Could not find role: {role_id}.` to any authenticated caller. Reads
admit administrators and system readers; `PUT` and `DELETE` admit only
administrators. `HEAD` checks both `identity:check_implied_role` and
`identity:get_implied_role`.

```json
{"role_inference": {
  "prior_role": {"id": "<prior_role_id>", "name": "observer",
                 "links": {"self": "http://127.0.0.1:8080/identity/v3/roles/<prior_role_id>"}},
  "implies": {"id": "<reader_role_id>", "name": "reader",
              "links": {"self": "http://127.0.0.1:8080/identity/v3/roles/<reader_role_id>"}}
 },
 "links": {"self": "http://127.0.0.1:8080/identity/v3/roles/<prior_role_id>/implies/<reader_role_id>"}}
```

The list route returns `implies` as an array and links to
`/roles/{prior_role_id}/implies`. `GET /identity/v3/role_inferences`
groups every rule by prior role, without collection links.

`PUT` refuses with `403` and `{implied_role_id} cannot be an implied roles.`
when the implied role is named `admin` (Keystone's default
`[assignment] prohibited_implied_role`), or when a global prior role would
imply a domain-specific role. A domain-specific prior role may imply a
global role or a role of any domain, and Keystone does not reject cycles.
An existing rule returns `409` with
`Conflict occurred attempting to store implied_role - Duplicate entry.`.
Reading or deleting a missing rule returns `404` with
`{prior_role_id} does not imply {implied_role_id}.`.

Implications take effect on the next token validation: a project token
holding the prior role lists the implied role, transitively.

## Policy role matching

Stored role names and name filters retain their exact spelling. Policy
role checks compare the Python lowercase forms of the rule and token role
names, following [oslo.policy RoleCheck](https://github.com/openstack/oslo.policy/blob/6.0.1/oslo_policy/_checks.py).
SandStack pins this conversion to CPython 3.14.10 and Unicode 16 across Go
toolchains, including contextual Greek sigma and multi-character mappings.

For example, a token role named `ADMIN` matches the policy's `admin` role.
`ADMİN` lowercases to `admi\u0307n` and remains distinct from `admin`;
`ſervice` remains distinct from `service`. The assembled SDK check uses
SandStack's case-sensitive role store to exercise these token claims.
Native SQL role-name uniqueness and collation remain backend-specific.

## List limits

`GET /identity/v3/roles` applies `limit` as described in
[List limits](identity-catalog.md#list-limits).

## Not implemented

- Names compare case-sensitively; a MySQL-backed Keystone may compare them
  case-insensitively.
- Role changes send no notifications.

[Keystone role handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/roles.py
[Keystone role inference handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/role_inferences.py
[Keystone role manager]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/assignment/core.py#L1452-L1574
[Keystone role SQL driver]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/assignment/role_backends/sql.py
[Keystone role schemas]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/assignment/schema.py
[Keystone role policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/role.py
[Keystone implied role policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/implied_role.py
