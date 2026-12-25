# MFA rules and auth receipts

The ordinary token endpoint evaluates stored user MFA options after verifying
the supplied proofs and before issuing a token. It supports combinations of
the existing password, token, application-credential and OAuth1 methods.
Prepare the credentials a flow needs before enabling its rule, then update
the user's [options](identity-users.md#update), for example:

```json
{"user":{"options":{
  "multi_factor_auth_enabled":true,
  "multi_factor_auth_rules":[["password","application_credential"]]
}}}
```

## Rule interpretation

MFA is enabled by default when the enabled option is absent. Empty rules or
explicitly disabled rules permit authentication. Each rule requires all of
its methods; any satisfied rule permits issuance. Runtime normalization drops
malformed rules and deduplicates method names within valid rules.

Rules intersect Keystone's complete default loaded set: `external`,
`password`, `token`, `oauth1`, `mapped`, `application_credential` and
`ec2credential`. A rule with no loaded methods is ignored; if all rules are
inactive, authentication is allowed. TOTP is not loaded in this profile:
`["password","totp"]` therefore reduces to password. Retaining the native
loaded set does not enable the external proof protocols excluded by the
[Identity scope](../decisions/0013-keystone-data-service.md#out-of-scope).
`ec2credential` is a non-functional marker and always refuses common-token
authentication; it is not an additional MFA proof.

## Complete authentication in one request

List the proofs to execute in `auth.identity.methods` and provide each listed
payload. Method names are deduplicated while preserving request order:

```json
{"auth":{
  "identity":{
    "methods":["password","token"],
    "password":{"user":{"id":"<user-id>","password":"<password>"}},
    "token":{"id":"<existing-token>"}
  },
  "scope":{"project":{"id":"<project-id>"}}
}}
```

All supplied proofs must succeed and identify the same user. Proof failures
are evaluated in method order. The token proof contributes `token` and the
methods of its existing token, preserving its lifetime and audit chain.
Delegated token-proof restrictions still apply. A token is issued only after
proof reconciliation and MFA succeed; incomplete attempts do not issue
intermediate tokens or consume a trust use.

## Continue with a receipt

When successful proofs are insufficient, `POST /identity/v3/auth/tokens`
returns `401` with an `Openstack-Auth-Receipt` header and this body shape:

```json
{
  "receipt":{
    "methods":["password"],
    "user":{"id":"<user-id>","name":"alice",
            "domain":{"id":"default","name":"Default"}},
    "issued_at":"<timestamp>",
    "expires_at":"<timestamp>"
  },
  "required_auth_methods":[["password","application_credential"]]
}
```

This response has no normal `error` envelope, `WWW-Authenticate` challenge
or `X-Subject-Token`. Required methods are complete active rule sets that
intersect the successful methods, including methods already completed.
Compare method sets without assuming their response order.

Send the receipt header with another ordinary token request containing a fresh
proof for the same user. A password receipt followed by a current application-
credential proof can satisfy the example rule while retaining the credential's
project, roles, expiry and access rules. There is no `receipt` authentication
method or receipt CRUD route. An empty method list cannot authenticate solely
from a receipt.

Receipts expire after 300 seconds, with issue and expiry times truncated to
whole seconds. Validity requires the current time to be strictly before expiry.
They remain reusable after both successful and incomplete continuations. An
incomplete continuation creates a new receipt with accumulated methods and a
fresh lifetime; the old receipt remains valid independently.

Only method names are restored. A receipt carries no scope, roles, credential
binding or proof lifetime cap, and does not shorten a newly issued token.
Current proofs and the requested scope determine those values. Receipt
validation follows fresh-proof validation, so a bad proof wins over a bad
receipt. A nonempty invalid, expired or wrong-user receipt is rejected even
when MFA is disabled or already satisfied, using the ordinary Keystone `401`
envelope and challenge.

Default secure-mode errors hide custom `Unauthorized` reasons, including
fresh-proof identity conflicts and an empty successful-method set, behind
the ordinary authentication message. A wrong-user receipt uses the declared
receipt-not-found message, including its opaque receipt ID. The receipt
challenge itself is a separate error class and retains its declared body.

## Credential context and other issuance paths

A receipt containing `application_credential` cannot restore its ID. Without
a current credential proof or a supplied credential context, the pinned
pipeline takes its missing-context `500` path. An unlisted
`identity.application_credential` payload can supply `id` without executing
that method or rechecking its secret; this preserves the current proof's
scope. Missing `id` produces `500`, and a non-object payload produces `400`,
before MFA evaluation. Explicit `id: null` adds no binding. String IDs,
including an empty string, are looked up after MFA succeeds; missing ones
produce `404`. Non-string ID lookup is backend-dependent and returns `500`
in this memory profile.

For simultaneous OAuth1 and application-credential proofs, native role
selection uses OAuth-authorized roles intersected with current grants.
Credential metadata, expiry and access rules remain attached; a second
credential-role intersection is not added.

[OAuth2 client credentials](identity-oauth2.md) accepts the receipt header in
the same shared authentication pipeline. Insufficient methods there return
flat `invalid_client` rather than issuing a new receipt. The
[EC2](identity-ec2-token-exchange.md) and [S3](identity-s3-token-exchange.md)
exchange routes issue a token [without the shared pipeline][direct issuance], so
MFA rules do not apply to them. The SandStack
administrator-token control retains its separate issuance path.

## State and lifecycle

Existing token validation does not re-evaluate MFA rules. Receipt proofs are
separate from token storage and are not permanently revoked by password,
role, project, domain or token changes. Every new proof still undergoes its
normal live checks. Receipt lookup checks expiry and same-user binding;
it does not independently check user/domain enabled flags. Sandbox reset
discards every stored receipt, including receipts for fixed bootstrap IDs.

## Contract sources

This unit follows Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249`:
[shared authentication], [MFA rules], [receipt provider], [receipt response],
[receipt model], and [default methods]. Receipt IDs remain opaque under the
existing in-memory Identity contract; Fernet formats and cache infrastructure
are not implemented.

Source-backed component and HTTP checks cover multi-method authentication,
receipt bodies and errors, rule interpretation, proof attenuation, reuse,
expiry, reset and OAuth2 behavior. SDK flows create users, grants and
credentials. The `identity-mfa-receipts` conformance scenario compares
configured targets; two in-process SandStack targets do not establish a
reference-cloud result.

[shared authentication]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/_shared/authentication.py#L208-L278
[direct issuance]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/api/_shared/EC2_S3_Resource.py#L296-L304
[MFA rules]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/core.py#L447-L604
[receipt provider]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/receipt/provider.py
[receipt response]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/receipt/handlers.py
[receipt model]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/models/receipt_model.py
[default methods]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/conf/constants.py#L19-L27
