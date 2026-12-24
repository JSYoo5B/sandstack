# Change a fixture user's password

Use `POST /identity/v3/users/{user_id}/password` to change an existing
[fixture](identity.md#additional-identities). Gophercloud v2.15.0
provides `users.ChangePassword`.

```go
err := users.ChangePassword(ctx, client, userID, users.ChangePasswordOpts{
    OriginalPassword: currentPassword,
    Password: newPassword,
}).ExtractErr()
```

The URL decodes the user ID path segment once. Escaping an unreserved
character selects the same user; a double-escaped ID fails the password
proof with `401`. Password strings remain literal, including `%2F` and
`+`, and are not URL-decoded.

The request body contains exactly two string fields inside `user`.

```json
{"user":{"original_password":"<current_password>","password":"<new_password>"}}
```

The existing password is the proof required by this endpoint. A token is
optional. Supplying an invalid token, another user's token, or a restricted
application credential token does not replace the password proof. The
common [JSON precheck](identity.md#request-bodies) rejects malformed or
non-object bodies and unsupported media types before the password proof.
The endpoint ignores extra fields outside the `user` object and query
parameters. See [Keystone password change handler].

Success returns `204` with an empty body. All previously issued tokens for
that user become invalid, including application credential tokens and
metadata retained for expired-token inspection. Other users' sessions remain
valid. The user's application credential objects remain usable for new
authentication. Authenticate with the new password before using the user's
other Identity operations. See [Keystone password change lifecycle].

As in Keystone, revocation times are whole seconds: a token issued later in
the same second as the change is returned with `201` but refused when used.
Authenticate again from the next second.

Changing to the same password also invalidates the user's old tokens. The
password update, token invalidation, and concurrent password authentication
are serialized. A successful authentication using the old password cannot
leave a live token after the change completes. [Resetting the
sandbox](reset.md) restores the primary fixture's original password,
discards identities created through the Identity API, and clears tokens and
application credentials.

## Default password behavior

This flow follows Keystone's default `strict_password_check=false` and
`password_hash_algorithm=bcrypt`. Initial and changed fixture passwords use
the same input equivalence. BCrypt uses at most the first 72 UTF-8 bytes,
including a partial multibyte character at the boundary. Shorter inputs use
the algorithm's terminal-NUL and cyclic key behavior. For example, the empty
password and a single NUL byte are equivalent, as are `"abc"` and
`"abc\u0000abc"` in JSON. See [Keystone password processing] and
[BCrypt effective key].

Empty strings, whitespace, control characters, and changing to the existing
password are accepted under these defaults. Password history, minimum age,
and an optional deployment-specific regular expression are outside this
fixture's password policy. See [Keystone password change schema] and
[Keystone default password configuration].

An explicit empty password in a token request is valid when the fixture's
current password is empty. Omitting that field, or sending null, remains an
invalid authentication request. SandStack compares the effective keys in
memory and stores disposable fixture credential state. Password changes are
lost on reset or process restart.

## Errors

| Condition | Response |
| --- | --- |
| Wrong original password or unknown user ID | `401` with `The request you have made requires authentication.`, as Keystone renders its security errors without detail. |
| `user` not an object, or missing, null, non-string or extra fields inside it | `400` with the first `jsonschema` error of Keystone's password change schema. A missing `user` is read as `{}`. |
| Request body larger than 114,688 bytes | `413`, as for [every Identity request](requests.md#request-body-size). |
| Disabled user or `lock_password` option | See [Users](identity-users.md#change-a-password). |

Failures preserve the password and existing tokens. Validation errors quote the
schema and the rejected value, which can include a submitted password, as
[Keystone's validator](https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/validation/validators.py#L103-L123)
does. Unsupported methods return `405` on this path.
`GET` and `HEAD` answer [as Keystone does](https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L360-L364)
with `Allow: POST`, as they do on the request-token, access-token and SAML
assertion URLs.

## Verification

Encoded password paths, validation, and token invalidation were verified
at Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249`, the latest upstream
commit at verification. Password hashing retains its recorded baseline.
Run `go test ./...`. Gophercloud and raw HTTP tests cover changing,
reauthentication, revocation, credential reuse, other users,
reset, empty passwords, byte truncation, and rejected requests. Application
and store race tests cover concurrent authentication and removal of retained
user tokens. The bcrypt compatibility cases also follow pyca/bcrypt 5.0.0
and the pinned effective-key processing above. Encoded-path tests cover
SDK password changes, literal password authentication, invalidation of
previous user tokens, preservation of other users' sessions, and raw
requests with and without tokens. Rejected proofs and double-escaped IDs
leave password and session state unchanged. No reference OpenStack
deployment was observed.

[Keystone password change handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L360-L382
[Keystone password change lifecycle]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py#L1690-L1722
[Keystone password processing]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/password_hashing.py#L83-L119
[BCrypt effective key]: https://docs.rs/crate/bcrypt/0.17.1/source/src/lib.rs#119-134
[Keystone password change schema]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/schema.py#L395-L415
[Keystone default password configuration]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/conf/security_compliance.py
