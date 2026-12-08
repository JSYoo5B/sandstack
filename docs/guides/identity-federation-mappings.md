# Federation mapping documents

Mapping APIs store and validate Federation attribute rules. They do not
execute rules, authenticate an external identity, create federated users,
or provision the projects and grants named in a document. Use an
[administrator token](identity.md#administrator-tokens) to write mappings.
Gophercloud v2.15.0 provides Federation mapping CRUD; option extensions can
include the `schema_version` field and newer rule properties.

| Request | Behavior |
| --- | --- |
| `PUT /identity/v3/OS-FEDERATION/mappings/{id}` | Creates a caller-named mapping and returns `201`; an existing ID returns `409`. |
| `GET /identity/v3/OS-FEDERATION/mappings` | Lists mappings, ignoring query filters and list limits. |
| `GET /identity/v3/OS-FEDERATION/mappings/{id}` | Reads a mapping or returns `404`. |
| `PATCH /identity/v3/OS-FEDERATION/mappings/{id}` | Replaces the rules and schema version and returns `200`. |
| `DELETE /identity/v3/OS-FEDERATION/mappings/{id}` | Removes a mapping and returns `204`, or `404` when absent. |

GET routes also support HEAD. Responses contain a `mapping` or `mappings`
wrapper. Every mapping includes `id`, `rules`, `schema_version` and
`links.self`. Collection links contain the request's self URL and null
next/previous values. IDs occupy one decoded URL path segment and have a
64-Unicode-character storage bound; they need not be UUIDs. The native
wrapper preserves custom IDs as raw text in self links, including spaces
or literal percent escapes.

## Versions and replacement

All three pinned mapping schemas are supported:

| Version | Stored rule support |
| --- | --- |
| `1.0` | User, group, domain and project/role mappings and all remote condition forms. |
| `2.0` | Adds a domain object inside each local project. |
| `3.0` | Adds the local `projects_json` string field. |

For example, this version 3 document stores two remote attributes without
interpreting either placeholder:

```json
{
  "mapping": {
    "schema_version": "3.0",
    "rules": [{
      "local": [{
        "user": {"name": "{0}", "type": "ephemeral"},
        "projects_json": "{1}"
      }],
      "remote": [{"type": "HTTP_USER"}, {"type": "HTTP_PROJECTS"}]
    }]
  }
}
```

An omitted or falsey `schema_version` selects the baseline default `1.0`,
including on PATCH. PATCH requires a complete `rules` array and replaces
the old rules; it does not merge fields or preserve the old version. A
version 3 mapping patched without a version is validated as version 1.
Invalid replacement data leaves the old record unchanged. Configurable
global schema defaults are not exposed.

Top-level names replace `:` and `-` with `_` before version selection and
validation. Caller-supplied `id` and other extra top-level fields are
accepted by the schema but discarded by storage. Unsupported truthy
version strings, numbers or booleans take the native schema-registry error
path (`500`). A truthy list or object version produces `400`; falsey
values select the default first.

## Rule validation

`rules` is a nonempty array. Each rule requires `local` and `remote`, with
no additional keys. `local` is an array and can be empty; a local object
can also be empty. `remote` is a nonempty array whose entries contain a
string `type`, optionally with exactly one of `any_one_of`, `not_any_of`,
`blacklist` or `whitelist`. Condition arrays can be empty and retain
arbitrary JSON values. A boolean `regex` option is allowed only on a
condition-bearing entry. Regular expressions are not compiled by this
stored-data API.

User `type` values are `ephemeral` and `local`. Group selectors require
either an `id` or a `name` plus a domain object. Domain objects accept
`id`, `name`, both or neither. Project entries require a string `name` and
a `roles` array; that array can be empty, and each role entry requires a
string `name`. These strings have no added minimum-length constraint.
`projects_json` is stored as a string without parsing its contents.

Validation performs no role, group, project or domain existence lookup
and does not check placeholder substitution. All schema failures are
collected, sorted as in the pinned validator, and returned as newline
terminated messages in a `400` error. Validation precedes duplicate-ID
and update-target lookup. An invalid mapping object in PATCH can therefore
return `400` even when its target does not exist. Before policy and mapping
validation, the common [JSON precheck](identity.md#request-bodies) rejects
malformed or non-object bodies and unsupported media types. A zero-byte
body reaches the legacy empty-document handling and required-rule validation.

## Policies and state

Default policies allow administrators and system readers to list/read,
and project/system administrators to write. Ordinary members, domain
tokens and unscoped tokens are refused. Mappings have no project owner.
Deleting a mapping does not require protocol references to be removed;
the pinned protocol mapping reference is not a foreign key. Reset removes
all runtime mappings.

## Contract sources

This resource group follows Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249`: [handlers], [all three rule
schemas and validation], [SQL mapping model], [mapping storage],
[policies] and [default schema configuration].

SDK and raw HTTP checks cover complete CRUD, all three versions, nested
rule values, replacement/defaulting, policy and validation ordering,
custom IDs, self links and reset. The `identity-federation-mappings`
conformance scenario compares configured targets. Two in-process
SandStack targets do not establish a reference-cloud result.

[handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/os_federation.py#L298-L381
[all three rule schemas and validation]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/utils.py#L44-L287
[SQL mapping model]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/backends/sql.py#L140-L162
[mapping storage]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/backends/sql.py#L416-L455
[policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/mapping.py
[default schema configuration]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/conf/federation.py
