# Read the authenticated user

Authenticate with the [Identity fixture](identity.md), then read the user ID
from the issued token. In Gophercloud v2.15.0, use `users.Get` from
`openstack/identity/v3/users` with that ID.

| Request | Result |
| --- | --- |
| `GET /identity/v3/users/{user_id}` | `200` with the token owner's user. |
| `HEAD /identity/v3/users/{user_id}` | The same status and headers, with an empty body. |

The user ID path segment is decoded once. Escaping an unreserved
character in your ID selects the same user; a double-escaped ID remains
subject to the owner policy and returns `403`. Responses retain the
canonical user ID and self link.

Each fixture can read its own user with either a password token or an
application credential token, including a restricted credential. Another
fixture's user ID and an unknown user ID return `403` with this error.

```json
{"error":{"code":403,"title":"Forbidden","message":"You are not authorized to perform the requested action: identity:get_user."}}
```

The owner policy uses the token's user ID. A missing target user remains
subject to that policy before the handler performs its lookup. See
[Keystone user lookup], [Keystone user policy target], and
[Keystone user policy].

An authorized response contains these fixture values.

```json
{"user":{
  "id":"<user_id>",
  "name":"<fixture_username>",
  "domain_id":"default",
  "enabled":true,
  "options":{},
  "password_expires_at":null,
  "links":{"self":"http://127.0.0.1:8080/identity/v3/users/<user_id>"}
}}
```

The password has no expiry in the fixture. The response excludes the
password and authentication secrets. A fixture has no configured default
project attribute, so `default_project_id` is omitted. Query parameters are
ignored, and the self link identifies the resource without the query. The
configured public origin is used when present. See [Keystone user
serialization], [Keystone user model], and [Keystone member links].

Missing, expired, invalidated, or revoked tokens receive `401` with the
standard Identity error and `WWW-Authenticate` header. Deleting an
application credential invalidates its tokens for this read too. The
[application credential guide](identity-application-credentials.md) describes
credential creation and deletion.

## Scope and verification

This flow reads configured fixture users. User listing, creation, updates,
deletion, and password changes are outside its scope. Fixture configuration
follows [ADR 0010](../decisions/0010-interim-fixture-projects.md).

The behavior follows Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249`, verified as the latest upstream
commit when encoded user paths were verified. Run `go test ./...` for the assembled
Gophercloud and raw HTTP checks. They cover both fixtures, application
credential authentication, the response fields, ignored query parameters,
HEAD, and access errors. Application checks also cover token expiry and
revocation. Encoded-path SDK checks compare both fixture users with their
canonical reads. Raw GET/HEAD checks cover one decoding pass, policy
errors, ignored queries, and canonical response links with scoped,
unscoped, and restricted application credential tokens. No reference
OpenStack deployment was observed.

[Keystone user lookup]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L234-L247
[Keystone user policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/user.py#L78-L88
[Keystone user serialization]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/backends/base.py#L23-L45
[Keystone user model]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/backends/sql_model.py#L261-L268
[Keystone member links]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L764-L785

[Keystone user policy target]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L152-L168
