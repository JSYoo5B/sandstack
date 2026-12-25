# OAuth1 delegated authorization

An OAuth1 consumer can obtain project access through a signed request
token, an administrator's role authorization, and a signed access-token
exchange. The resulting access token can authenticate to Identity using
the `oauth1` method. Create a [consumer](identity-oauth1-consumers.md) and
retain its creation-only secret before starting.

Gophercloud v2.15.0 provides the complete flow in its Identity v3 `oauth1`
package: `RequestToken`, `AuthorizeToken`, `CreateAccessToken`, `Create`,
access-token CRUD and access-token role reads. Both the request and access
secrets returned during the exchange are needed for subsequent signatures.
They do not appear in access-token management responses.

| Request | Behavior |
| --- | --- |
| `POST /identity/v3/OS-OAUTH1/request_token` | Verifies a consumer-signed request and creates a request token for `Requested-Project-Id`. |
| `PUT /identity/v3/OS-OAUTH1/authorize/{request_token_id}` | Authorizes the requested roles and returns an eight-character verifier. |
| `POST /identity/v3/OS-OAUTH1/access_token` | Exchanges an authorized, signed request token for an access token and consumes the request token atomically. |
| `GET /identity/v3/users/{user_id}/OS-OAUTH1/access_tokens` | Lists a user's access tokens without secrets or stored role IDs. |
| `GET /identity/v3/users/{user_id}/OS-OAUTH1/access_tokens/{id}` | Reads an access token's metadata. |
| `DELETE /identity/v3/users/{user_id}/OS-OAUTH1/access_tokens/{id}` | Revokes an access token and invalidates Identity tokens backed by it. |
| `GET .../access_tokens/{id}/roles` | Lists the explicitly authorized roles. |
| `GET .../access_tokens/{id}/roles/{role_id}` | Reads one authorized role. |
| `POST /identity/v3/auth/tokens` with `methods: ["oauth1"]` | Validates an access-token signature and issues a project-scoped Identity token. |

Metadata and role GET routes also support HEAD. Request-token and
access-token creation return `201` with an
`application/x-www-form-urlencoded` body containing `oauth_token`,
`oauth_token_secret` and `oauth_expires_at`. Authorization returns
`{"token":{"oauth_verifier":"..."}}`. Access metadata includes `id`,
`consumer_id`, `authorizing_user_id`, `project_id`, nullable `expires_at`
and self/roles links. Role responses omit description and enabled fields.

## Authorization and lifetime

The authorizer uses a project-scoped administrator token and supplies
`{"roles":[{"id":"..."},{"name":"..."}]}`. Each role entry contains
exactly one ID or name. The requested roles must belong to the authorizer
in the request token's project. Role names must resolve uniquely. An empty
role list is accepted, but an Identity token still needs effective project
access when it is issued or validated. When the request token's project has
been deleted, authorization returns `404` with `Could not find project: {id}.`
even for an empty role list, because Keystone [reads the project][authorized
project] before it compares the roles.

The baseline request-token lifetime is eight hours and access-token
lifetime is 24 hours. Expiry uses the injected clock; equality with the
expiry instant remains valid, and a later instant is expired. Configurable
OAuth token durations are not exposed. A request token can be exchanged
only once, including concurrent exchange attempts.

The Identity token includes an `OS-OAUTH1` object containing
`access_token_id` and `consumer_id`. Its effective roles are the implied
closure of the authorized roles intersected with the user's current
effective project roles. Removing grants therefore attenuates access.
An explicit authentication scope is parsed before the signed proof; a
successful proof then uses the access token's stored project. When that
project or its domain is disabled, authentication returns `404` with
[Keystone's reason][disabled project], such as `Unable to validate token
because project {id} is disabled`.

The [OAuth1 method][OAuth1 method] does not check that the authorizing user is
enabled. A disabled user's proof returns `201`, and the Identity token is
refused when used. The first use also [revokes the user's
tokens][disabled user], so enabling the user again does not revive it.

An issued Identity token keeps its normal Identity expiry; it is not
capped by the access token's expiry. Access expiry is checked for fresh
signed OAuth authentication. Existing Identity tokens continue to resolve
their backing access row and current roles. Revoking that row or deleting
its consumer makes the backed tokens invalid. Consumer deletion also
removes its request tokens and access tokens. Reset removes all OAuth1
state. SandStack does not emulate Keystone's distributed token caches.

## Signatures and source compatibility

Proofs are checked against RFC 5849 parameter normalization and the pinned
OAuthlib validator. Supported HMAC methods are SHA1, SHA256 and SHA512;
PLAINTEXT follows the same source behavior. Keystone's RSA key hook is
empty, so RSA proofs cannot succeed. Valid hexadecimal client/token keys,
lowercase hexadecimal nonce characters, version, callback/verifier and
the inherited 600-second timestamp window are checked. Keystone's
timestamp/nonce callback does not keep a replay cache; nonce reuse alone
does not reject a proof.

Request and access endpoints sign the request URL with its base endpoint's
scheme. The protected Identity endpoint uses its base URL and path without
the query. Keystone passes its query mapping, rather than the HTTP entity,
as the OAuthlib body; it contributes only with a form content type on a
zero-byte-body request. A nonempty form entity fails the common
[JSON precheck](identity.md#request-bodies) before OAuth processing. Header
duplicates use the last value; mixed OAuth parameter sources and duplicate
query/body OAuth parameters follow the pinned validator's errors.

Source-specific error ordering is retained. Missing Authorization headers
take Keystone's unexpected-error path (`500`). Missing controller-required
header parameters return `400`; protocol failures during issuance or
exchange also return `400`. Bad signatures return `401`. Protected proof
protocol failures return `401`, while a syntactically valid protected
proof naming an unknown consumer reaches the native missing dummy-client
path (`500`). Access exchange translates its unknown consumer to `401`.

The baseline uses Keystone's default `insecure_debug: false`. Plain
authentication failures render `The request you have made requires authentication.`;
internal signature, verifier, expiry and owner-mismatch reasons are not
included. Protocol validation keeps its declared `400` diagnostic. Plain
delegation refusals render `You are not authorized to perform the requested action.`,
while a `ForbiddenAction` policy error retains its declared action formatter.

Access exchange checks the request token's consumer and verifier. The
pinned protected-resource validator checks access-row existence without
requiring the supplied consumer to match that row. It still requires a
valid signature using the supplied existing consumer's secret and the
access token's secret. The rendered consumer ID remains the backing row's
consumer ID.

## Management policies

Authorization and access-token/role reads use project administrator policy.
Access-token deletion follows the source controller's EC2-credential
deletion policy and checks the backing owner. Delegated tokens cannot
authorize another request token or manage access-token CRUD. Role
subresources keep their ordinary policy checks and lack that extra
delegation guard, matching the source. Other delegated credential and
trust restrictions also apply to OAuth1-created Identity tokens.

A wrong user path yields `404` for access GET and role listing, while
single-role GET and deletion return `401`. List query filters and list
limits are ignored by these stored OAuth1 management endpoints.

## Contract sources

The baseline is Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249`
and OAuthlib `4.0.1` at
`6e3aa05af92978755939a18cb4dd655ced156c1e`, selected by the pinned
[OpenStack constraints]. Sources include [token endpoints], [user access
routes], [Keystone validator], [OAuth authentication plugin], [token model],
[OAuthlib endpoints] and [OAuthlib signatures].

SDK and raw HTTP checks cover both Gophercloud signature modes, role
authorization, atomic exchange, metadata and role projection, signed
Identity authentication, role attenuation, revocation, consumer cascades,
and validation order. Protocol tests include RFC and OAuthlib signature
vectors. The `identity-oauth1-delegation` conformance scenario exercises
configured targets. Two in-process SandStack targets do not establish a
reference-cloud result.

[OpenStack constraints]: https://github.com/openstack/requirements/blob/9402f086b5810e051d480380f19eb05764b59323/upper-constraints.txt
[OAuth1 method]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/plugins/oauth1.py#L29-L73
[disabled user]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/token/provider.py#L215-L249
[authorized project]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/assignment/core.py#L115-L132
[disabled project]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/models/token_model.py#L470-L489
[token endpoints]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/os_oauth1.py
[user access routes]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L550-L668
[Keystone validator]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/oauth1/validator.py
[OAuth authentication plugin]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/plugins/oauth1.py
[token model]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/models/token_model.py
[OAuthlib endpoints]: https://github.com/oauthlib/oauthlib/tree/6e3aa05af92978755939a18cb4dd655ced156c1e/oauthlib/oauth1/rfc5849/endpoints
[OAuthlib signatures]: https://github.com/oauthlib/oauthlib/blob/6e3aa05af92978755939a18cb4dd655ced156c1e/oauthlib/oauth1/rfc5849/signature.py
