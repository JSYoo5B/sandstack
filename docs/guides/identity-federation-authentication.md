# Federated sign-in

The identity service can turn an external assertion into a local user,
groups, projects and grants. No HTTP route reaches this step. SandStack has
no authentication module that supplies assertions, and the `mapped` auth
method and `/identity_providers/{idp}/protocols/{protocol}/auth` are not
served, so no token is issued.

## Order and results

| Step | Failure |
| --- | --- |
| Find the identity provider and require it to be enabled. | `404`; `403` when disabled. |
| Find the protocol. When it has a `remote_id_attribute` and the provider has remote IDs, the assertion must carry an accepted value. | `404`; `401` without the attribute; `403` with another value. |
| Run the protocol's [mapping](identity-federation-mappings.md). | `404` for a missing mapping; `401` when no identity results. |
| Require every mapped group ID to exist, then resolve group names in their domains. | `500` for an unknown group ID; `404` for an unknown domain name. Unknown group names are ignored. |
| Complete the user from the mapped `id`, `name` or `REMOTE_USER` and the provider's domain. | `401` without an ID or a name. |
| Find or create the shadow user for the provider, protocol and percent-encoded ID, updating its display name and `email`. | `409` when the user ID is taken. |
| Record an expiring membership for every mapped group and remove the ones this provider no longer asserts. | None. |
| Check every mapped role, create missing projects and grant the roles. | `404` for an unknown role; `403` for a domain role of another domain. |

A mapping for a `local` user instead looks up an existing user by ID, or by
name and domain, and returns it without creating or changing anything: `400`
when the mapping names neither, or names a user without a domain; `401` when
the user or domain is missing or disabled.

A shadow user has no local name. It does not count toward the name uniqueness
of its domain, cannot be selected by name and domain for password
authentication, and matches a user list `name` filter by its display name.

With mapping schema `3.0`, direct project roles of the user that the mapping
no longer names are removed. Earlier schemas only add roles. Changes made
before a later failure remain.

## Expiring memberships

A membership from a mapping lasts `authorization_ttl` minutes of the identity
provider from the latest sign-in. An unset or zero value means the default of
`0`, so the membership is never active. A user has one expiring membership per
group; another sign-in refreshes it.

| While active | Behavior |
| --- | --- |
| `GET /identity/v3/users/{user_id}/groups` | Lists the group again after direct memberships, with `membership_expires_at` such as `2026-12-08T01:00:00.000000`. The `name` filter does not apply to these entries. |
| `HEAD /identity/v3/groups/{group_id}/users/{user_id}` | Returns `204`. |
| Effective roles of the user | Include the roles of the group. |
| `GET /identity/v3/groups/{group_id}/users`, and membership removal | Ignore expiring memberships. |

## Contract sources

This step follows Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249`:
[mapped auth plugin], [mapping application], [shadow users],
[membership expiry] and [group queries].

[mapped auth plugin]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/plugins/mapped.py
[mapping application]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/utils.py#L335-L440
[shadow users]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py#L1731-L1830
[membership expiry]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/backends/sql_model.py#L467-L493
[group queries]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/backends/sql.py#L374-L452
