# Federation identity providers and protocols

Identity providers associate remote identifiers with stored domains.
Nested protocols associate a provider with a [mapping document](identity-federation-mappings.md).
These APIs store metadata; they do not execute SAML or OpenID Connect flows,
authenticate external users, or apply `authorization_ttl` to group membership.
Use an [administrator token](identity.md#administrator-tokens) for writes.

| Request | Behavior |
| --- | --- |
| `PUT /identity/v3/OS-FEDERATION/identity_providers/{id}` | Creates a caller-named provider and returns `201`. |
| `GET /identity/v3/OS-FEDERATION/identity_providers` | Lists providers with `id`, `enabled`, and list limits. |
| `GET`, `PATCH`, `DELETE /identity/v3/OS-FEDERATION/identity_providers/{id}` | Reads, updates, or removes a provider; deletion returns `204`. |
| `PUT /identity/v3/OS-FEDERATION/identity_providers/{id}/protocols/{protocol}` | Creates a protocol referencing an existing mapping and returns `201`. |
| `GET /identity/v3/OS-FEDERATION/identity_providers/{id}/protocols` | Lists stored protocols, ignoring query filters and limits. |
| `GET`, `PATCH`, `DELETE /identity/v3/OS-FEDERATION/identity_providers/{id}/protocols/{protocol}` | Reads, updates, or removes a protocol. |

GET routes support HEAD. Default policies allow project/system administrators
to write and administrators or system readers to read. Members, domain-scoped
tokens and unscoped tokens cannot manage these resources. Duplicate IDs and
remote identifiers return `409`; absent member resources return `404`.
Listing protocols for an absent provider returns an empty collection.

## Provider fields and domain ownership

Create requests use an `identity_provider` object, though an empty root `{}`
also creates a provider with defaults. For example:

```json
{"identity_provider": {
  "domain_id": "default",
  "enabled": true,
  "description": "Example identity provider",
  "remote_ids": ["https://idp.example.org"],
  "authorization_ttl": 3600
}}
```

Omitting `domain_id`, or setting it to null, creates an enabled domain whose
name and ID are the same generated UUID4 hex value. An explicit domain must
exist but can be disabled. Provider defaults are `enabled: false`, null
description and TTL, and an empty remote-ID array. Description is an unbounded
nullable string. TTL is a nullable nonnegative integer with no API schema
maximum. A value above 9223372036854775807 returns `500`, because no database
stores it. MySQL and PostgreSQL already refuse one above 2147483647, which
SQLite and SandStack store.

Remote IDs are globally unique strings of at most 255 Unicode characters;
empty strings are valid. Duplicate entries in one request return `400`.
Creation and update responses retain supplied ordering; later reads and lists
sort remote IDs. Null clears the array. PATCH requires at least one mutable
field and cannot change `domain_id`. Null also clears description and TTL.

Use JSON booleans for `enabled`. The pinned schema also accepts its declared
boolean string spellings, but SQL Boolean binding rejects those strings, so
they follow the native `500` path. Failed creates that reach this binding
step, or exceed the 64-character ID storage bound, retain an automatically
created domain. Conflicts clean up the newly generated domain. Failed updates
preserve the existing record.

Deleting a provider removes its remote IDs and protocols but retains its
domain. Deleting an associated domain removes its providers and protocols.
Disabled providers and domains still permit metadata operations. Reset removes
runtime records. IDs occupy one decoded path segment and have a 64-Unicode-
character storage bound. Self links preserve their raw text. Only provider
list entries add a `protocols` link; member responses carry `self` alone.

## Protocol references and response shapes

PUT requires `protocol.mapping_id`, a nonempty string of at most 64 characters.
An optional `remote_id_attribute` is a nullable string of at most 64 characters.
PATCH accepts an empty string for that attribute but rejects null. The native
update manager reads `mapping_id` unconditionally: an attribute-only PATCH
passes schema validation and then returns `500`.

Mapping existence is checked before provider/protocol lookup. A missing
mapping therefore returns `400` even for an absent provider. Deleting a mapping
does not remove protocols that reference it; those protocols remain readable.
Later updates must reference an existing mapping.

Member responses contain only `id`, `mapping_id`, and `links`. Collection
entries additionally contain `idp_id` and nullable `remote_id_attribute`.
The pinned wrapper produces protocol self links at
`/identity/v3/protocols/{protocol}` and related provider links at
`/identity/v3/{id}`; these links retain the native shape even though the
operation routes are nested under `OS-FEDERATION`.

## Provider lists

The first `enabled` query value is schema-validated. Repeated equality
filters are combined with AND; later unrecognized enabled values use the
native boolean conversion default of true. Exact ID bounds count Unicode
characters. String comparisons use the shared Identity filter forms.
Case-sensitive contains on a Boolean candidate returns `400`, while starts/
ends comparisons return `500`. Case-insensitive Boolean SQL comparisons vary
with database coercion and are not a portable compatibility guarantee.

The first `limit` value is parsed as a Python-style integer and capped at
1000. An empty value means no limit. Malformed and negative limits return
`500` in this memory profile; negative SQL limits are backend-dependent.
Only an actual cutoff adds `truncated: true`. Limit zero can produce an empty
truncated collection without a next link. Markers are retained in links but
ignored by storage, so following a next link can repeat the same first page.
The self link retains the original query; next links retain the first value
of each query key and replace marker and limit.

## Contract sources

This resource group follows Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249`: [handlers], [schemas],
[manager], [SQL storage], [provider policies], and [protocol policies].

Raw HTTP checks cover provider/protocol CRUD, domain lifecycle, schema/policy
ordering, response shapes and lookup precedence. Gophercloud creates the
domain and mapping prerequisites; its pinned Federation package does not
provide provider/protocol CRUD. The `identity-federation-providers`
conformance scenario compares configured targets. Two in-process SandStack
targets do not establish a reference-cloud result.

[handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/os_federation.py
[schemas]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/schema.py
[manager]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/core.py
[SQL storage]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/backends/sql.py
[provider policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/identity_provider.py
[protocol policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/protocol.py
