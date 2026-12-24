# EC2 credentials in the Identity sandbox

[Identity sandbox](identity.md)

Use EC2 credentials to test a client that provisions an access and secret
pair for an S3- or EC2-compatible service. The client creates the pair with
its password-authenticated token, lists or reads it, and deletes it when it
is no longer needed. Credentials belong to the user they were created for
and live in memory for that server instance. Each [additional
user](identity.md#additional-identities) manages only their own
credentials; administrators may create, list, read, and delete any user's
EC2 credentials, and system readers may list and read them.

An administrator or service-role caller can exchange a signed EC2 request
for a project-scoped Identity token through
[`POST /identity/v3/ec2tokens`](identity-ec2-token-exchange.md). [S3 token validation](identity-s3-token-exchange.md) also accepts the pair
for signed S3 requests. The catalog advertises no EC2 or S3 service.

Behavior follows Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249`, the
latest upstream commit when this scenario was implemented, under the
default policy. See the [Keystone EC2 handlers] and the [Keystone EC2
policies].

## Create a credential

Use `ec2credentials.Create` in Gophercloud v2.15.0. It sends
`POST /identity/v3/users/{user_id}/credentials/OS-EC2` with
`{"tenant_id": "<project_id>"}`. Success returns `201` with a `credential`
object:

```json
{"credential": {
  "user_id": "3f6112f0567a4d82b94ecc2e7398cae1",
  "tenant_id": "b61cd510a075482f8b00e527107a6496",
  "access": "2a9d6b0c8f3e4c17a5d1e0f9b8c7d6e5",
  "secret": "7e1c3b5a9d8f4e2cb6a0d1f3e5c7b9a8",
  "trust_id": null,
  "links": {"self": "http://127.0.0.1:8080/identity/v3/users/3f6112f0567a4d82b94ecc2e7398cae1/credentials/OS-EC2/2a9d6b0c8f3e4c17a5d1e0f9b8c7d6e5"}
}}
```

`access` and `secret` are each a UUID4 in 32 hexadecimal digits, as
Keystone generates them, and SandStack draws them from an injected
generator. `trust_id` is always `null` because trust-scoped tokens are
refused.
The self link uses the credential's owner and its `access` value, which
also identifies the credential in the read and delete URLs. See the
[Keystone credential conversion] and the [Keystone EC2 self link].

Keystone's default policy, `role:member` and the owner of the new
credential, decides whether the request is allowed. Another user ID in the
path and an [unscoped token](identity-unscoped.md), which carries no role,
return `403` with `You are not authorized to perform the requested action:
identity:ec2_create_credential.` See the [Keystone EC2 policies] and the
[Keystone policy check strings].

After the policy check, Keystone looks up the project by ID. An unknown
`tenant_id` returns `404` with `Could not find project: <tenant_id>.`. A
missing or `null` `tenant_id`, or an empty body, returns `404` with
`Could not find project: None.`, as Keystone formats the missing value. A
body that is not a JSON object returns `400` with Keystone's `Expecting to
find valid JSON in request body.` validation message. See the [Keystone
create handler], the [Keystone JSON body check], and the [Keystone
not-found messages].

Keystone checks only that the project exists, not that the user has a role
on it, so SandStack also creates a credential for another fixture's
project. A domain ID is accepted as well, because the [Keystone project
lookup] also finds the project that acts as the domain. The role check
happens when the credential is exchanged for a token through [`ec2tokens`](identity-ec2-token-exchange.md). SandStack
returns `400` for a `tenant_id` that is not a string or `null`; Keystone
would pass such a value to its project lookup. Keystone's per-user
credential limit is unset by default, and SandStack applies none. See the
[Keystone credential limit].

## List, read, and delete credentials

Use `ec2credentials.List`, `ec2credentials.Get`, and
`ec2credentials.Delete`. `GET` and `HEAD` on the collection return `200`
with `credentials` in creation order and `links` with `self`, the request
URL including its query string, and `previous` and `next` set to `null`.
Another user ID returns `403` with the `identity:ec2_list_credentials`
action in the message. Unscoped tokens can list their user's credentials.
See the [Keystone collection links].

`GET` and `HEAD` on a credential return `200` with the same `credential`
object as the create response, including `secret`. `DELETE` returns `204`.
Keystone resolves the stored credential before it applies the policy, so:

- An unknown access value returns `404` with `Could not find credential:
  <id>.`, where the ID is the SHA-256 hex digest of the access value, the
  key Keystone stores the credential under.
- A credential that belongs to another user returns `403` with the
  `identity:ec2_get_credential` or `identity:ec2_delete_credential` action
  in the message.
- After the owner check, an unknown user ID in the path returns `404` with
  `Could not find user: <user_id>.`. Another existing user ID in the path
  still reads or deletes the token user's own credential.
- Deletion also requires the `member` role, so an unscoped token can read
  but not delete a credential.

- A credential stored through
  [`/identity/v3/credentials`](identity-credentials.md) with a type other
  than `ec2`, such as `EC2`, returns `401` with `The request you have made
  requires authentication.`, as Keystone's `EC2 access key not found.`
  error is reported.

EC2 credentials created through `/identity/v3/credentials` appear here with
the `access`, `secret`, and `trust_id` members of their blob. See the
[Keystone read and delete handlers], the [Keystone stored owner lookup],
and the [Keystone missing credential error].

## Delegated tokens

Keystone refuses every OS-EC2 request from a delegated token. In SandStack
a token issued from an [application
credential](identity-application-credentials.md), restricted or not, is
delegated and receives `403` with `You are not authorized to perform the
requested action: Delegated tokens cannot access credentials directly.`
A token from a [trust](identity-trusts.md) receives the same `403`. The
check follows the policy check, and on create and read also the project,
user, and credential checks. See the [Keystone delegation check] and the
[Keystone primary auth methods].

## Removal

Deleting a credential removes it at once. Deleting a user through
[`DELETE /identity/v3/users/{user_id}`](identity.md#projects-users-and-grants)
deletes its EC2 credentials, and deleting a project through
`DELETE /identity/v3/projects/{project_id}` deletes every EC2 credential
scoped to it, including those other users created, as Keystone does. [Reset](reset.md) removes all EC2
credentials. Token invalidation controls keep them. See the [Keystone user
deletion] and the [Keystone project deletion].

## Verification

Run `go test ./...`. The Gophercloud test creates credentials for the
token's project and another fixture's project, lists, reads, and deletes
them, and checks the `403` and `404` outcomes for other users, unknown
projects, and deleted credentials, and the reset. A second Gophercloud
test checks the removal of the credentials of a deleted user and
project. Raw HTTP tests check the field sets, `null` `trust_id`, self and
collection links, `HEAD`, every error status and message above, and the
delegated-token refusal against the pinned Keystone source. Application
and store tests use fixed key sequences to check generated values, the
ordering of the checks, generator failures, and removal by user and
project. These checks run against SandStack; no reference OpenStack
deployment was run for this scenario.

[Keystone project lookup]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/resource/backends/sql.py#L41-L49
[Keystone EC2 handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L435-L548
[Keystone EC2 policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/ec2_credential.py#L48-L102
[Keystone policy check strings]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/base.py#L51-L68
[Keystone credential conversion]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L52-L67
[Keystone EC2 self link]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L435-L452
[Keystone create handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L473-L503
[Keystone JSON body check]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/request_processing/json_body.py#L23-L82
[Keystone not-found messages]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/exception.py#L511-L545
[Keystone credential limit]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/credential/core.py#L90-L95
[Keystone collection links]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L728-L735
[Keystone read and delete handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L506-L548
[Keystone stored owner lookup]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L170-L179
[Keystone missing credential error]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/credential/backends/sql.py#L84-L88
[Keystone delegation check]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L98-L108
[Keystone primary auth methods]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/_shared/delegation.py#L23-L83
[Keystone user deletion]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py#L1407-L1424
[Keystone project deletion]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/core.py#L524-L537
