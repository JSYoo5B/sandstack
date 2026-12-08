# Federation service providers

Service providers store Federation endpoint metadata. They are separate from
[identity providers](identity-federation-providers.md) and have no domain or
mapping reference. Enabled providers appear in token discovery responses.
SandStack does not execute SAML exchanges, generate assertions, or fetch the
configured URLs.

| Request | Behavior |
| --- | --- |
| `PUT /identity/v3/OS-FEDERATION/service_providers/{id}` | Creates a caller-named provider and returns `201`, or `409` for an existing ID. |
| `GET /identity/v3/OS-FEDERATION/service_providers` | Lists providers with `id`, `enabled`, and list limits. |
| `GET /identity/v3/OS-FEDERATION/service_providers/{id}` | Reads a provider or returns `404`. |
| `PATCH /identity/v3/OS-FEDERATION/service_providers/{id}` | Merges supplied mutable fields and returns `200`. |
| `DELETE /identity/v3/OS-FEDERATION/service_providers/{id}` | Removes a provider and returns `204`, or `404` when absent. |

GET routes support HEAD. Writes require a project/system administrator;
administrators and system readers can read and list. Other tokens cannot
manage these records. Schema validation precedes policy and target lookup.
Use an [administrator token](identity.md#administrator-tokens) to write them.

## Stored fields

Creation requires `service_provider.auth_url` and `service_provider.sp_url`:

```json
{"service_provider": {
  "auth_url": "https://sp.example.org/auth",
  "sp_url": "https://sp.example.org/saml",
  "enabled": true
}}
```

URL validation uses the pinned string schema: at most 225 Unicode characters
and the pattern `^[a-zA-Z0-9+.-]+:.+`. It does not perform a network request or
require HTTP(S). Defaults are `enabled: false`, `description: null`, and
`relay_state_prefix: "ss:mem:"`. Description is an unbounded nullable string.
The relay prefix is a string with a 256-character storage bound; null passes
the request schema but follows the native non-null storage failure (`500`).
Use actual JSON booleans for enabled: schema-accepted boolean strings also
follow the SQL Boolean binding error path (`500`).

PATCH requires a nonempty `service_provider` object, preserves omitted fields,
and clears description when supplied as null. Unknown fields and body IDs
are rejected. Storage failures leave the existing record unchanged. IDs
occupy one decoded path segment, have a 64-Unicode-character storage bound,
and retain raw text in self links. Responses include all stored fields and
`links.self`, under a `service_provider` or `service_providers` wrapper.
Reset discards all runtime service providers.

Lists use the same first-value query validation, repeated filters, limits,
truncation and ignored-marker behavior as [identity provider lists](identity-federation-providers.md#provider-lists).
There is no project ownership or domain cascade.

## Token discovery

Whenever at least one provider is enabled, token issue and validation responses
include `token.service_providers`. Each entry contains exactly `id`, `auth_url`
and `sp_url`. This global discovery is available to ordinary members and
unscoped tokens and is included with `nocatalog`; it does not grant access to
the provider management API. The key is omitted when no providers are enabled.

The list reflects current stored data when rendering the response. Enabling,
updating, disabling or deleting a provider therefore changes validation of
already-issued tokens as well as newly issued responses. These operations do
not revoke tokens. No order is promised for discovery entries.

## Contract sources

This unit follows Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249`:
[handlers], [schemas], [SQL storage], [policies], [token rendering], and
[enabled-provider projection].

Raw HTTP checks cover CRUD, defaults, validation and policy ordering, failed
updates, reset and live token discovery. Authentication uses Gophercloud;
its pinned Federation package has no service-provider CRUD client. The
`identity-federation-service-providers` conformance scenario compares configured
targets; comparing two in-process SandStack targets does not establish a
reference-cloud result.

[handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/os_federation.py#L389-L495
[schemas]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/schema.py#L55-L160
[SQL storage]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/backends/sql.py#L165-L197
[policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/service_provider.py
[token rendering]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/render_token.py#L105-L107
[enabled-provider projection]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/core.py#L131-L167
