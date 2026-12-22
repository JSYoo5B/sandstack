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
| Check every mapped role, create missing projects and grant the roles. | `404` for an unknown role; `403` for a domain role of another domain. |

A shadow user has no local name. It does not count toward the name uniqueness
of its domain, cannot be selected by name and domain for password
authentication, and matches a user list `name` filter by its display name.

With mapping schema `3.0`, direct project roles of the user that the mapping
no longer names are removed. Earlier schemas only add roles. Changes made
before a later failure remain.

## Differences

- Mapped group IDs are returned but no expiring group membership is stored,
  so `authorization_ttl` has no effect.
- A mapping for a `local` user ends in `500`; local users are not resolved.

## Contract sources

This step follows Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249`:
[mapped auth plugin], [mapping application] and [shadow users].

[mapped auth plugin]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/plugins/mapped.py
[mapping application]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/utils.py#L335-L440
[shadow users]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py#L1731-L1830
