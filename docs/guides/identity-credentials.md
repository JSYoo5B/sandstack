# Credentials in the Identity sandbox

[Identity sandbox](identity.md)

Use `/identity/v3/credentials` to test a client that stores credential
blobs, such as `cert`, `totp`, or `ec2` credentials, for a user. Credentials
live in memory for that server instance. Behavior follows Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249` under the default policy. See the
[Keystone credential handlers], the [Keystone credential schema], and the
[Keystone credential policies].

| Request | Success | Gophercloud v2.15.0 |
| --- | --- | --- |
| `POST /identity/v3/credentials` | `201` with `credential` | `credentials.Create` |
| `GET /identity/v3/credentials` | `200` with `credentials` and collection `links` | `credentials.List` |
| `GET /identity/v3/credentials/{credential_id}` | `200` with `credential` | `credentials.Get` |
| `PATCH /identity/v3/credentials/{credential_id}` | `200` with `credential` | `credentials.Update` |
| `DELETE /identity/v3/credentials/{credential_id}` | `204` | `credentials.Delete` |

`GET` routes also accept `HEAD`. A credential has `id`, `user_id`,
`project_id` (`null` when unset, `""` when sent as `""`), `type`, `blob`, `links`, and any other
members sent on create, with `:` and `-` in their names replaced by `_`.

## Create and update

`blob`, `type`, and `user_id` are required, and type `ec2` also requires
`project_id`; schema errors return `400` with Keystone's validation
message. The caller must be an administrator or the credential's user;
otherwise `403` names `identity:create_credential`. A credential of any
other type gets a generated ID; a client `id` is ignored.

For a type that equals `ec2` ignoring case, the blob must be a JSON object
with a non-null `access`. Otherwise `400` returns `Invalid blob in
credential`, or `Expecting to find blob in credential.` or `Expecting to
find access in credential.` with Keystone's validation suffix. The ID is the
SHA-256 hex digest of `access`, `trust_id`, `app_cred_id`, and
`access_token_id` are removed from the blob, and the blob is stored as
Python's `json.dumps` writes it, such as `{"access": "a", "secret": "s"}`.
A second credential with the same access key returns `409` with
`Conflict occurred attempting to store credential - Duplicate entry found
with ID {id}.`.

`PATCH` accepts only `{"credential": {"blob": "..."}}`; other members return
`400`. For an EC2 credential the new blob is checked as above, and changing
`trust_id`, `app_cred_id`, `access_token_id`, or `access_id` returns `400`
with `{key} can not be updated for credential`. The ID stays the same when
`access` changes. For any other type, an empty `blob` returns `500` with
`An unexpected error prevented the server from fulfilling your request.` and
is stored all the same, because [Keystone's update] fails after its write.

## Reads, lists, and policy

Administrators and system readers read any credential; other users read,
update, and delete only their own. An unknown ID returns `403` to a
non-administrator, because Keystone checks the policy before existence, and
`404` with `Could not find credential: {id}.` to an administrator. Lists
apply exact `user_id` and `type` filters and their `__contains`,
`__startswith`, `__endswith`, and `__i` forms, and keep only the credentials the
caller may read.

Tokens from trusts and application credentials receive `403` with `You are
not authorized to perform the requested action: Delegated tokens cannot
access credentials directly.` and list no credentials. Deleting a user or
a project deletes its credentials.

EC2 credentials stored here are also served by the
[EC2 credential routes](identity-ec2-credentials.md).

## List limits

`GET /identity/v3/credentials` applies `limit` as described in
[List limits](identity-catalog.md#list-limits).

## Verification

Run `go test ./...`. Application tests cover generic and EC2 creation, blob
validation and normalization, conflicts, policy on reads and lists,
updates with protected EC2 keys, delegated-token refusal, administrator
EC2 routes, other-type EC2 lookups, and user deletion. Raw HTTP tests check
the body shape and error messages, and a Gophercloud test creates, updates,
lists, reads, and deletes credentials. The `identity-credentials-admin`
scenario in the [conformance harness](../contributing/conformance.md)
creates a run-named domain and has run only with SandStack on both sides.
These checks follow the Keystone source; no reference OpenStack deployment
was run for this unit.

[Keystone's update]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/credential/core.py#L146-L183
[Keystone credential handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/credentials.py
[Keystone credential schema]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/credential/schema.py
[Keystone credential policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/credential.py
