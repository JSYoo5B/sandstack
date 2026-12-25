# Inspect, validate, and revoke Identity tokens

Authenticate with the [Identity fixture](identity.md). Use one live token as
`X-Auth-Token` and the token to inspect as `X-Subject-Token`.

| Request | Gophercloud v2.15.0 | Result |
| --- | --- | --- |
| `GET /identity/v3/auth/tokens` | `tokens.Get` | `200` with the subject token's original metadata. |
| `HEAD /identity/v3/auth/tokens` | `tokens.Validate` | `200` with an empty body when validation succeeds. |
| `DELETE /identity/v3/auth/tokens` | `tokens.Revoke` | `204` with an empty body after revoking the subject. |

The caller can inspect any token belonging to the same fixture user.
Password and application credential tokens can inspect one another,
including restricted application credentials. Another user's live subject
token returns `403`. These checks follow [Keystone token policies] and the
[token ownership rule].

```go
result := tokens.Get(ctx, client, subjectTokenID)
subject, err := result.Extract()
valid, validationErr := tokens.Validate(ctx, client, subjectTokenID)
```

GET returns the same token fields as issuance, including the original
`audit_ids`, `issued_at`, `expires_at`, and user. Project-scoped responses also
include project, roles, and `is_domain: false`. Unscoped responses omit these
scope fields and the catalog. Application credential tokens also retain their
credential ID, name, and restricted flag. Each successful response echoes
the subject ID in `X-Subject-Token`. A project-scoped GET includes its project's
catalog by default, as `[]` when it has no services. The presence of `nocatalog`, including
`nocatalog=false`, omits it. See the [Keystone token handler] and
[Keystone token renderer].

A repeated `X-Subject-Token` header is read as one comma-joined value, because
Flask reads a single [WSGI environ value][repeated header]. It names no token, so
the request returns `404` with `Could not recognize Fernet token`.

[repeated header]: https://github.com/pallets/werkzeug/blob/6604c3b8784ecc7cf5ac0b7412d916989b4c7d45/src/werkzeug/serving.py

Tokens issued through [token proof authentication](identity-token-auth.md)
also report the original audit chain and inherited expiry.

## Expired subjects

A token expires exactly at its reported `expires_at`, which Keystone
[truncates to the second][Keystone default expiry].

By default, the subject must be live. Send `allow_expired=true` to inspect an
expired subject strictly before `expires_at + 48 hours`, following
Keystone's default grace period. Values `1`, `t`, `true`, `on`, `y`, and
`yes` enable the option regardless of case and surrounding whitespace.
Other values use the ordinary lifetime check. Gophercloud's `tokens.Get`
and `tokens.Validate` use ordinary validation. A service-client request can
set the query option directly.

The caller still needs a live token. Revoked tokens and tokens removed by a
sandbox reset remain invalid during the grace period. An expired application
credential token can be inspected during grace while its credential still
exists. New authentication with an expired credential fails. Deleting that
credential invalidates its tokens for introspection too. See the
[Keystone expiry window], [Keystone expiry checks], and
[Keystone application credential lookup].

## Expired user tokens with a service token

Every service except Identity accepts an expired
`X-Auth-Token` when `X-Service-Token` holds a live token with the `service`
role, so that one service can finish work for a user. This matches the
keystonemiddleware defaults `service_token_roles = service` and
`service_token_roles_required = true`. The user token is accepted strictly
before `expires_at + 48 hours`, Keystone's default `allow_expired_window`,
and keeps every other check: a revoked token, an unknown token, or an
expired token without such a service token returns `401`. Identity APIs
accept no expired `X-Auth-Token`. See the
[keystonemiddleware service token check], [its options], and
[Keystone's expiry window setting].

## Requests with a service token

A service sends its own token as `X-Service-Token` beside the user's
`X-Auth-Token`. The user's token still decides the project and the user's
roles. An `X-Service-Token` that is invalid, expired, or without the `service`
role returns `401`, also when the user token is valid. Image ignores such a
token instead, and Identity ignores the header. A valid service token changes
these results, as it does with the services' default configuration:

- An expired user token is accepted, as described above.
- The access rules of an application credential do not restrict the request,
  except that the service must be in the token's catalog.
- Networking lets a `member` set a port's
  [`device_id` and `device_owner`](network-ports.md#bind-a-port-to-a-device)
  and delete the port of a server.
- Block Storage removes an
  [attachment that Nova still uses](volume-attachments.md#nova-and-os-attach-attachments).

[keystonemiddleware service token check]: https://github.com/openstack/keystonemiddleware/blob/eb759f0972cd82615e28f65370a339b364096461/keystonemiddleware/auth_token/__init__.py#L521-L573
[its options]: https://github.com/openstack/keystonemiddleware/blob/eb759f0972cd82615e28f65370a339b364096461/keystonemiddleware/auth_token/_opts.py#L222-L243
[Keystone's expiry window setting]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/conf/token.py#L135-L145

## Services that validate tokens

An OpenStack service outside SandStack can validate SandStack's tokens with
keystonemiddleware's `auth_token`. Create a user for the service and grant it
the `service` role, which `identity:validate_token` accepts, on a project.
Then set `auth_url` and `www_authenticate_uri` to
`http://127.0.0.1:8080/identity` in its `[keystone_authtoken]` section, with the
user's name, password, project, and domains. The [default interface] is
`internal`, and the catalog has an internal Identity endpoint for it. The
middleware sends `OpenStack-Identity-Access-Rules: 1`, so tokens with access
rules validate too, and `allow_expired=1` for an expired user token that comes
with a service token. It keeps a validated token for `token_cache_time`, 300
seconds by default, so a revoked token can stay usable in that service until
then. Its `oauth2_token` filter works with the same endpoint.
`oauth2_mtls_token` needs a certificate thumbprint in the token, which
[SandStack does not issue](identity-oauth2.md). For the calls such a service
makes to other services, see [Services that call
SandStack](identity-catalog.md#services-that-call-sandstack).

The EC2 and S3 filters have been [removed from keystonemiddleware]. The gateways
that replaced them call the [EC2](identity-ec2-token-exchange.md) and
[S3](identity-s3-token-exchange.md) exchanges with a service user's token.

[default interface]: https://github.com/openstack/keystonemiddleware/blob/284b2e41f076bba1c776de4cc86d79d223bca824/keystonemiddleware/auth_token/_opts.py#L42-L47
[removed from keystonemiddleware]: https://github.com/openstack/keystonemiddleware/blob/284b2e41f076bba1c776de4cc86d79d223bca824/releasenotes/notes/remove-ec2-s3-token-middleware-e0b9b63428224600.yaml

## Revoke one token

Use a live caller token to revoke a live subject belonging to the same user.

```go
err := tokens.Revoke(ctx, client, subjectTokenID).Err
```

The subject becomes invalid for service requests and token inspection,
including grace-period inspection. Independent tokens continue to work.
Derived tokens follow the cascade behavior below. Revoking the
caller's own token returns `204`, and later requests with it receive `401`.
A restricted application credential token may revoke the same user's
password or credential tokens. The application credential remains usable
for fresh authentication, and its other issued tokens remain valid.
See [Keystone token revocation handler] and [Keystone token revocation].

A token from an application credential with
[access rules](identity-application-credentials.md#access-rules) cannot be
revoked: `DELETE` returns `404` with `Failed to validate token` even when the
request sends `OpenStack-Identity-Access-Rules`, because Keystone
[validates the subject again][Keystone revocation lookup] without that
version. Deleting the credential invalidates its tokens.

Revocation requires a subject within its ordinary lifetime. With
`allow_expired=true`, an expired subject is considered during the ownership
policy check, then an expired owned subject returns `404` when revocation
validates its ordinary lifetime. A rejected revocation keeps the metadata
available for grace-period inspection. An expired foreign subject can
therefore return `403` with this option. The authorization and removal occur
atomically in SandStack. Concurrent attempts with a separate live caller
produce one successful revocation and `404` for later attempts.

Each issuance has its own audit ID. A token issued from another token also
records the chain root's audit ID. The default `cascade=true` revokes the
subject and tokens rooted at the subject's own audit ID. Send
`cascade=false` to revoke only the subject. See
[Cascade revocation](identity-token-auth.md#cascade-revocation) for nested
chains, surviving descendants, and accepted query values.

## Errors

The caller token is checked by Keystone's [authentication middleware], which
turns only a missing token into `401`.

| Condition | Response |
| --- | --- |
| Missing, invalid, expired, or revoked caller token | `401`, checked before the subject. |
| Caller token whose user, project, trust, application credential, or OAuth1 access token no longer exists, or whose project or domain is disabled | `404` with the reason, before routing and body checks; `403` when the trustor is disabled. Other services answer `401`. |
| Missing `X-Subject-Token` header | `403` with `identity:validate_token` for GET, `identity:check_token` for HEAD, or `identity:revoke_token` for DELETE. |
| Present but empty subject header | `404` with `No token in the request`. |
| Subject that was never a token | `404` with `Could not recognize Fernet token`. |
| Revoked subject, or a subject outside the lifetime used by the operation | `404` with `Failed to validate token`. |
| Subject whose project, project domain, user, or user domain was deleted | `404` with `Could not find project: {id}.`, `Could not find domain: {id}.`, or `Could not find user: {id}.`, checked in that order and before revocation. |
| Domain-scoped subject whose scoped domain was deleted | `404` with `Could not find domain: {id}.` |
| Live subject belonging to another fixture user | `403` with the operation's policy action. |

Subject validation precedes the ownership policy. A revoked subject belonging
to another user therefore returns `404`. `tokens.Validate` reports `false`
for that status. The error wrapper has `code`, `title`, and `message`, as on
other Identity endpoints. HEAD returns the corresponding status and headers
with an empty body. See [Keystone subject enforcement] and
[Keystone token-not-found error].

SandStack uses the message Keystone's Fernet provider returns for a
revoked or expired token. Keystone reports `Could not recognize Fernet
token` for a string that is not a Fernet token, which SandStack's opaque
tokens do not distinguish. Fixture users support their own
project scope and [unscoped authentication](identity-unscoped.md), within
[ADR 0012](../decisions/0012-runtime-fixture-identities.md).

## Subject tokens on other routes

Keystone also validates `X-Subject-Token` while it enforces a policy that has
no target data, such as listing services or roles, changing a region, or
reading `/v3/auth/projects`. An unusable subject then returns the `404` of the
table above although the route does not use the token, and a usable one
changes nothing. The lists of projects, users, groups, domains, and role
assignments do so unless the caller is domain-scoped, the credential list only
for a system-scoped caller, and the trust list only without a trustor or
trustee. Routes that enforce against a resource, such as `GET
/v3/users/{user_id}` or a role assignment list with `include_subtree`, ignore
the header. An empty header counts as a subject and returns `No token in the
request`. See the [Keystone target data] step. SandStack checks the subject
before the request body, the query, and the resource of the path, except when
creating a role, listing role assignments, or exchanging an EC2 or S3
signature, so a request that is wrong in both ways can report the subject
instead.

## Verification

The sources are pinned to Keystone
`ffeba71ada0492f95c0e370b65d324005130000b`, verified as the latest upstream
commit when this flow was added. Run `go test ./...`. Gophercloud and raw
HTTP tests compare issuance and introspection metadata, check both methods,
catalog omission, subject headers, application credentials, revocation, and
policy order. Application and store tests use an injected clock for ordinary
expiry and grace boundaries, and verify that normal authentication remains
strictly live. Revocation tests cover self-revocation, sibling-token isolation,
application credential reuse, error precedence, concurrent removal, and
rejected expired subjects. No reference OpenStack deployment was observed.

[Keystone revocation lookup]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/token/provider.py#L406-L407
[Keystone default expiry]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/token/provider.py#L56-L66
[Keystone token policies]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/token.py#L41-L70
[token ownership rule]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/base.py#L95-L105
[Keystone token handler]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/auth.py#L278-L317
[Keystone token renderer]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/render_token.py#L20-L136
[Keystone expiry window]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/conf/token.py#L135-L144
[Keystone expiry checks]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/token/provider.py#L197-L218
[Keystone application credential lookup]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/application_credential/core.py#L155-L167
[Keystone subject enforcement]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/rbac_enforcer/enforcer.py#L258-L293
[Keystone target data]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/rbac_enforcer/enforcer.py#L432-L473
[Keystone token-not-found error]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/exception.py#L519-L520
[Keystone token revocation handler]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/auth.py#L338-L357
[Keystone token revocation]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/token/provider.py#L406-L417
[authentication middleware]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/request_processing/middleware/auth_context.py
