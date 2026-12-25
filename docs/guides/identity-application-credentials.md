# Application credentials in the Identity sandbox

[Identity sandbox](identity.md)

Use application credentials to test a job that authenticates without a
fixture user's password. The job creates a credential with its
password-authenticated token, authenticates with the credential ID or name
and secret, and the credential can later be revoked. Credentials belong to
the fixture user who created them and live in memory for that server
instance. Each [additional fixture](identity.md#additional-identities) user
manages only their own credentials; administrators and system readers can
list and read any user's credentials, and administrators can delete them. A
token from a credential follows the scope recorded on that credential.

The collection and credential URLs decode user and credential ID path
segments once. JSON names and secrets, and list name filters, remain
literal. Responses use stored IDs and canonical self links. Existing
credentials still authorize against their stored owner, including when
the path contains a different user ID. See the [Keystone stored owner
lookup] and [Keystone application credential policies].

## Create a credential

Use `applicationcredentials.Create` in Gophercloud v2.15.0. It sends
`POST /identity/v3/users/{user_id}/application_credentials` with an
`application_credential` object. Use the user ID from the token. Another
user ID returns `403`. See the [Application credentials reference] and the
[Keystone create handler].

The body accepts `name`, `description`, `secret`, `expires_at`, `roles`,
`unrestricted`, and `access_rules`. Keystone ignores `id` and `project_id` in the body, and
so does SandStack. `name` is required and has 1 to 255 characters, at least
one of which is not whitespace. Each role names exactly one of `id` or
`name`. Unknown fields return `400`. See the [Keystone create schema].

Success returns `201` with `id`, `name`, `description`, `expires_at`,
`project_id`, `roles`, `unrestricted`, `links`, `user_id`, `system`, and
`secret`. `links.self` is `/identity/v3/application_credentials/{id}`, as
Keystone renders it. Each role has `id`, `name`, `domain_id`,
`description`, `options`, and any extra attributes of the role. Keystone
[resolves the roles] on every create, read, and list, so a renamed role shows
its current name. Deleting a role removes the credentials of users who hold
it directly on a project. A credential that relied on a group grant stays,
and reading it, listing the user's credentials, or authenticating with it then
returns `404` with `Could not find role: {role_id}.`. A token from the
credential names its roles by their current names too. The ID is a
32-digit hexadecimal UUID. The secret appears only in this response, and
SandStack stores a salted PBKDF2-SHA512 hash of it. Without a secret, the
generated secret is 64 random bytes in unpadded URL-safe base64, which is
86 characters. SandStack draws the ID, secret, and salt from an injected
random source. See the [Keystone secret generation] and [Keystone secret
storage].

The credential takes its project from the token scope. Without `roles` it
receives the token's roles. Project-scoped fixture tokens have the `member`
role and the `reader` role it implies. Requested roles also gain the roles
they imply, so `member` records `member` and `reader`, and `reader` records
only `reader`. An [unscoped creator](identity-unscoped.md) records
`project_id: null` and an empty roles array. A role that is not in the
token returns `400` with `Invalid application credential: Cannot create an
application credential with unassigned role`. This includes the bootstrap
roles `admin`, `manager`, and `service`, which exist but are not assigned to
fixture users, and any role ID. A role name that no role has returns `404`
with `Role {name} is not defined`, and one that several roles share returns
`400` with the role ambiguity message. Selecting one role twice returns the
same `409` as a name the user already uses. `expires_at` is an ISO 8601 time in UTC, with or without a trailing
`Z`, such as `2026-12-31T00:00:00.000000`, `2026-12-31T00:00`, or
`20261231T000000Z`. A date without a time and a time with an offset such as
`+09:00` cannot be parsed. A time that cannot be parsed or
that has already passed returns `400`, the latter with Keystone's
`The 'expires_at' must not be before now.` message. Responses write it in UTC with
microseconds and no zone, or `null` when the credential does not expire.
`description` and `unrestricted` are `null` when they are omitted. A name
the user already uses returns `409` with `Conflict occurred attempting to
store application_credential - Duplicate entry found with name {name}.` See the [Keystone role selection] and
[Keystone expiration parsing].

The body is checked against [Keystone create schema] before the policy, and a
violation returns its schema message, such as `'name' is a required property`.
`id` and `project_id` are accepted and replaced by a generated ID and the
token's project.

A string in `system` is [stored and returned][system field] but changes nothing
else: the credential still authenticates to its project. Keystone's per-user
credential limit is unset by default, and SandStack applies none. A token
from a trust receives `403` with `You are not authorized to perform the
requested action.`, as Keystone refuses delegated tokens other than
application credentials here. `access_rules` is described in
[Access rules](#access-rules).

## List, read, and delete credentials

Use `applicationcredentials.List`, `applicationcredentials.Get`, and
`applicationcredentials.Delete`. `GET` and `HEAD` on the collection return
`200` with `application_credentials` in creation order and `links` with
`self`, which repeats the request path and query, `previous`, and `next`. `ListOpts.Name` filters by
exact name, and `name__contains`, `name__startswith`, `name__endswith`, and
their `__i` forms also filter. Keystone's [application credential driver]
limits the matching rows of all users before it filters by user, which
SQLAlchemy refuses, so a `limit` below that count returns `500` and a larger
one returns the whole list. With one of the case-sensitive forms, whose names
have no `__i`, Keystone limits the list after filtering, and the list is cut like
the access rule list. `limit` cuts the access rule list as Keystone's
[collection limit] does: a cut response has `truncated: true` and a `next`
link with the last ID as `marker`, and a value that is not a non-negative
integer returns `500`. The marker itself does not change the result. A user ID other than the token's user returns `403` unless the
caller is an administrator or a system reader. See the
[Keystone list handler].

`GET` and `HEAD` on a credential return `200` with the create fields
except `secret`. `system` is `null` unless creation set it. A `403` for another user names the
policy action, such as `You are not authorized to perform the requested
action: identity:list_application_credentials.` `DELETE`
returns `204`. As in Keystone, the owner check uses the stored
credential's user, so a user ID in the path is checked only when the
credential does not exist. A missing credential returns `404` for the
token's user and `403` for another user ID. See the [Keystone read and
delete handler], [Keystone stored owner lookup], and
[Keystone missing credential error].

## Authenticate with a credential

Set `ApplicationCredentialID` and `ApplicationCredentialSecret` in
`gophercloud.AuthOptions`, or set `ApplicationCredentialName` and the secret
with `UserID` or with `Username` and a domain. Do not set a scope.
`openstack.AuthenticatedClient` and `tokens.Create` send
`methods: ["application_credential"]`. See [Gophercloud's application
credential request] and the [Keystone authentication request].

Success returns `201` and `X-Subject-Token`. A project-scoped token has
`methods: ["application_credential"]`, the credential's project, its
roles, the catalog unless `nocatalog` is set, and an
`application_credential` object with `id`, `name`, and `restricted`. The
token expires after one hour or at the credential's expiration, whichever
comes first. See the [Keystone token rendering] and the [Keystone token
expiration cap].

A credential created by an unscoped caller authenticates unscoped, with the
credential object in the token body and no project, roles, or catalog. Own
credential reads and lists follow the same ownership rules. Creation and
deletion also apply the restriction flag as described below. See
[Unscoped Identity operations](identity-unscoped.md#identity-operations).

A wrong or missing secret, an expired credential, a requested scope, and an
unknown credential name return `401`. An unknown user name beside a credential
name returns `404` with `Could not find user: {name}.`, because the
[credential name lookup] does not convert that error, while an unknown user ID
or domain returns `401`. An unknown or deleted credential ID returns
`404`, because Keystone resolves the ID while it determines the token scope
and does not convert the missing-credential error. A credential whose project
or its domain is disabled also returns `404` with the reason. A name without a user
returns `400`, and so does a name whose `user` has both an ID and a name but no
`domain`, because the [plugin's user lookup] prefers the name. With a `domain`,
the ID selects the project and the named user's credential is authenticated: an
unknown user name returns `401`, and a user without a credential of that name
returns `500`. When the request has an ID, Keystone binds the token to the
credential's owner and ignores any `user` object. See the [Keystone
credential check], the [Keystone scope lookup], and the [Keystone
deleted-user test]. SandStack has not compared the `404` with a reference
deployment.

## Access rules

`access_rules` limits which service APIs a credential's token may call.
Each rule has an optional `id`, a `service` type such as `compute`, a
`path` that starts with `/`, and a `method` of `GET`, `HEAD`, `POST`,
`PUT`, `PATCH`, or `DELETE`. A rule naming an existing rule of the same
user by `id` reuses it, and a rule with the same service, path, and method
as an existing rule of the user reuses that rule; otherwise a new rule is
stored, with the given `id` or a generated one. An `id` that belongs to
another user returns `404` with `Could not find Access Rule: {id}.`. A rule
that omits `service`, `path`, or `method` and names no existing rule returns
`500` and stores nothing, because the schema does not require these members
and Keystone [reads them unconditionally]. The
credential lists its rules in `access_rules` as `id`, `service`, `path`,
and `method`, and omits the field when it has none. Gophercloud v2.15.0
sends rules with `CreateOpts.AccessRules`. See the [Keystone access rule
storage].

| Request | Success | Gophercloud v2.15.0 |
| --- | --- | --- |
| `GET /identity/v3/users/{user_id}/access_rules` | `200` with `access_rules` and collection `links` | `applicationcredentials.ListAccessRules` |
| `GET /identity/v3/users/{user_id}/access_rules/{access_rule_id}` | `200` with `access_rule` | `applicationcredentials.GetAccessRule` |
| `DELETE /identity/v3/users/{user_id}/access_rules/{access_rule_id}` | `204` | `applicationcredentials.DeleteAccessRule` |

`GET` routes also accept `HEAD`. Lists filter by exact `service`, `path`,
and `method`, each of which also takes `__contains`, `__startswith`,
`__endswith`, and their `__i` forms. Each rule has a self link to
`/identity/v3/access_rules/{id}`, as Keystone builds it. The owner and
system readers may list and read a user's rules, and the owner and system
administrators may delete them; project administrators may not, as in
Keystone's `access_rule` policies. A rule of another user returns `404`.
Deleting a rule that a credential still uses returns `403` with `May not
delete access rule in use`. Deleting the user deletes its credentials and
rules. Disabling the user keeps them: authentication with them returns `401`
until the user is enabled again, as Keystone's [application credential
manager] receives no user-disabled notification.

A token from a credential with rules carries them in
`token.application_credential.access_rules`, and every service
[enforces them](#enforcement-by-the-services). As in Keystone, `GET` and `HEAD` on
`/identity/v3/auth/tokens` for such a subject token return `404` with
`Failed to validate token` unless the request sends
`OpenStack-Identity-Access-Rules` with version `1.0` or later. `DELETE`
returns that `404` with or without the header; see
[Revoke one token](identity-tokens.md#revoke-one-token). See the
[Keystone access rule validation].

### Enforcement by the services

Each service checks a request before routing it, as keystonemiddleware's
[auth_token] does. A token from a credential with rules may call only the
requests that one of its rules matches:

- `service` is the catalog type: `identity`, `compute`, `network`,
  `image`, or `block-storage`. The token's catalog must contain the type.
- `method` must equal the request method, so `GET` does not allow `HEAD`.
- `path` is matched against the whole URL path without the query, such as
  `/compute/v2.1/{project_id}/servers` or `/network/v2.0/ports.json`,
  percent-encoded as WebOb's `Request.path` is. Because SandStack serves
  each service under a prefix, a rule must include it. `*` and `{tag}`
  match one or more characters of one segment, `**` matches anything
  including `/` or nothing, and every other character is literal. Matching
  stops after a fixed amount of work and then refuses.

A refused request returns `401` with `WWW-Authenticate: Keystone
uri="{identity URL}"`. Identity, Compute, Networking, and Block Storage
answer `{"error": {"code": 401, "title": "Unauthorized", "message": "The
request you have made requires authentication."}}`. Image answers with
Glance's own `401`, because Glance [delays the decision]. Version documents
at `/compute`, `/network`, `/image`, and `/volume` need no token. `GET
/identity/v3/auth/tokens` is always allowed by the rules.

Compute, Networking, and Block Storage give the same `401` to a request
without a token or with an invalid one, whatever the route. Compute also
serves its [version roots] `/compute/v2.1` and `/compute/v2` without a token.
A repeated `X-Auth-Token`, `X-Storage-Token`, or `X-Service-Token` header is
read as one comma-joined value, which names no token. Without `X-Auth-Token`,
`X-Storage-Token` [supplies the user token].

[supplies the user token]: https://github.com/openstack/keystonemiddleware/blob/284b2e41f076bba1c776de4cc86d79d223bca824/keystonemiddleware/auth_token/_request.py#L134-L139

[version roots]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/etc/nova/api-paste.ini

Compute, Networking, Image, and Block Storage allow any request of the
catalog's services when `X-Service-Token` holds a live token with the
`service` role, which marks a call one service makes on the user's behalf.
Identity has [no such exception][Keystone auth context]. Compute,
Networking, and Block Storage also return the `401` above for any request
whose `X-Service-Token` is invalid or lacks the role; Identity and Image
ignore such a token. See
[expired user tokens](identity-tokens.md#expired-user-tokens-with-a-service-token)
for what a service token changes after the user token expires.

## Restricted credentials and revocation

A credential is restricted unless it was created with `unrestricted: true`.
A token issued from a restricted credential cannot create or delete
application credentials and receives `403`. It can still list and read
them. A token from an unrestricted credential can create one, which takes
the token's project and roles. See the [Keystone restriction check] and
the [Keystone recursion test].

Deleting a credential also invalidates the tokens issued from it. Keystone
resolves the credential each time it validates such a token, so the
tokens fail once the credential is gone. Requests with those tokens receive
`401` from every SandStack service. Validating such a token as the subject
of `/identity/v3/auth/tokens` returns `404` with `Could not find
Application Credential: {id}.` See the [Keystone token model].

Removing a role from the user keeps the credential. Keystone [reads the user's
roles again][credential roles] whenever it validates a token, so a token of the
credential, including one issued before the removal, carries only the
credential's roles that the user still has on the project. When none is left,
the token is refused with `401`, inspecting it returns `404` with `Could not
find token: {id}.`, and authentication with the credential returns `401`.
Assigning a role again makes an unexpired token valid again, unless a
[revocation event](identity-revocation-events.md#which-operations-record-events)
such as leaving a group also covers it.

Deleting a role [deletes every credential][role deletion] that a user holding
the role directly on a project has for that project, whichever roles the
credential lists.

`POST /_sandstack/identity/invalidate-tokens` and the single-token control
remove tokens but keep the credentials, so a client with `AllowReauth`
obtains a new token with the same credential. [Reset](reset.md) removes all
application credentials.

## Verification

Run `go test ./...` to create, list, read, and delete credentials through
Gophercloud and to authenticate with the credential ID and with its name.
The Gophercloud test also checks restricted and unrestricted tokens,
revocation after deletion, reauthentication after token invalidation, and
reset. Raw HTTP tests check the field sets, the status codes, request
validation, and the token body against the pinned Keystone source.
Application tests use a fixed clock and random stream to check the
generated ID, secret, and salt, the expiration boundary, and the token
expiration cap. Access rule tests cover reuse by ID and by attributes,
another user's rule ID, filters, policy, rules in use, user disabling,
trust-token refusal, and the access-rules header; a Gophercloud test
creates a credential with a rule and lists, reads, and deletes the rule.
The `identity-access-rules` scenario in the

[credential name lookup]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/core.py#L247-L270
[conformance harness](../contributing/conformance.md) creates a run-named
domain and has run only with SandStack on both sides.
Encoded-path SDK tests exercise creation, listing, reading, authentication,
and deletion, including token revocation. Raw HTTP checks cover GET/HEAD,
single decoding, canonical response fields, hidden secrets, literal name
filters, restricted tokens, stored-owner authorization, and decoded
missing-credential diagnostics. The affected path contracts were checked
at Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249`, the latest
upstream commit at verification. Unchanged scenarios retain their source
pins. These checks run against SandStack; no reference OpenStack deployment
was run for this scenario.

[system field]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/application_credential/backends/sql.py#L27-L46
[credential roles]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/models/token_model.py#L430-L446
[role deletion]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/assignment/core.py#L97-L112
[resolves the roles]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/application_credential/core.py#L104-L123
[reads them unconditionally]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/application_credential/backends/sql.py#L169-L189
[Application credentials reference]: https://docs.openstack.org/api-ref/identity/v3/#application-credentials
[Keystone create handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L769-L821
[collection limit]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L972-L1004
[Keystone create schema]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/application_credential/schema.py#L289-L335
[Keystone secret generation]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/users.py#L683-L690
[Keystone secret storage]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/application_credential/backends/sql.py#L150-L153
[Keystone role selection]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/users.py#L692-L739
[Keystone expiration parsing]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/utils.py#L361-L370
[Keystone read and delete handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L834-L867
[Gophercloud's application credential request]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/auth_options.go#L219-L281
[Keystone authentication request]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/api-ref/source/v3/application-credentials.inc#L105-L177
[Keystone token rendering]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/render_token.py#L122-L136
[Keystone token expiration cap]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/token/provider.py#L335-L357
[Keystone credential check]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/application_credential/backends/sql.py#L132-L148
[Keystone scope lookup]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/auth/core.py#L232-L288
[Keystone deleted-user test]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/tests/unit/test_v3_auth.py#L6621-L6630
[Keystone restriction check]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L87-L95
[Keystone recursion test]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/tests/unit/test_v3_application_credential.py#L214-L316
[Keystone token model]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/models/token_model.py#L191-L201
[Keystone stored owner lookup]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L182-L214
[Keystone application credential policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/application_credential.py#L47-L86
[Keystone list handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L747-L761
[Keystone missing credential error]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/exception.py#L611-L614
[Keystone access rule storage]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/application_credential/backends/sql.py#L156-L227
[Keystone access rule validation]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/token/provider.py#L256-L274
[application credential manager]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/application_credential/core.py
[auth_token]: https://github.com/openstack/keystonemiddleware/blob/eb759f0972cd82615e28f65370a339b364096461/keystonemiddleware/auth_token/__init__.py
[delays the decision]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/etc/glance-api-paste.ini
[Keystone auth context]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/request_processing/middleware/auth_context.py
[application credential driver]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/application_credential/backends/sql.py#L242-L250
[plugin's user lookup]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/plugins/core.py#L150-L177
