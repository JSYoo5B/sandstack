# EC2 token exchange

[Identity sandbox](identity.md) · [EC2 credentials](identity-ec2-credentials.md)

`POST /identity/v3/ec2tokens` exchanges a signed EC2 request for a
project-scoped Identity token. The request carries an administrator or
service-role Identity token in `X-Auth-Token`; the EC2 access key identifies
whose project token is issued. This follows Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249` and its default
[`identity:ec2tokens_validate` policy][policy]. A member token cannot call
this exchange, even for its own credential.

This endpoint supplies Identity authentication for a service that already
received a signed request. The separate
[S3 token validation](identity-s3-token-exchange.md) endpoint accepts S3
strings-to-sign. Neither endpoint provides an EC2 or S3 service.

## Client flow

Create an access and secret pair with Gophercloud v2.15.0's
`identity/v3/ec2credentials` client, using the owner's member token.
Construct an `identity/v3/ec2tokens.CreateOpts` from that access key,
secret, and the signed request's host, path, verb, and parameters. Use
`ec2tokens.Create` with an administrator or service-role Identity client.
Its V2 and V4 flows work against SandStack. For V2 parameter values
containing spaces, supply the SDK's explicit `Signature` using native
`%20` canonical query encoding. Gophercloud v2.15.0's automatic V2 signer
uses `+` for those spaces.

Success returns `200`, the normal Identity `token` response, and an
`X-Subject-Token` header. The token has the credential owner's project,
effective roles, catalog, and `methods: ["ec2credential"]`. The exchange
ignores `nocatalog`, which only the [token endpoint] reads. Use that token
with ordinary service clients. Identity itself refuses it: any Identity
request whose valid `X-Auth-Token` carries the `ec2credential` method
returns `403` before routing, as in Keystone's
[authentication context middleware][context]. The caller's administrator
privileges do not transfer to the owner.

## Signature and timestamp checks

The [exchange handler][handler] accepts `credentials`, `credential`, and
`ec2Credentials` wrappers, selecting the first nonempty value in that order.
The [signer][signer] supports signature versions 0, 1, 2, and 4. Signature
comparison preserves the supplied text, and a failed match retries the host
without its port. Parameters and headers retain the native signer's case
sensitivity, ordering, and quoting rules.

A signed timestamp is required. Keystone checks `params.Timestamp`, then
`headers.X-Amz-Date`, then `params.X-Amz-Date`, selecting the first nonempty
value. Supported forms include ISO 8601, the basic V4 timestamp, HTTP dates,
and decimal Unix seconds. At the default 900-second authentication TTL,
exactly 900 seconds old is accepted and older requests are refused. Future
timestamps are accepted within the native datetime arithmetic range.
ISO parsing precedes epoch parsing, so `2099` denotes the year 2099 rather
than seconds after the Unix epoch. Reduced and compact ISO forms follow
the pinned iso8601 2.1.0 parser. UTC normalization or TTL arithmetic overflow
returns the native `500` error. There is no replay database. These rules
follow the [shared authentication handler][shared] and
[credential defaults][defaults].

HTTP dates follow CPython 3.14.10's email date parser, including RFC 850,
ctime-style layouts, and fixed named-zone offsets such as PST. Missing or
unknown timezone names normalize as UTC. Fractional seconds in HTTP-date
clocks are rejected; ISO fractional seconds remain supported. These rules
use no host-local timezone lookup. Decimal epoch digits follow CPython
3.14's Unicode 16 repertoire, including Garay and the Myanmar digit sets,
independently of the Go compiler version. Digits introduced in Unicode 17
are rejected.

At Keystone's default `insecure_debug = false`, signature, timestamp,
disabled-identity, and missing-role failures return `401` with
`The request you have made requires authentication.` An unknown access key
or a stored credential whose type is not `ec2` returns `404` with
`EC2 access key not found.` Resource lookup failures retain their native
not-found messages. Invalid input types can instead produce the native
`400` or `500` outcome; they do not expose the stored secret.

Nonempty request bodies must be JSON objects. The native global JSON check
precedes caller authentication and policy; empty bodies reach the policy
check before the request-body error. `GET` and `HEAD` return `405`, while
`OPTIONS` returns `200`. See the [JSON precheck][json] and the
[resource registration][handler]. UTF-8, UTF-16, and UTF-32 byte
encodings are accepted. The shared Go JSON decoder replaces lone Unicode
surrogates with U+FFFD; Python retains them, so those string values are a
compatibility limit.

## Delegation and lifetime

The direct exchange bypasses the common password/token MFA and receipt
pipeline. An owner's MFA rule therefore does not block a valid signed EC2
exchange. Adding `ec2credential` to a normal `/auth/tokens` request does not
perform this exchange: the common plugin is a [delegation marker][marker].

An EC2-issued token is delegated. It cannot be used as a token proof to
mint another Identity token or manage EC2 credentials directly. Deleting a
plain EC2 credential prevents another exchange but leaves its already
issued token valid until normal expiration or revocation.

Stored EC2 blobs can carry trust, application-credential, or OAuth1 access
token bindings. The exchange checks binding ownership and, for application
credentials and OAuth1, project equality. It derives roles from the selected
binding and retains its normal token restrictions.
Role selection follows trust, application credential, then OAuth1 order.
The direct exchange does not consume a limited-use trust. These behaviors
follow the [shared handler][shared] and token issuance implementation; they
do not add a separate token store.

## Verification

Gophercloud HTTP checks exercise V2 and V4 exchanges, issued-token use,
delegated-token restrictions, MFA bypass, and credential deletion. The `identity-signed-timestamp-forms` scenario also
checks year-only ISO values and fullwidth decimal epochs in both signed
exchanges. Raw HTTP checks cover source-defined validation order, wrappers,
methods, errors, and timestamps. Application tests cover resource and binding checks; signer
unit tests use vectors generated independently from the pinned upstream
signer. The conformance scenario is `identity-ec2-token-exchange`.

These checks use SandStack. A two-SandStack conformance comparison checks
the harness and scenario; it does not establish agreement with a reference
OpenStack deployment. No reference deployment result is claimed here.

[policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/ec2tokens.py
[token endpoint]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/api/auth.py#L318-L336
[handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/ec2tokens.py
[shared]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/_shared/EC2_S3_Resource.py
[defaults]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/conf/credential.py
[json]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/request_processing/json_body.py
[context]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/request_processing/middleware/auth_context.py
[marker]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/plugins/ec2credential.py
[signer]: https://github.com/openstack/python-keystoneclient/blob/6.0.0/keystoneclient/contrib/ec2/utils.py
