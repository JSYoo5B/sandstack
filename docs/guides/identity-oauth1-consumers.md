# OAuth1 consumers

OAuth1 consumers are stored application registrations. Use an
[administrator token](identity.md#administrator-tokens) to manage them.
Gophercloud v2.15.0 provides `CreateConsumer`, `ListConsumers`,
`GetConsumer`, `UpdateConsumer` and `DeleteConsumer` in its Identity v3
`oauth1` package.

| Request | Behavior |
| --- | --- |
| `POST /identity/v3/OS-OAUTH1/consumers` | Creates a consumer and returns `201`, including its generated secret. |
| `GET /identity/v3/OS-OAUTH1/consumers` | Lists consumers without secrets. Query filters and list limits are ignored. |
| `GET /identity/v3/OS-OAUTH1/consumers/{id}` | Reads one consumer without its secret. |
| `PATCH /identity/v3/OS-OAUTH1/consumers/{id}` | Merges supplied attributes and returns `200`, without a secret. |
| `DELETE /identity/v3/OS-OAUTH1/consumers/{id}` | Deletes a consumer and returns `204`, or `404` when absent. |

GET routes also support HEAD. Responses wrap one `consumer` or a
`consumers` collection. Each member includes `id`, nullable `description`
and `links.self`; only creation includes `secret`. Collection links contain
the request's self URL and null next/previous links. The create-generated
ID and secret are independent UUID4 values encoded as 32 hexadecimal
characters. Caller-supplied IDs and secrets are replaced on creation.

## Values and update ordering

The request wrapper is `consumer`. Description accepts a string or null;
omission creates a null description, and PATCH omission preserves it.
The backend limits descriptions to 64 Unicode characters. A longer value
returns `400` without publishing the new consumer or update.

Additional JSON attributes are retained and merged on PATCH. A literal
top-level `extra` field is discarded by the native model conversion.
Top-level attribute names replace `:` and `-` with `_`; nested keys retain
their spelling. Create performs this normalization before schema
validation. PATCH validates the original object first, then normalizes it
and checks the ID.

An empty create object is allowed. Empty PATCH returns `400`. Supplying
any `secret` key in PATCH, including null, returns `400` before target
lookup. A non-null ID must equal the URL ID; a mismatch returns `400`
before lookup. A null or matching ID is accepted and leaves the stored ID
unchanged. Missing consumers otherwise return `404` with
`Consumer not found`.

The common [JSON precheck](identity.md#request-bodies) rejects malformed or
non-object bodies and unsupported media types before policy enforcement.
A zero-byte create body skips that check and can create a default consumer.
Within a valid object, policy enforcement precedes legacy member extraction
and normalization.

Caller-provided `links` objects retain other keys while the server
overwrites `self`. A non-object `links` value triggers a response-wrapping
type error (`400`) after the write is stored. That error does not imply
rollback. For a known consumer ID, PATCH `links` to an object to repair the
stored record. Reset removes all runtime consumers.

## Policies and scope

Keystone's default policies allow project/system administrators to write,
and administrators or system readers to list and read. Ordinary members,
domain-scoped tokens and unscoped tokens do not gain consumer access.
Reset removes runtime consumers and their secrets.

The [OAuth1 delegated authorization flow](identity-oauth1.md) uses these
registrations for signed request tokens, authorization and access tokens.
Deleting a consumer removes its request/access tokens and invalidates
Identity tokens backed by them.

## Contract sources

This resource group follows Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249`: [handlers], [schemas],
[manager], [SQL backend], [policies] and the [shared resource wrapper].
SDK and raw HTTP checks cover CRUD, generated values, secret suppression,
nullable and Unicode description bounds, arbitrary attributes,
normalization, policy and validation ordering, response failures and reset.
The `identity-oauth1-consumers` conformance scenario compares configured
targets; two in-process SandStack targets do not establish a
reference-cloud result.

[handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/os_oauth1.py#L104-L162
[schemas]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/oauth1/schema.py#L16-L33
[manager]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/oauth1/core.py#L134-L149
[SQL backend]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/oauth1/backends/sql.py#L108-L165
[policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/consumer.py
[shared resource wrapper]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L764-L785
