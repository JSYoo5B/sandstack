# Domain configuration documents

Domain configuration APIs store whitelisted `identity` and `ldap` options
as JSON. Obtain an [administrator token](identity.md#administrator-tokens)
to write them. Stored options do not change SandStack's authentication
driver, contact LDAP, or override its environment configuration.

| Request | Behavior |
| --- | --- |
| `PUT /identity/v3/domains/{id}/config` | Replaces the complete document; returns `201` for a new document or `200` for a replacement. |
| `GET /identity/v3/domains/{id}/config` | Reads the document without sensitive options. |
| `GET /identity/v3/domains/{id}/config/{group}` | Reads a supported group. |
| `GET /identity/v3/domains/{id}/config/{group}/{option}` | Reads a supported option. |
| `PATCH` on any of those three document paths | Merges supplied options and returns the complete readable document. |
| `DELETE` on any of those three document paths | Removes the document, group or option and returns `204`. |

GET routes support HEAD. Gophercloud v2.15.0 has no domain configuration
client; send these requests through an authenticated Identity HTTP client.

## Stored values and update shapes

The request and response wrapper is `config`. Root PUT and PATCH take
groups containing options:

```json
{"config":{"identity":{"driver":"ldap","list_limit":20},"ldap":{"url":"ldap://directory.example.test"}}}
```

Group PATCH also contains the group wrapper, for example
`{"config":{"identity":{"list_limit":30}}}` at `/config/identity`.
Option PATCH contains the option wrapper, for example
`{"config":{"list_limit":30}}` at `/config/identity/list_limit`.
Successful PATCH responses contain the entire readable configuration.

The `identity` whitelist contains `driver` and `list_limit`. The `ldap`
whitelist follows the pinned manager's options; the [manager source]
lists them. Option names are checked, but values do not undergo driver
validation or conversion to the types of their defaults. Strings, numbers,
booleans, lists, objects and null remain stored JSON values. Empty
documents, empty groups and unsupported groups or options return `403`.
The error names the [first invalid entry] in the order the body lists them.
A supported but absent document, group or option returns `404`.

Root PATCH can add options to an absent configuration. Group and option
PATCH require their target to exist. PUT replaces every previous option,
including sensitive ones. Deleting the root is idempotent; partial
deletion of an absent target returns `404`. Domain deletion and sandbox
reset remove stored configurations.

The pinned delete-option path checks the option's truthiness. A stored
false, zero, empty string, empty list, empty object or null therefore
returns `404` on option deletion and remains stored. Group or root
deletion can remove it. Partial deletion also uses the upstream internal
Python-style substitution against stored sensitive options before checking
truthiness. A readable string such as `%(password)s` with an empty stored
password can therefore return `404` on option deletion. Public reads retain
the literal string and never expose the substituted password.

## Sensitive options and policies

`ldap.password` is stored separately and never returned. Reading that
option returns `404`. A document containing only a password still exists:
PUT returns `{"config":{}}`, and a subsequent PUT replaces it with `200`.
PATCH can change stored state and then return `404` if no readable
configuration remains. A `404` from that path does not imply rollback.

Ordinary configuration and default reads require an administrator or a
system reader under Keystone's default policy. Writes require an
administrator with project or system scope. The common
[JSON precheck](identity.md#request-bodies) rejects malformed or non-object
bodies and unsupported media types before policy enforcement. After that
check, policy precedes write target lookup and interpretation of the
`config` member. A zero-byte body or empty configuration reaches the
legacy empty-document rejection (`403`). A truthy scalar in `config`
raises the upstream type-validation error (`400`).

`GET /identity/v3/domains/default/config/security_compliance` exposes only
`password_regex` and `password_regex_description`, initially null. Each
option also has an individual GET/HEAD path. The separate read policy
accepts valid authenticated tokens, including unscoped tokens. Other domains,
unsupported security options and security-compliance writes return `403`.

## Baseline defaults

The following GET/HEAD routes expose the pinned upstream configuration
defaults, excluding sensitive options:

- `/identity/v3/domains/config/default`
- `/identity/v3/domains/config/{group}/default`
- `/identity/v3/domains/config/{group}/{option}/default`

The full baseline includes `identity.driver: "sql"` and
`identity.list_limit: null`, along with the whitelisted LDAP defaults and
their original JSON types. It does not reflect a separately configured
OpenStack deployment or settings stored through the document API.
Configurable global Keystone defaults, additional whitelist or sensitive-option
overrides, and runtime domain-driver loading are outside this resource group.

## Contract sources

This resource group follows Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249`: [handlers], [manager source],
[SQL backend], [policies], [identity defaults] and [LDAP defaults].
Raw HTTP checks cover stored documents, policy ordering, sensitive values
and the source-derived edge cases. The `identity-domain-config`
conformance scenario compares configured targets; comparisons between two
SandStack instances do not establish a reference-cloud result.

[handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/domains.py#L187-L350
[manager source]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/core.py#L1155
[first invalid entry]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/resource/core.py#L1246-L1256
[SQL backend]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/config_backends/sql.py
[policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/domain_config.py
[identity defaults]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/conf/identity.py
[LDAP defaults]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/conf/ldap.py
