# OAuth2 client credentials

POST `/identity/v3/OS-OAUTH2/token` exchanges a stored
[application credential](identity-application-credentials.md) ID and secret
for an ordinary Identity token. This implements Keystone's
`client_credentials` grant with client-secret authentication. External
certificate authentication (`tls_client_auth`) remains outside the
[Identity scope](../decisions/0013-keystone-data-service.md#out-of-scope).

```sh
curl --fail -X POST \
  -H 'Content-Type: application/x-www-form-urlencoded' \
  --user "${APPLICATION_CREDENTIAL_ID}:${APPLICATION_CREDENTIAL_SECRET}" \
  --data 'grant_type=client_credentials' \
  http://127.0.0.1:8080/identity/v3/OS-OAUTH2/token
```

A successful response has status `200`:

```json
{"access_token": "<identity-token>", "token_type": "Bearer", "expires_in": 3600}
```

Use the returned token as `X-Auth-Token` through the existing service clients.
Identity validation describes it with the `application_credential` method,
the credential owner's user/project, and the credential's effective roles,
restriction and access rules. Restricted credentials are accepted for this
proof; their restrictions still apply to later requests. Access-rule tokens
retain the normal validation-header requirements described in the application
credential guide.

`expires_in` reports the configured Identity token lifetime, one hour in the
baseline. It does not report the actual shortened lifetime when a backing
credential expires sooner. Credential expiry/deletion, token revocation,
owner/scope changes and sandbox reset affect these tokens through the same
Identity paths; no separate OAuth2 token store is created. A revoked issued
token does not consume its credential, which can obtain another token while
still valid.

## Form and Basic authentication

The endpoint reads body form fields, using the first value of repeated keys.
`grant_type` must equal `client_credentials`. Query parameters are ignored.
URL-encoded and multipart form fields are accepted. JSON, malformed JSON and
other content types expose no form fields, producing the missing-grant error.
Malformed multipart forms are likewise treated as empty forms.

Credentials can be supplied as form `client_id` and `client_secret`, or in
HTTP Basic authorization. A well-formed Basic header replaces both form
values, including when the decoded username or password is empty. A decoded
username without a colon has an empty password. Invalid base64 or invalid
UTF-8 Basic data leaves the form credentials available. Scheme matching is
ASCII case-insensitive; credentials are split at the first colon and are
not percent- or plus-decoded after base64 decoding.

URL-encoded fields do decode plus and percent escapes. Malformed escapes are
retained; percent-decoded invalid UTF-8 bytes remain percent-quoted. A body
containing literal invalid UTF-8 is treated as an empty URL-encoded form.
Multipart text uses the pinned charset/replacement-decoding rules and does
not decode transfer encodings. Uploaded files are not credential fields.
Multipart text fields are capped at 500,000 bytes and requests at 1,000 parts.
Deployment-specific request limits and framework buffer accounting are not
emulated.

Scope, project, role, user and other additional form inputs do not override
the stored credential's authority. This endpoint does not require an existing
`X-Auth-Token`.

The `Openstack-Auth-Receipt` header can contribute completed methods to
[MFA evaluation](identity-mfa.md). An insufficient-method failure remains a
flat `401 invalid_client` response and does not issue a new receipt.

## Errors and methods

Errors use a flat OAuth2 body, independently of the usual Keystone envelope:

```json
{"error": "invalid_client", "error_description": "Client authentication failed."}
```

| Condition | Status and error |
| --- | --- |
| Missing `grant_type` | `400 invalid_request` |
| Empty or unsupported grant value | `400 unsupported_grant_type` |
| Empty/missing client ID or secret | `401 invalid_client`, `Client authentication failed.` |
| Wrong secret or expired stored credential | `401 invalid_client` with the ordinary authentication message |
| Disabled stored owner or owner domain | `401 invalid_client` with the ordinary authentication message |
| Unknown credential ID | `404 other_error` with a generic access-token failure description |
| Unavailable project after a valid proof | `404 other_error` with the generic failure description |

Owner availability is checked before the secret error is rendered; project
availability is checked after valid proof. `401` carries Keystone's
`WWW-Authenticate` challenge. GET, HEAD, PUT, PATCH and DELETE return a flat
`405 other_error`; HEAD has no body. OPTIONS returns `200` with an empty body
and an Allow header.

The baseline uses [the default debug setting]: custom reasons passed to native
`Unauthorized` are hidden behind `The request you have made requires authentication.`
The OAuth2-specific error formatters retain their declared messages. See
[secure error formatting].

## Contract sources

Behavior follows Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249`:
[endpoint], [error renderer], and [application-credential proof]. Parsing
follows its constrained Werkzeug 3.1.9 [Basic authorization] and [form parser].

SDK checks create real application credentials; raw HTTP checks exercise
OAuth2 issuance, input precedence, flat errors, token validation, access
rules, expiry, revocation and reset. Gophercloud's pinned release has no
OAuth2 client. The `identity-oauth2-client-credentials` conformance scenario
compares configured targets. Comparing two in-process SandStack targets does
not establish a reference-cloud result.

[endpoint]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/os_oauth2.py#L73-L188
[error renderer]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/oauth2/handlers.py#L20-L38
[application-credential proof]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/plugins/application_credential.py
[Basic authorization]: https://github.com/pallets/werkzeug/blob/6604c3b8784ecc7cf5ac0b7412d916989b4c7d45/src/werkzeug/datastructures/auth.py#L90-L113
[form parser]: https://github.com/pallets/werkzeug/blob/6604c3b8784ecc7cf5ac0b7412d916989b4c7d45/src/werkzeug/formparser.py
[the default debug setting]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/conf/default.py#L132-L142
[secure error formatting]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/exception.py#L260-L318
