# S3 token validation

[Identity sandbox](identity.md) · [EC2 credentials](identity-ec2-credentials.md)

`POST /identity/v3/s3tokens` validates an S3 string-to-sign using a stored
EC2 access and secret pair. The caller supplies an administrator or
service-role Identity token in `X-Auth-Token`. A member cannot call the
endpoint even when it owns the EC2 credential. This follows Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249` and its default
[`identity:s3tokens_validate` policy][policy].

Success returns `200` and an ordinary Identity token body describing the
credential owner, project, roles, catalog, and `ec2credential` method.
Unlike [EC2 exchange](identity-ec2-token-exchange.md), S3 validation does
not return `X-Subject-Token`. Keystone internally issues a token, but this
response exposes no token ID that a client can use for another service
request. It supplies identity information to a gateway validating a signed
S3 request. SandStack does not provide an S3 object service or advertise
one in its catalog.

## Gophercloud flow

Create a credential through Gophercloud v2.15.0's
`identity/v3/ec2credentials` client. With an administrator or service-role
Identity client, call `ec2tokens.ValidateS3Token` using `AuthOptions`.
For SigV4, select `Service: "s3"`, provide the signing region, timestamp,
and request fields. The SDK constructs the string-to-sign and signature,
then sends the access key, Base64 token, and signature to `/s3tokens`.
Use the result's user, project, role, and catalog extractors. Token ID
extraction returns an empty ID because the response has no subject header.

For legacy S3 signing, supply the actual string-to-sign as `Token` bytes
and its HMAC-SHA1 digest as `Signature` bytes. The SDK encodes both for the
wire. Its automatic EC2 signature-version-2 builder signs a different
protocol and does not construct a valid legacy S3 token.

## Signatures and timestamps

The [S3 handler][handler] decodes the token using Python's URL-safe Base64
rules, which also accept the SDK's standard padded Base64. Legacy requests
use HMAC-SHA1 with a padded Base64 signature. A decoded token beginning
with `AWS4` selects SigV4: it requires four lines, the exact
`AWS4-HMAC-SHA256` algorithm, a four-part credential scope ending in
`aws4_request`, and service `s3`, `iam`, or `sts`. The signature is lowercase
hexadecimal HMAC-SHA256. There is no EC2 host-without-port retry.

Timestamp selection first uses the nonempty `params.Timestamp`, then
`headers.X-Amz-Date`, then `params.X-Amz-Date`. Only when all are empty
does it inspect the verified string-to-sign. SigV4 uses its second line;
legacy requests use the fourth line's date or epoch seconds, then an
`x-amz-date:` header line. An explicit timestamp therefore takes precedence
over the token's embedded timestamp, including when the latter is stale.
A malformed nonempty explicit timestamp fails rather than falling back.
The [shared handler][shared] applies the default 900-second TTL: the exact
boundary and future timestamps pass; older timestamps fail. There is no
replay database. ISO interpretation comes before decimal epoch conversion:
for example, a date line containing `2099` means the year 2099. The shared
[date parsing rules](identity-ec2-token-exchange.md#signature-and-timestamp-checks)
also apply here, including native `500` errors on UTC or TTL arithmetic
overflow. HTTP-date parsing follows CPython 3.14.10's email parser:
ctime and fixed named zones are supported, missing or unknown zones use
UTC, and fractional seconds in an HTTP clock are rejected. ISO fractions
remain supported.

The [common JSON precheck](identity.md#request-bodies) precedes caller
policy. The credential wrappers and resource checks follow
[EC2 exchange](identity-ec2-token-exchange.md). Unknown or non-EC2 access
keys return `404` with `EC2 access key not found.` Signature and timestamp
failures return the default secure `401` authentication message. Missing
token or signature fields, malformed Base64, and non-ASCII Base64 text
reach the native `500` path; Python `TypeError` failures instead return
`400`. The signing vectors use Python 3.14.10, from one of the pinned Keystone
revision's [declared supported runtimes][runtime]; malformed Base64 behavior
can differ on later Python versions.

Direct validation bypasses the common MFA and receipt pipeline. Trust,
application-credential, and OAuth1 bindings retain their shared direct
exchange checks and token restrictions. It does not consume a trust use.
Deleting an EC2 credential prevents further validation with that access key.

## Verification

SDK and raw HTTP checks cover SigV4 and legacy signing, administrator and
service callers, policy and body ordering, returned identity fields and
absent token ID, signature failures, timestamp selection, MFA bypass, and
credential deletion. Signer tests use independently generated upstream
vectors; application tests cover the shared lookup and timestamp phases.
The conformance scenarios are `identity-s3-token-exchange` and
`identity-signed-timestamp-forms`.

These checks run against SandStack. Comparing two SandStack targets checks
the conformance scenario and normalization, not agreement with a reference
OpenStack deployment. No reference deployment result is claimed here.

[handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/s3tokens.py
[shared]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/_shared/EC2_S3_Resource.py
[policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/s3tokens.py
[runtime]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/pyproject.toml
