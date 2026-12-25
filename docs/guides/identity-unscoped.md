# Discover a project from an unscoped token

Authenticate with a [fixture](identity.md) without selecting a
project. The user has no default project attribute, so Keystone's default
scoping behavior produces an unscoped token. Use the Identity endpoint to
discover the user's project, then exchange the token for that scope. See
[Keystone default scoping].

Gophercloud v2.15.0 supports this bootstrap flow.

```go
unscoped, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
    IdentityEndpoint: identityURL,
    Username: username,
    Password: password,
    DomainName: "Default",
})
identity, err := openstack.NewIdentityV3(unscoped, gophercloud.EndpointOpts{})
pages, err := projects.ListAvailable(identity).AllPages(ctx)
available, err := projects.ExtractProjects(pages)
```

Each fixture discovers its own project. Select its ID and request
the scope explicitly.

```go
scoped, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
    IdentityEndpoint: identityURL,
    TokenID: unscoped.Token(),
    Scope: &gophercloud.AuthScope{ProjectID: available[0].ID},
})
network, err := openstack.NewNetworkV2(scoped, gophercloud.EndpointOpts{
    Region: "RegionOne",
})
```

Use empty endpoint options for the initial Identity client. It uses the
known Identity base URL. The scoped token supplies the catalog used by
normal service discovery. [Token proof authentication](identity-token-auth.md)
preserves the original expiry and audit root through the exchange.

## Request and response modes

For password or token proof authentication, omit `scope`, send
`"scope":"unscoped"`, or use the legacy `"scope":{"unscoped":{}}` form.
An explicit `null` scope returns `400`. A project selector continues to
request that project scope. Fixture users hold no domain or system role, so
a domain, system, or trust scope returns `401`; see
[Domain, system, and trust scopes](identity.md#domain-system-and-trust-scopes). See [Keystone scope schema] and
[Keystone scope normalization].

An unscoped response includes the ID header, audit IDs, methods, user,
issuance time, and expiry for its authentication flow.
`project`, `roles`, `is_domain`, and `catalog` are omitted, including when
`nocatalog` is absent. Token proof can also create an unscoped descendant
from a scoped token, with a new own audit ID, the chain root's audit ID,
and inherited expiry.
See [Keystone token renderer].

## Identity operations

A live unscoped token authenticates its user. It can read that user's details,
list the user's available projects, inspect and revoke same-user tokens, and
list available domain scopes, which is `[]` for these fixtures. Other user
IDs receive the same ownership errors as scoped callers. A project or domain
detail read requires the relevant scope.

`GET` and `HEAD /identity/v3/auth/catalog` return `403` with
`You are not authorized to perform the requested action.`, because
Keystone renders its security errors without detail. See
[Keystone catalog scope check].

An owning unscoped caller can create, list, read, and delete application
credentials. Creation records `project_id: null` and an empty `roles` array
from that token. A request for the fixture member role returns `400` because
the caller has no token roles to delegate. Authentication with this
credential produces another unscoped token, subject to the normal restricted
credential rules. Token proof exchange using an application credential token
returns `403`. See [Keystone application credential creation] and
[Keystone nullable credential project].

## Resource API scope

The Compute, Image, and Block Storage services accept a live unscoped token
and apply their policies to a caller with no project and no role. Most
requests return `403`, or `404` for one image or server group. A URL with a
project ID returns `400`, because it does not match the token. An expired,
revoked, or unknown token returns `401`. The service guides list what such a
token reads: [Compute](compute-policy.md#unscoped-tokens),
[Image](image-policy.md#domain--and-system-scoped-tokens), and
[Block Storage](volume-policy.md#domain--and-system-scoped-tokens). See also
[flavor discovery](compute.md#list-flavor-summaries-before-selecting-a-project).

Neutron permits external resource discovery with a valid unscoped token.
When the versioned Networking endpoint is known, use a Gophercloud service
client directly. For the default sandbox, `networkEndpoint` is
`http://127.0.0.1:8080/network/v2.0/`.

```go
networkRead := &gophercloud.ServiceClient{
    ProviderClient: unscoped,
    Endpoint: networkEndpoint,
}
isExternal := true
networkPages, err := networks.List(networkRead, external.ListOptsExt{
    ListOptsBuilder: networks.ListOpts{},
    External: &isExternal,
}).AllPages(ctx)
discovered, err := networks.ExtractNetworks(networkPages)
```

| Neutron read | Unscoped result |
| --- | --- |
| Network and subnet lists | `200`, containing external resources and those shared with all projects. |
| External network or subnet detail | `200`. |
| Private or missing network/subnet detail | `404`. |
| Network/subnet tag list or confirmation | `200`/`204` when shared with all projects; otherwise `403`, also for external resources. A missing resource follows the existing tag endpoint's `500` behavior. |
| Port, router, and floating IP lists | `200`, empty. |
| Extension list and known alias | `200`. An unknown alias returns `404`. |

A domain-scoped or system-scoped token
[reads no network or subnet](network-policy.md#tokens-without-a-project).

Neutron applies its [rules for a caller without a project](network-policy.md#unscoped-tokens)
to every other read and write. The sandbox models an external network and
subnet. See [Neutron network read policy], [Neutron subnet read policy], and
[Neutron external visibility]. The [tag guide](network-tags.md) and
[extension guide](network-extensions.md) describe their response bodies.

Network detail faults apply to authorized external reads. An unscoped
external detail request consumes its one-shot failure and can observe its
retained snapshot. A private detail request returns `404` and leaves its
pending fault in place for an authorized project-scoped read.

## Verification

This flow follows Keystone
`ffeba71ada0492f95c0e370b65d324005130000b`, verified as the latest upstream
commit when it was added. Run `go test ./...`. Gophercloud tests exercise
the normal unscoped bootstrap, project discovery, token exchange, and service
catalog use. Raw HTTP checks cover scope forms, omitted fields, Identity
operations, catalog refusal, nullable application credentials, and the
resource policies, public Neutron discovery, and detail fault controls.
Application and store tests cover scope retention during
introspection and expiry grace, ownership, cascade revocation, and detached
credential values. No reference OpenStack deployment was observed.

[Keystone default scoping]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/_shared/authentication.py#L35-L65
[Keystone scope schema]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/auth/schema.py#L52-L101
[Keystone scope normalization]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/auth/core.py#L275-L313
[Keystone token renderer]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/render_token.py#L20-L107
[Keystone catalog scope check]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/auth.py#L236-L252
[Keystone application credential creation]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/users.py#L780-L801
[Keystone nullable credential project]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/application_credential/backends/sql.py#L40-L45
[Neutron network read policy]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/conf/policies/network.py#L196-L204
[Neutron subnet read policy]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/conf/policies/subnet.py#L124-L144
[Neutron external visibility]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/external_net_db.py#L39-L118
