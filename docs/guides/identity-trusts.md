# Trusts in the Identity sandbox

[Identity sandbox](identity.md)

Use trusts to test a client that delegates a user's project roles to another
user and authenticates with trust-scoped tokens, such as a service that acts
for its users through Keystone `OS-TRUST`. Trusts live in memory for that
server instance.

Behavior follows Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249` under
the default policy. See the [Keystone trust handlers], the
[Keystone trust manager], the [Keystone trust schema], the
[Keystone trust policies], and the [Keystone token trust handling].

## Routes

| Request | Success | Gophercloud v2.15.0 |
| --- | --- | --- |
| `POST /identity/v3/OS-TRUST/trusts` | `201` with `trust` | `trusts.Create` |
| `GET /identity/v3/OS-TRUST/trusts` | `200` with `trusts` and collection `links` | `trusts.List` |
| `GET /identity/v3/OS-TRUST/trusts/{trust_id}` | `200` with `trust` | `trusts.Get` |
| `DELETE /identity/v3/OS-TRUST/trusts/{trust_id}` | `204` | `trusts.Delete` |
| `GET /identity/v3/OS-TRUST/trusts/{trust_id}/roles` | `200` with `roles` and collection `links` | `trusts.ListRoles` |
| `GET /identity/v3/OS-TRUST/trusts/{trust_id}/roles/{role_id}` | `200` with `role` | `trusts.GetRole` |
| `POST /identity/v3/auth/tokens` with `{"scope": {"OS-TRUST:trust": {"id": "{trust_id}"}}}` | `201` with a trust-scoped token | `tokens.Create` with `Scope.TrustID` |

Every `GET` route also accepts `HEAD`, which returns the same status and
headers without a body.

## Create a trust

The trustor creates the trust with a token of its own:

```json
{"trust": {
  "trustor_user_id": "{trustor_id}",
  "trustee_user_id": "{trustee_id}",
  "project_id": "{project_id}",
  "impersonation": false,
  "roles": [{"name": "member"}],
  "expires_at": "2030-01-01T00:00:00.000000Z",
  "remaining_uses": 3
}}
```

`trustor_user_id`, `trustee_user_id`, and `impersonation` are required.
Roles are selected by `id` or `name`, one key per entry, and the trustor
must hold each of them on the project, directly, through a group, or through
an implied role. The response body:

```json
{"trust": {
  "id": "1ff900ad0f5b4dc4a3b6c3d2f0e6f9a1",
  "trustor_user_id": "{trustor_id}",
  "trustee_user_id": "{trustee_id}",
  "project_id": "{project_id}",
  "impersonation": false,
  "expires_at": "2030-01-01T00:00:00.000000Z",
  "remaining_uses": 3,
  "deleted_at": null,
  "redelegated_trust_id": null,
  "redelegation_count": 0,
  "roles": [{"id": "...", "name": "member", "domain_id": null, "description": null,
             "options": {"immutable": true},
             "links": {"self": "http://127.0.0.1:8080/identity/v3/roles/..."}}],
  "roles_links": {"self": "http://127.0.0.1:8080/identity/v3/1ff900ad0f5b4dc4a3b6c3d2f0e6f9a1/roles",
                  "previous": null, "next": null},
  "links": {"self": "http://127.0.0.1:8080/identity/v3/OS-TRUST/trusts/1ff900ad0f5b4dc4a3b6c3d2f0e6f9a1"}
}}
```

`roles_links` omits `OS-TRUST/trusts`, as Keystone builds it. Unknown
members of `trust` are stored and returned. A list returns the same objects
without `roles` and `roles_links`. An `expires_at` without a time zone is
read as UTC. Keystone [appends `Z` before parsing], so `2030-01-01T00:00` and
`20300101T000000Z` are accepted, while a date without a time or a time with
an offset such as `+09:00` returns `400` with `Timestamp not in expected
format.`.

| Request | Response |
| --- | --- |
| Schema violation | `400` with Keystone's validation message, such as `0 is less than the minimum of 1` for `remaining_uses`. |
| A project with no roles | `403` with `You are not authorized to perform the requested action: At least one role should be specified.` |
| `trustor_user_id` other than the caller | `403` with `You are not authorized to perform the requested action: identity:create_trust.` |
| An unknown trustee | `404` with `Could not find user: {user_id}.` |
| An unknown project | `404` with `Could not find project: {project_id}.` |
| A role name that does not exist | `404` with `Role {name} is not defined` |
| A role name carried by both a global and a domain role, or by several domain roles | `400` with `There are multiple role entities named '{name}'. Please use ID instead of names to resolve the ambiguity.` |
| One role listed twice | `409` with `Duplicate entry found with ID {trust_id}`. |
| A role the trustor does not hold | `404` with `Could not find role: {role_id}.` |
| An `expires_at` in the past | `400` with `The 'expires_at' must not be before now.` and Keystone's validation suffix. |
| The same trustor, trustee, project, impersonation, and `expires_at` as a live trust | `409` with `Duplicate entry found with ID {trust_id}`, only when the project and `expires_at` are both set. |
| A token from an application credential | `403` with `You are not authorized to perform the requested action: Delegated tokens cannot manage trusts..` |

The catalog of a trust-scoped token replaces `$(user_id)s` in endpoint URLs
with the [trustor's ID](https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/render_token.py#L97-L103),
with or without impersonation.

## Redelegation

`allow_redelegation: true` lets the trustee create a trust from a
trust-scoped token, with `redelegation_count` defaulting to `3`, the
maximum. The requested roles are checked against the roles of the
`trustor_user_id` in the request, unless the request names a parent in
`redelegated_trust_id`; then they are checked against the original
trustor's roles on the original project, as Keystone does. Without an
impersonating parent, a trustee that holds no role itself therefore sends
`redelegated_trust_id`. A redelegated trust records its parent in
`redelegated_trust_id` and has a `redelegation_count` one lower. It may not add roles, add
impersonation, set `remaining_uses`, or outlive its parent, and it inherits
the parent's `expires_at` when it sets none. Each of these refusals returns
`403` with `You are not authorized to perform the requested action.`.
Setting `remaining_uses` together with `allow_redelegation` returns `400`
with `remaining_uses must not be set if redelegation is allowed`. Deleting a
trust deletes the trusts redelegated from it.

An explicit `"redelegation_count": null` with `allow_redelegation: true` is
[stored as null](https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/trust/core.py#L152-L212)
and returned as `null`. Redelegating from such a trust returns `500`, as
Keystone does.

## Reads, lists, and policy

Reads look up the trust before the policy check, so an unknown, expired, or
used-up trust returns `404` with `Could not find trust: {trust_id}.` to every
caller. The trustor and trustee read the trust and its roles, and the
trustor deletes it. A token with the `admin` role, on any scope, reads and
deletes every trust, and system readers read every trust, as Keystone's
`admin_required` rule allows. Other callers receive `403` with
the policy action, such as `identity:get_trust`. A role the trust does not
carry returns `404` with `Could not find role: {role_id}.`.

`GET /identity/v3/OS-TRUST/trusts?trustor_user_id={id}` and
`?trustee_user_id={id}` list a user's trusts for that user, an
administrator, or a system reader. Without a query only administrators may list every trust. As in
Keystone, a query that names neither filter lists no trusts.

## Trust-scoped tokens

The trustee authenticates with a password or token and the
`OS-TRUST:trust` scope. The token has the trust's project and roles, and
`OS-TRUST:trust`:

```json
"OS-TRUST:trust": {
  "id": "{trust_id}",
  "trustor_user": {"id": "{trustor_id}"},
  "trustee_user": {"id": "{trustee_id}"},
  "impersonation": false
}
```

The token's user is the trustee, or the trustor when `impersonation` is
true. Its `expires_at` is no later than the trust's. Each token issued from
a trust with `remaining_uses` uses one; the trust then disappears from reads
and further scoping returns `401`. Tokens already issued from it stay valid
until they expire.

A token stops working when the trust is deleted or expires, the trustor
loses a delegated role or is disabled or deleted, or the trustor's or
trustee's domain is disabled. Inspecting it returns `404`, or `403` when the
trustor lost a delegated role or is disabled. Deleting a project deletes
its trusts, and deleting a user deletes the trusts in which the user is
trustor or trustee.

| Request | Response |
| --- | --- |
| An unknown, expired, or used-up trust | `401` with `The request you have made requires authentication.` |
| A user other than the trustee | `403` with `You are not authorized to perform the requested action.` |
| Token authentication proved by a trust-scoped token | `403` with `You are not authorized to perform the requested action: Using trust-scoped token to create another token. Create a new trust-scoped token instead.` |
| A trust without a project | `404` with `Could not find project: None.` |

An application credential cannot request a trust scope and cannot create
trusts.

## Verification

Run `go test ./...` for the application, raw HTTP, and Gophercloud checks.
Application tests use an injected clock and cover role delegation through
implied roles, impersonation, the trustee check, `remaining_uses`, expiry,
revoked trustor roles, trust-scoped proof refusal, redelegation chains and
cascading deletes, create refusals, read and list policy, user deletion,
and application credential refusal. Raw HTTP tests check the trust and
token bodies and the error messages above. A Gophercloud test creates,
reads, lists, and deletes a trust, reads its roles, and issues a
trust-scoped token.

The `identity-trusts` scenario in the
[conformance harness](../contributing/conformance.md) creates a run-named
domain with a trustor, a trustee, and a project, delegates a role, issues
a trust-scoped token, and removes them at the end. It has run only with
SandStack on both sides. These checks follow the Keystone source; no
reference OpenStack deployment was run for trusts.

[appends `Z` before parsing]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/utils.py#L361-L370
[Keystone trust handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/trusts.py
[Keystone trust manager]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/trust/core.py
[Keystone trust schema]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/trust/schema.py
[Keystone trust policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/trust.py
[Keystone token trust handling]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/models/token_model.py
