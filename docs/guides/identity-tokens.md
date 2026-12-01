# Inspect and validate Identity tokens

Authenticate with the [Identity fixture](identity.md). Use one live token as
`X-Auth-Token` and the token to inspect as `X-Subject-Token`.

| Request | Gophercloud v2.15.0 | Result |
| --- | --- | --- |
| `GET /identity/v3/auth/tokens` | `tokens.Get` | `200` with the subject token's original metadata. |
| `HEAD /identity/v3/auth/tokens` | `tokens.Validate` | `200` with an empty body when validation succeeds. |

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
`audit_ids`, `issued_at`, `expires_at`, user, project, roles, and
`is_domain: false`. Application credential tokens also retain their
credential ID, name, and restricted flag. Each successful response echoes
the subject ID in `X-Subject-Token`. GET includes the subject project's
catalog by default. The presence of `nocatalog`, including
`nocatalog=false`, omits it. See the [Keystone token handler] and
[Keystone token renderer].

## Expired subjects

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

## Errors

| Condition | Response |
| --- | --- |
| Missing, invalid, expired, or revoked caller token | `401`, checked before the subject. |
| Missing `X-Subject-Token` header | `403` with `identity:validate_token` for GET or `identity:check_token` for HEAD. |
| Present but empty subject header | `404` with `No token in the request`. |
| Unknown, revoked, or expired subject outside the selected lifetime | `404` with `Could not find token: {subject_id}.` |
| Live subject belonging to another fixture user | `403` with the operation's policy action. |

Subject validation precedes the ownership policy. A revoked subject belonging
to another user therefore returns `404`. `tokens.Validate` reports `false`
for that status. The error wrapper has `code`, `title`, and `message`, as on
other Identity endpoints. HEAD returns the corresponding status and headers
with an empty body. See [Keystone subject enforcement] and
[Keystone token-not-found error].

SandStack's opaque fixture token provider uses Keystone's base
`TokenNotFound` message for invalid subjects. Provider-specific diagnostics
vary in deployed Keystone installations. The supported scopes remain the
configured project-scoped fixtures from [ADR 0010](../decisions/0010-interim-fixture-projects.md).

## Verification

The sources are pinned to Keystone
`ffeba71ada0492f95c0e370b65d324005130000b`, verified as the latest upstream
commit when this flow was added. Run `go test ./...`. Gophercloud and raw
HTTP tests compare issuance and introspection metadata, check both methods,
catalog omission, subject headers, application credentials, revocation, and
policy order. Application and store tests use an injected clock for ordinary
expiry and grace boundaries, and verify that normal authentication remains
strictly live. No reference OpenStack deployment was observed.

[Keystone token policies]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/token.py#L41-L70
[token ownership rule]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/base.py#L95-L105
[Keystone token handler]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/auth.py#L278-L317
[Keystone token renderer]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/render_token.py#L20-L136
[Keystone expiry window]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/conf/token.py#L135-L144
[Keystone expiry checks]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/token/provider.py#L197-L218
[Keystone application credential lookup]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/application_credential/core.py#L155-L167
[Keystone subject enforcement]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/rbac_enforcer/enforcer.py#L258-L293
[Keystone token-not-found error]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/exception.py#L519-L520
