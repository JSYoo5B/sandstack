# Application credentials in the Identity sandbox

[Identity sandbox](identity.md)

Use application credentials to test a job that authenticates without a
fixture user's password. The job creates a credential with its
password-authenticated token, authenticates with the credential ID or name
and secret, and the credential can later be revoked. Credentials belong to
the fixture user who created them and live in memory for that server
instance. Each [additional fixture](identity.md#additional-identities) user
manages only their own credentials. A token from a credential follows the
scope recorded on that credential.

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
and `unrestricted`. Keystone ignores `id` and `project_id` in the body, and
so does SandStack. `name` is required and has 1 to 255 characters, at least
one of which is not whitespace. Each role names exactly one of `id` or
`name`. Unknown fields return `400`. See the [Keystone create schema].

Success returns `201` with `id`, `name`, `description`, `expires_at`,
`project_id`, `roles`, `unrestricted`, `links`, `user_id`, `system`, and
`secret`. `links.self` is `/identity/v3/application_credentials/{id}`, as
Keystone renders it. Each role has `id`, `name`, `domain_id` and
`description` set to `null`, and `options` with `immutable: true`, as for
bootstrap roles. The ID is a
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
with `Role {name} is not defined`. `expires_at` is an ISO 8601 time in UTC, with or without a trailing
`Z`, such as `2026-12-31T00:00:00.000000`. A time that cannot be parsed or
that has already passed returns `400`, the latter with Keystone's
`The 'expires_at' must not be before now.` message. Responses write it in UTC with
microseconds and no zone, or `null` when the credential does not expire.
`description` and `unrestricted` are `null` when they are omitted. A name
the user already uses returns `409` with `Conflict occurred attempting to
store application_credential - Duplicate entry found with name {name}.` See the [Keystone role selection] and
[Keystone expiration parsing].

SandStack returns `400` for non-empty `access_rules` and for a non-null
`system`, because it does not enforce access rules or system scope.
Keystone's per-user credential limit is unset by default, and SandStack
applies none.

## List, read, and delete credentials

Use `applicationcredentials.List`, `applicationcredentials.Get`, and
`applicationcredentials.Delete`. `GET` and `HEAD` on the collection return
`200` with `application_credentials` in creation order and `links` with
`self`, which repeats the request path and query, and `previous` and
`next` set to `null`. `ListOpts.Name` filters by
exact name. A user ID other than the token's user returns `403`. See the
[Keystone list handler].

`GET` and `HEAD` on a credential return `200` with the create fields
except `secret`. `system` is `null`. A `403` for another user names the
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
unknown name return `401`. An unknown or deleted credential ID returns
`404`, because Keystone resolves the ID while it determines the token scope
and does not convert the missing-credential error. A name without a user
returns `400`. When the request has an ID, Keystone binds the token to the
credential's owner and ignores any `user` object. See the [Keystone
credential check], the [Keystone scope lookup], and the [Keystone
deleted-user test]. SandStack has not compared the `404` with a reference
deployment.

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
`401` from every SandStack service. See the [Keystone token model].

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
expiration cap.
Encoded-path SDK tests exercise creation, listing, reading, authentication,
and deletion, including token revocation. Raw HTTP checks cover GET/HEAD,
single decoding, canonical response fields, hidden secrets, literal name
filters, restricted tokens, stored-owner authorization, and decoded
missing-credential diagnostics. The affected path contracts were checked
at Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249`, the latest
upstream commit at verification. Unchanged scenarios retain their source
pins. These checks run against SandStack; no reference OpenStack deployment
was run for this scenario.

[Application credentials reference]: https://docs.openstack.org/api-ref/identity/v3/#application-credentials
[Keystone create handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L769-L821
[Keystone create schema]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/application_credential/schema.py#L289-L335
[Keystone secret generation]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/users.py#L683-L690
[Keystone secret storage]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/application_credential/backends/sql.py#L150-L153
[Keystone role selection]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/users.py#L692-L739
[Keystone expiration parsing]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/utils.py#L361-L370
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
