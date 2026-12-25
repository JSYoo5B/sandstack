# Manage domains

Create, read, list, update, and delete Keystone domains with an
[administrator token](identity.md#administrator-tokens). In Gophercloud
v2.15.0, use `openstack/identity/v3/domains`. SandStack stores each domain as
a project acting as a domain, as Keystone does, so a domain and a project
never share an ID.

| Request | Result |
| --- | --- |
| `POST /identity/v3/domains` | `201` with the created domain. |
| `GET /identity/v3/domains` | `200` with the domains, sorted by ID. Accepts `HEAD` too. |
| `GET /identity/v3/domains/{domain_id}` | `200` with the domain. Accepts `HEAD` too. |
| `PATCH /identity/v3/domains/{domain_id}` | `200` with the updated domain. |
| `DELETE /identity/v3/domains/{domain_id}` | `204` after deleting a disabled domain and its contents. |
| `GET /identity/v3/auth/domains` | `200` with the domains the token's user has an effective role on. |

## Policy

The routes follow Keystone's default policy:

- `identity:create_domain`, `identity:update_domain`, and
  `identity:delete_domain` require the `admin` role. A project-scoped
  `admin` token passes.
- `identity:list_domains` admits `admin`, a system-scoped `reader`, or a
  `reader` on a domain-scoped token. A domain-scoped caller sees only its
  own domain.
- `identity:get_domain` admits `admin`, a system-scoped `reader`, a token
  scoped to the domain, or a token whose project belongs to it.
- `identity:get_auth_domains` admits any valid token.

`GET` checks policy before reporting an unknown domain, so it returns `403`
to a caller without the role. `PATCH` and `DELETE` look the domain up first,
as the [Keystone policy enforcer] loads their target, and return `404` to any
authenticated caller.
Request bodies and list query parameters are validated before policy, so a
malformed request returns `400` even without a token. A present but invalid
token returns `401` first. See [Keystone domain routes] and
[Keystone domain policy].

## Create

The body is `{"domain": {...}}` with a required `name` of 1 to 64
characters. Optional fields are `description` (up to 255 characters or
`null`), `enabled`, `tags`, `options` (`immutable`), and
`explicit_domain_id`. Any other field is stored and returned as an extra
attribute, with `:` and `-` in its name replaced by `_`.

Defaults are `enabled: true`, `description: ""`, `tags: []`, and
`options: {}`. The name is trimmed as Python's `str.strip` does. Without `explicit_domain_id` the ID is
32 random hexadecimal digits. An `explicit_domain_id` must be 32 lowercase
hexadecimal digits, or the request returns `400` with
`Domain ID does not conform to required UUID format.`

```json
{"domain": {
  "id": "0f1e2d3c4b5a69788796a5b4c3d2e1f0",
  "name": "tenant",
  "description": "",
  "enabled": true,
  "tags": [],
  "options": {},
  "links": {"self": "http://127.0.0.1:8080/identity/v3/domains/0f1e2d3c4b5a69788796a5b4c3d2e1f0"}
}}
```

A name or ID already used by a domain returns `409`:

```json
{"error":{"code":409,"title":"Conflict","message":"Conflict occurred attempting to store project - it is not permitted to have two projects acting as domains with the same name: tenant."}}
```

Names are compared exactly. A domain named `Federated` in any letter case
returns `500`, because Keystone raises an unhandled assertion for the
reserved federated domain name. See [Keystone domain creation].

## Update

The body is `{"domain": {...}}` with at least one of `description`,
`enabled`, `name`, `options`, `tags`, or an extra attribute. An empty
object returns `400` with
`Invalid input for field/attribute domain. Value: {}. {} should be non-empty`.

`enabled: null` keeps the current value. `tags` replaces the list.
`options` merges by key, and `null` removes an option. Extra attributes
merge into the existing ones. `id`, `domain_id`, `parent_id`, and
`is_domain` are ignored. Renaming to another domain's name returns the
`409` above.

An immutable domain accepts only a body that sets `immutable` to `false`
or `null` (an `enabled: null` alongside is ignored). Anything else returns
`403` with
``Unable to update immutable domain resource: `<id>. Set resource option "immutable" to false first.``

### Disabling a domain

Disabling a domain makes every token of its users, and every token scoped
to its projects, fail validation, and password authentication of its users
returns `401`. A token scoped to the domain itself and held by a user of
another domain stays valid, as Keystone's [token model] does not check the
scoped domain; new authentication with that scope returns `401`. The tokens are not revoked: enabling the domain
again makes the unexpired tokens valid, as in Keystone, which only drops its
token cache on disable. The `default` domain follows the same rules,
including for the bootstrap `admin` user: disabling it stops the
[administrator token control](identity.md#administrator-tokens) until the
domain is enabled again or the sandbox is [reset](reset.md). See
[Keystone domain disable].

## List

`name` and `enabled` filter exactly; repeated parameters must all match.
`enabled` accepts the Keystone boolean strings, and `0`, `f`, `false`, `n`,
`no`, and `off` (any case) select disabled domains. `name__contains`,
`name__startswith`, and `name__endswith` filter by substring, and an `i`
before the comparator (`name__icontains`) ignores case and reads `%` and `_` as
wildcards. The same comparators on `enabled` behave as in the
[user list](identity-users.md#list), and the case-sensitive ones apply in
[request order](identity-projects.md). Other
comparators are ignored. An `enabled` value outside the boolean strings or an empty `name`
returns `400`, for example:

```json
{"error":{"code":400,"title":"Bad Request","message":"Invalid input for field/attribute name. Value: . '' should be non-empty"}}
```

Domains are sorted by ID and paged by `limit` and `marker` exactly like
[`GET /projects`](identity-projects.md), because Keystone lists domains as
projects. The case-sensitive inexact name filters and the restriction of a
domain token run after the page is cut. The `previous` link is `null`.

## Delete

A domain must be disabled first; an enabled domain returns `403` with
`Cannot delete a domain that is enabled, please disable it first.` An
immutable domain returns `403` with
``Unable to delete immutable domain resource: `<id>. Set resource option "immutable" to false first.``

Deleting a domain deletes its projects, users, and groups with their
grants, memberships, system grants, application credentials, and EC2
credentials, and grants on the domain itself. Grants of users from other
domains on its projects are removed with the projects. Domain-specific
roles stay. Projects are deleted one by one, children first, so an immutable
project returns `403` with its ID, keeps the domain, and leaves the projects
already deleted removed. See [Keystone domain deletion].

The ID of a regular project is not a domain: `GET`, `PATCH`, and `DELETE`
return `404` for it.

## Scope and verification

Domain configuration (`/domains/{id}/config`), domain grants, and projects
acting as domains created through `/projects` belong to other guides. This
behavior is derived from Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249`
and has not been checked against a DevStack reference yet. Points to
confirm there: name comparison under MySQL collation, string values for
`enabled` in request bodies, the `500` for `Federated`, and token validation
after a domain is re-enabled.

[Keystone domain routes]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/domains.py
[Keystone domain policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/domain.py
[Keystone domain creation]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/core.py#L85-L111
[Keystone domain disable]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/core.py#L459-L480
[Keystone domain deletion]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/core.py#L899-L989
[Keystone policy enforcer]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/rbac_enforcer/enforcer.py#L182-L247
[token model]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/models/token_model.py
