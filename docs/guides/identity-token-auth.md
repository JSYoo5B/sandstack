# Authenticate with a token

Use a live password-authenticated token from the [Identity fixture](identity.md)
as proof when requesting a new scoped or unscoped token. A project request
selects the same fixture user's project. A token issued by this flow can be
used as proof again. The [unscoped guide](identity-unscoped.md) covers initial
project discovery and exchanges between scope modes.

In Gophercloud v2.15.0, set an explicit project scope so the client requests
a new token.

```go
provider, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
    IdentityEndpoint: identityURL,
    TokenID: proofTokenID,
    Scope: &gophercloud.AuthScope{ProjectID: projectID},
})
```

The corresponding request is `POST /identity/v3/auth/tokens`.

```json
{"auth":{
  "identity":{"methods":["token"],"token":{"id":"<proof_token_id>"}},
  "scope":{"project":{"id":"<project_id>"}}
}}
```

A project can also be selected by name and domain, as in password
authentication. The response is `201` with the new ID in
`X-Subject-Token`. The proof token's user, project, and roles are carried
into the new token. The catalog and `nocatalog` option follow the other
issuance flows. See [Keystone token proof plugin] and
[Keystone scoped-token configuration].

## Expiry and audit lineage

Each issuance gets a new ID, issuance time, and own audit ID. The expiry
remains exactly the proof token's expiry. A proof must be within its ordinary
lifetime. Expired-token inspection grace does not authorize a new issuance.

The new token's `methods` lists `token` and then `password`. Keystone builds
the issue response from a set and lists a Fernet token's methods in reverse
configuration order on inspection, which gives this order for the default
method list, as observed on DevStack. Its `audit_ids` contains its own audit ID followed by the chain
root's audit ID. In a chain `A → B → C`, both B and C refer to A's audit ID.
The chain has two audit IDs at each descendant and retains the original
expiry. [Token inspection](identity-tokens.md) exposes the same metadata as
issuance. See [Keystone method inheritance], [Keystone audit generation],
and [Keystone audit IDs].

Fresh password authentication starts an independent lifetime and audit
chain. Application credential authentication also issues independent tokens,
subject to the credential's expiry. An application credential token used as
proof for this flow returns `403`, including an unrestricted credential.
The response retains the native `ForbiddenAction` formatter and its
delegated-token action. See [Keystone token proof plugin].

## Cascade revocation

Use the [token revocation endpoint](identity-tokens.md#revoke-one-token) with
a separate live caller from the same user. By default, revocation removes
the subject and tokens whose chain root is the subject's own audit ID.
These cases revoke members of the chain `A → B → C`.

| Request | Tokens invalidated |
| --- | --- |
| Revoke A with the default `cascade=true` | A, B, and C. |
| Revoke A with `cascade=false` | A. B and C continue to work. |
| Revoke B with the default `cascade=true` | B. C still refers to A's root. |

After root-only revocation, a surviving descendant can mint another token.
Its root audit ID is retained even though the original root token has been
removed. Independent tokens and other users' sessions continue to work.
Concurrent root revocation and proof authentication are serialized, so a
completed root cascade leaves every derived token invalid. See
[Keystone cascade revocation] and [Keystone cascade tests].

For `cascade`, values `0`, `f`, `false`, `off`, `n`, and `no` disable the
cascade regardless of case and surrounding whitespace. Missing, empty, or
unrecognized values use the upstream default of `true`.

## Request body errors

`POST /v3/auth/tokens` checks the body in Keystone's order: the
[request schema], the `id or name` checks, the presence and support of each
listed method, the scope, and then each method's own payload. Schema errors
carry the validator's message with the failing schema and instance, including
the submitted values. Unknown members are ignored. A missing or `null`
`auth` reports `Expecting to find auth in request body`; repeated keys keep
their last value. A selector with a name is looked up by name even when it
also has an ID. See Keystone's [authentication flow] and
[auth plugin selectors].

[request schema]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/schema.py
[authentication flow]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/core.py
[auth plugin selectors]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/plugins/core.py

## Errors and scope

| Condition | Response |
| --- | --- |
| Missing, null, or non-string `token.id` | `400` with the request schema error. |
| Empty proof ID | `404` with `No token in the request`. |
| Proof that was never a token | `404` with `Could not recognize Fernet token`. |
| Revoked or expired proof | `404` with `Failed to validate token`. |
| Application credential proof | `403` with the delegated-token message above. |
| System-scoped proof with a project or domain scope | `403` with `Using a system-scoped token to create a project-scoped or domain-scoped token is not allowed.` as the action. See the [system proof check]. |
| Proof from an application credential with access rules | `404` with `Failed to validate token`, because the [proof lookup] sends no access rules version. |
| Unknown project or a project the proof user cannot access | `401`. |

A system-scoped proof can still request the system scope, an unscoped token,
or no scope.

The requested project is resolved before proof validation. An unknown
project and invalid proof together therefore return `401`. For an existing
project, proof validation precedes the user's project-access check. Failed
requests issue no token. This flow accepts one `token` identity method with
a project, domain, or system scope or an unscoped request. Domain and
system scope need a [role assignment](identity-grants.md) that fixture users
lack.

## Verification

This flow follows Keystone
`ffeba71ada0492f95c0e370b65d324005130000b`, verified as the latest upstream
commit when it was added. Run `go test ./...`. Gophercloud and raw HTTP tests
check ID and name scopes, inherited expiry, new audit IDs, nested lineage,
introspection, cascade options, delegated proofs, and error precedence.
Application and store race tests also cover repeated entropy, expiry,
retained metadata, and concurrent root revocation. No reference OpenStack
deployment was observed.

[system proof check]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/plugins/token.py#L87-L93
[proof lookup]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/plugins/token.py#L35-L37
[Keystone token proof plugin]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/auth/plugins/token.py#L35-L136
[Keystone scoped-token configuration]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/conf/token.py#L95-L107
[Keystone method inheritance]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/_shared/authentication.py#L171-L236
[Keystone audit generation]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/token/provider.py#L294-L303
[Keystone audit IDs]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/models/token_model.py#L100-L103
[Keystone cascade revocation]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/token/provider.py#L406-L426
[Keystone cascade tests]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/tests/unit/test_v3_auth.py#L4191-L4276
