# Stored federated identities

The existing [user APIs](identity-users.md) can link a local user to stored
[identity providers and protocols](identity-federation-providers.md).
This stores associations; it does not authenticate an external identity,
execute a mapping, or create a SAML assertion. A linked local user still
authenticates normally by password, and its password-issued token does not
acquire a `user.OS-FEDERATION` section.

## Create and replace associations

POST `/identity/v3/users` and PATCH `/identity/v3/users/{id}` accept:

```json
{"user": {
  "name": "alice",
  "federated": [{
    "idp_id": "example-provider",
    "protocols": [{"protocol_id": "saml2", "unique_id": "remote-alice"}]
  }]
}}
```

Each entry requires `idp_id` and a nonempty `protocols` array. Each protocol
requires string `protocol_id` and `unique_id`. All referenced providers and
protocols are checked before user or association writes. A missing reference
returns `400`; disabled providers still permit stored associations.

The tuple `(idp_id, protocol_id, unique_id)` is globally unique. The same
remote user cannot belong to two local users. Empty unique IDs are valid;
the SQL storage bound is 255 Unicode characters. No uniqueness rule is added
for a user's provider/protocol pair, so that pair can have several unique IDs.

A nonempty PATCH list replaces all old associations. Omitting `federated`
or supplying an empty list preserves them. POST and nonempty PATCH responses
echo the submitted arrays, including extra nested keys. GET and empty/omitted
PATCH responses reconstruct canonical groups by provider, retaining only
`idp_id`, `protocol_id`, and `unique_id`. They omit `federated` when no
associations remain. User collection entries omit `federated`.

Gophercloud's standard user decoder reads the explicit `extra` object in a
PATCH response, which can hide its top-level `federated` field. Use the update
result's raw body or a dedicated extraction struct to inspect that field;
ordinary GET decoding exposes the canonical association document.

## Partial failures and lifecycle

The pinned manager uses separate backend transactions. User creation commits
before associations are inserted one at a time. If a later tuple conflicts
(`409`) or exceeds its storage length (`400`), the user and preceding
associations remain. A failed POST can therefore leave a user discoverable by
name even though it did not return a successful user body.

Replacement validates all references, deletes old associations, updates the
user, and then inserts each new association. A failure after deletion retains
the completed steps. For example, a duplicate final tuple can leave changed
user fields and only the preceding new associations. A conflicting local
rename can leave the old user fields with its old associations removed.
Post-success token revocation runs only after every association write succeeds.

The SQL user model also distinguishes the local name from association display
names. While links remain, an ordinary name PATCH updates the first linked
display name and preserves the local name returned by GET. A nonempty
replacement removes those links before the user update, allowing the local
name to change. Avoid treating an empty list as a request to unlink a user.
The SQL relationship does not promise which association is first across
database backends.

Deleting a user removes its associations. Deleting a provider or protocol
removes matching associations and preserves the linked local user. A shadow
user created by federated authentication that loses its last association is
deleted with its memberships and grants, as [Keystone orphan cleanup] does.
Reset
discards all runtime users and associations.

## List filters

`idp_id`, `protocol_id`, and `unique_id` filters combine on the same stored
association row. Comparator suffixes on these fields still use equality in
the native shadow backend. A name-only query combines local and shadow
results without deduplication, so a linked local user can appear twice.
The shadow name filter compares the stored association display name.

The manager branches on the first name or federation filter in request
order. Putting a federation filter before `name` selects the shadow path;
putting `name` first leaves an unsatisfied federation hint that can discard
the returned dictionaries. Keep query order when reproducing this source
behavior rather than sorting filter keys.

The pure federation branch ignores markers, including nonexistent ones.
Its SQL limit applies to joined association rows before duplicate user
identities are collapsed. A user with several matching links can therefore
fill a limit and produce fewer user entries than the limit, with truncation
still reported. The ordinary local-user branch retains its ID-based paging
and marker validation.
On the combined name path, a local truncation flag can preserve both branch
results without a final slice: `name=alice&limit=1` can return two copies
of the same linked user with `truncated: true`.

Password-expiry filtering also differs between branches. On the pure shadow
path the translated expiry hint reaches controller filtering and returns
`500` when matching association candidates exist. An empty candidate set
still succeeds. On the name-first combined path the local branch filters
expiry, while the shadow branch contributes rows without that expiry filter.

## Contract sources

This unit follows Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249`:
[user handlers], [association orchestration], [replacement orchestration],
[shadow storage and filters], [canonical grouping], and [SQL model].

Gophercloud user CRUD with request extensions exercises association writes;
raw HTTP checks cover response shapes, errors, partial state, filtering and
cleanup. The `identity-user-federation` conformance scenario compares
configured targets. Two in-process SandStack targets do not establish a
reference-cloud result.

[user handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py
[association orchestration]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py#L1095-L1149
[replacement orchestration]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/core.py#L1314-L1339
[shadow storage and filters]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/shadow_backends/sql.py#L53-L127
[canonical grouping]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/shadow_backends/base.py#L20-L45
[SQL model]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/identity/backends/sql_model.py
[Keystone orphan cleanup]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/backends/sql.py#L248-L300
