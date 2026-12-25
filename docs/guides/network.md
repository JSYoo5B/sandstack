# Networking sandbox

Use the Networking sandbox to test how a client reacts when a Neutron
network is administratively enabled but operationally down. Authenticate
using the [Identity fixture](identity.md). Gophercloud selects the public
`network` endpoint in `RegionOne` through `NewNetworkV2`. Its catalog entry
ends in `/network`. The client discovers v2.0 there and appends `/v2.0` for
resource requests.

Every implemented route checks the default Neutron policy rules for the
token's roles. See [Networking policy](network-policy.md).

LBaaS, VPNaaS, FWaaS, BGP and metering APIs are not served; their paths
return `404`.

See [Neutron response request IDs](network-request-ids.md) to distinguish a
network read, an injected failure, and an explicit retry.

| Request | Behavior |
| --- | --- |
| `GET /network/` | Discovers the current v2.0 API without credentials. |
| `GET /network/v2.0/networks` | Lists the project's private networks, including any networks the client has created, and the fixture external network. `admin` and `service` tokens list every project's networks. Use `networks.List` in Gophercloud. |
| `GET /network/v2.0/networks/{network_id}` | Returns one network. Use `networks.Get` in Gophercloud. Unknown network IDs return `404`. |
| `POST /network/v2.0/networks` | Creates a private network for the token's project and returns `201`. Use `networks.Create` in Gophercloud. |
| `PUT /network/v2.0/networks/{network_id}` | Updates a network owned by the token's project and returns `200`. Use `networks.Update` in Gophercloud. |
| `DELETE /network/v2.0/networks/{network_id}` | Removes a network owned by the token's project and returns `204`. Use `networks.Delete` in Gophercloud. |

Use project-scoped `X-Auth-Token` credentials. Networks the project creates
are private and start with no subnets. The fixture also provides a
read-only external network, `public`, and two shared
[default subnet pools](network-auto-allocated-topology.md#defaults), owned by
the admin project. Every project can read the external subnet but cannot
change it. See
[Set an external gateway](network-routers.md#set-an-external-gateway) and
[Read the external subnet](network-subnets.md#read-the-external-subnet).
[Reset the sandbox](reset.md) to restore the seeds and remove networks,
subnets, ports, subnet pools, and address scopes created by the client.

Network detail, metadata update, and deletion decode the network ID in
the URL once. Equivalent encoded UUIDs address the same network;
double-encoded IDs retain their literal percent sequence and return
`404`. JSON names and resource references stay literal. Visibility and
ownership checks apply to the same resource. See [URI equivalence],
[URI decoding], the [Neutron network read controller], and the
[Neutron network mutation controller]. The [Neutron network attributes]
define the JSON name and administrative state fields.

## First steps

With the [`openstack` CLI set up](../../README.md#use-the-openstack-cli),
build a routed network with a port and a floating IP:

```sh
openstack network create demo
openstack subnet create --network demo --subnet-range 10.0.0.0/24 demo-subnet
openstack router create --external-gateway public demo-router
openstack router add subnet demo-router demo-subnet
openstack port create --network demo demo-port
openstack floating ip create --port demo-port public
```

[Inject an outage](#inject-and-clear-a-network-outage) and clear it:

```sh
FAULT=http://127.0.0.1:8080/_sandstack/network/networks/$(openstack network show demo -f value -c id)/fault
curl --fail -X PUT -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$FAULT"
openstack network show demo -c admin_state_up -c status
curl --fail -X DELETE -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$FAULT"
```

Delete the resources in reverse order:

```sh
openstack floating ip delete "$(openstack floating ip list --port demo-port -f value -c ID)"
openstack port delete demo-port
openstack router remove subnet demo-router demo-subnet
openstack router delete demo-router
openstack network delete demo
```

## List the core resources

`GET /network/v2.0/`, with the trailing slash and a token, returns Neutron's
[resource index]: `network`, `subnet`, `subnetpool`, and `port`, each with its
collection name and `self` link.

[resource index]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/root.py#L39-L118

## Paths ending in `.json`

Every Networking path under `/v2.0/` also accepts a `.json` suffix, as in
`/v2.0/networks.json`. Upstream enables this through
[Pecan's extension handling](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/app.py#L32-L51).
Pagination links keep the suffix.

## Other spellings of a path

Neutron looks up the first path segment after removing any registered
[service prefix](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/root.py#L121-L148),
and [treats hyphens and underscores alike](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/manager.py#L275-L283)
in collection names. SandStack follows both:

- QoS collections answer with and without `qos/`: `/v2.0/policies`,
  `/v2.0/rule-types`, and `/v2.0/alias-bandwidth-limit-rules/{id}` among them.
- Other collections also answer under `qos/`, as in `/v2.0/qos/networks`.
  `extensions` does not.
- Collections and sub-collections accept either spelling, as in
  `/v2.0/security_groups` and `/v2.0/availability-zones`. Actions such as
  `add_router_interface` do not.

Page links keep the path that was requested.

## Request content type

Networking does not read `Content-Type`. A create or update body is parsed as
JSON whatever type the request names, as in [Neutron's pecan body
validation] and [extension deserializer selection].

[Neutron's pecan body validation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/body_validation.py#L33-L49
[extension deserializer selection]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/wsgi.py#L51-L90

## Query parameters on a show

A network, subnet, or port show validates its query as the corresponding list
does, although only `fields` changes the response:

- A filter, sort, or pagination parameter that the list accepts is ignored.
- A name that is not a filterable attribute returns `400 HTTPBadRequest`.
- A value that the filter cannot convert, such as `admin_state_up=maybe` or
  `ip_version=four`, returns `400 InvalidInput`.
- An invalid `limit` or sort pair returns the list's `400` error.

Lists and shows convert the values in query order [before they name
unknown filters][Neutron filter conversion], so `?unknown=1&mtu=big` returns
the `InvalidInput` for `mtu`.

These checks run before the resource is looked up, so an invalid query returns
`400` for a missing resource too. See [Neutron's query parameter hook]. Other
Networking resources follow the [extension rules](#extension-resource-requests).

[Neutron filter conversion]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/api_common.py#L102-L123
[Neutron's query parameter hook]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/query_parameters.py#L44-L99

## Network, subnet, and port request bodies

A create or update of a network, subnet, or port reads its body as
[Neutron's pecan hooks][core body validation] do:

- A missing body, or an object without the resource member such as `{}`,
  returns `400 HTTPBadRequest`, `Unable to find 'network' in request body`
  (or `subnet`, `port`).
- A body that is not a JSON object returns `400 HTTPBadRequest`,
  `Body contains invalid data`.
- A resource member that is not an object returns `400 HTTPBadRequest`,
  `Object 'network' contains invalid data`.

Every Networking body keeps the last value of a repeated key, and top-level
keys other than the resource or collection member are ignored.

[core body validation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/body_validation.py#L30-L69

## Unsupported methods

A method that a Networking v2.0 path does not accept returns
`405 HTTPMethodNotAllowed` with the message `The server could not comply with
the request since it is either malformed or otherwise incorrect.` The
extension list and detail [return `404`](network-extensions.md) instead. See
[Neutron's method handling].

SandStack also gives this answer where Neutron has a route but no
implementation. Neutron's extension router accepts `POST` on every extension
collection and `PUT` and `DELETE` on every member, including security group
rules, availability zones, IP availabilities, service providers, floating IP
pools, and QoS rule types, and fails later.

Networks, subnets, ports, routers, floating IPs, security groups and rules,
default security group rules, port forwardings, QoS policies and rules, trunks,
agents, address scopes and groups, subnet pools, RBAC policies, and segments
also answer these requests on a collection URL:

- `PUT` and `DELETE` return the resource's not-found error for the ID `None`,
  such as `404 NetworkNotFound`, `Network None could not be found.`, because
  [Neutron's policy hook][collection lookup] looks the resource up first. A
  `PUT` body that is not an object or holds the collection key returns `400`
  first. Neutron's extension router matches neither method on a collection, so
  Pecan answers for every resource here.
- `OPTIONS` answers as `GET` does and ignores the query, except `fields` on
  networks, subnets, and ports.

[collection lookup]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/policy_enforcement.py#L111-L139

[Neutron's method handling]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/resource.py#L47-L57

## Delete request bodies

Standard resource `DELETE` requests require an empty body. A nonempty
body, including `{}` or whitespace, returns `400` without deleting the
resource. The response uses this Neutron error shape:

```json
{"NeutronError":{"type":"HTTPBadRequest","message":"Request body is not supported in DELETE.","detail":""}}
```

Empty-body requests retain their normal resource and ownership checks.
See the [Neutron DELETE body validation],
[Neutron DELETE body validation in WSGI], and [Neutron DELETE error serialization].
Tag and agent scheduler deletes ignore a JSON body.

## Make a write conditional on a revision

Send `If-Match: revision_number=N` to apply an update or delete only while the
resource is at revision `N`. Gophercloud sets the header from the
`RevisionNumber` field of its update options. The constraint covers networks,
subnets, ports, routers, floating IPs, security groups and their rules, subnet
pools, address groups, QoS policies, and trunks. Default security group rules
are compared too and stay at revision `0`, which their documents do not show.
It also covers the router
interface and route actions, subnet pool prefix actions, address group member
actions, and subport actions, which compare the revision of the router, pool,
group, or trunk.

The revision is compared together with the write. A missing resource, a policy
refusal, an invalid request, or a resource in use is reported first. A
mismatch changes nothing and returns `412` with type
`RevisionNumberConstraintFailed`, message `Constrained to E, but current
revision is C`, and an empty `detail`. See the [Neutron revision comparison].

The strong tag may be bare (`revision_number=12`) or quoted. Weak tags, the
wildcard, and unrelated tags impose no constraint. A malformed value or more
than one revision tag returns `400 BadRequest`. See the [Neutron revision
parsing].

Address scopes, agents, QoS rules, RBAC policies, port forwardings, flavors,
service profiles, and the profiles bound to a flavor cannot be matched by
revision. A write that would change one of them returns `400
BadRequest` with `Bad {collection} request: Revision matching not supported for
this resource.` and changes nothing; `{collection}` is `address_scopes`,
`agents`, `bandwidth_limit_rules` or another rule collection, `rbac_policies`,
`port_forwardings`, `flavors`, or `service_profiles`. Not-found, validation,
and in-use errors come first, except that a constrained delete of a flavor used
by a router returns this `400`. A
write that changes no record ignores the constraint: an update naming no
attribute, or an address group member action with an empty address list.

Every resource request parses the header, so a malformed one also returns `400`
on reads and creation. For [extension resources](#extension-resource-requests)
that answer comes right after the check that the body is JSON, before any other
body, lookup, or policy check. For networks, subnets, and ports it follows the
body checks. A valid revision is ignored when reading one resource.
It returns `500 HTTPInternalServerError` and changes nothing on a request
without a resource ID, such as a list or a create, including those under a QoS
policy, floating IP, or flavor, and on every tag request, agent scheduler request, and
quota request for a project. The version and extension documents ignore the header.

Neutron serves networks, subnets, and ports through its [Neutron If-Match hook]
and extension resources through its [legacy controllers].

## Discover the default security group

See [Discover the default security group](network-security.md#discover-the-default-security-group).

## Create and delete a security group

See [Create and delete a security group](network-security.md#create-and-delete-a-security-group).

## Read security group rules

See [Read security group rules](network-security.md#read-security-group-rules).

## Create and delete a security group rule

See [Create and delete a security group rule](network-security.md#create-and-delete-a-security-group-rule).

## Create a network

Neutron resource `POST`, `PUT`, and `DELETE` requests, including router
interface and route actions and subnet pool prefix actions, ignore query
parameters. The exception is `fields` on the create and update of networks,
subnets, and ports, which [selects response attributes](#select-attributes).
Other responses carry every attribute.

Send a `network` object with `name` and `admin_state_up` as needed. A name
may be empty or contain up to 255 printable characters with no surrounding
whitespace. The administrative state defaults to up. You can also pass
`shared: false` and set `project_id` or `tenant_id` to the token's project.
An `admin` token may also pass `shared: true` or another project's ID; see
[Administrator access](network-policy.md#administrator-access).
A network created with `admin_state_up: false` still reports `ACTIVE`,
because ML2 does not derive network status from the administrative state.
The `port_security_enabled` boolean defaults to `true` and sets the
default for new ports on the network. See
[Disable port security and allow address pairs](network-ports.md#disable-port-security-and-allow-address-pairs).

The `admin_state_up`, `shared`, and `port_security_enabled` attributes of
networks and ports, `enable_dhcp` of subnets, and `admin_state_up` of routers
convert values as [Neutron does][Neutron attribute boolean conversion] on
create and update, so `"False"`, `"off"`, and `0` mean `false`. Any other
value, including `null`, returns `400 InvalidInput` with `Invalid input for
operation: 'maybe' cannot be converted to boolean.`

A router's `ha`, `enable_default_route_ecmp`, and `enable_default_route_bfd`
and the `enabled` of flavors and service profiles may be `null`. Neutron wraps
the message of another value [once more][Neutron optional boolean]: `Invalid
input for operation: Failed to convert 'maybe' to boolean: Invalid input for
operation: 'maybe' cannot be converted to boolean..` The filters `enabled`,
`belongs_to_default_sg`, `all_rules`, and `all_supported` answer the same way.

[Neutron optional boolean]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/converters.py#L45-L58

Integer attributes such as `mtu` also accept a string holding a whole number,
as Python's `int` does. A string such as `"1.5"` or `"1e3"` is refused.

[Neutron attribute boolean conversion]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py

Network, subnet, port, subnet pool, and router create and update requests
refuse other attributes with `400 HTTPBadRequest`, as the [Neutron request body
check][Neutron attribute refusal] does:

- `Attribute 'status' not allowed in POST` for a server-assigned attribute on
  create.
- `Cannot update read-only attribute status` for an attribute that update
  does not accept.
- `Unrecognized attribute(s) 'colour'` for a name no resource attribute has.

Read-only attributes include those that Neutron does not show, such as the tag
filters `tags-any`, `not-tags`, and `not-tags-any`.

`project_id` and `tenant_id` name the same attribute, so an update that
sends either one is refused as `tenant_id`. A `project_id` longer than 255
characters, or `null`, is refused on create, as `project_id` for address groups
and port forwardings and as `tenant_id` otherwise. A router's own
`enable_snat` is read-only and refused the same way, as [Neutron defines
it][router enable_snat]. An administrator sets it in
[`external_gateway_info`](network-routers.md#set-an-external-gateway).

Creates and updates of networks, subnets, ports, and subnet pools check a
body in [Neutron's order][Neutron attribute order], after the
[body checks](#network-subnet-and-port-request-bodies) and before looking up
the resource:

1. `project_id` and `tenant_id` must match, and only an administrator may
   name another project.
2. Every unrecognized attribute is listed.
3. Missing required and unacceptable attributes are reported one at a time,
   in attribute order: the core attributes first, then the extension ones.
4. Values are converted and validated in the same order. A failed validator
   returns `400 HTTPBadRequest`, `Invalid input for <attribute>. Reason:
   <reason>.`; a failed conversion returns `400 InvalidInput`.

Each item of a collection body passes these checks before the next one.

A UUID attribute also accepts the hyphenless, braced, and `urn:uuid:` forms
that [oslo.utils takes as a UUID]. The value is looked up as written, so such
a form of an existing resource's ID finds nothing.

[oslo.utils takes as a UUID]: https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/uuidutils.py

[Neutron attribute order]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/attributes.py#L148-L237
[router enable_snat]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/router_enable_snat.py
[Neutron attribute refusal]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py

`project_id` and `tenant_id` are one value. Sending either sends both, and two
different values return `'project_id' and 'tenant_id' do not match` before any
other attribute check. A resource with neither attribute names both as
unrecognized. See [Neutron project attributes].

## Extension resource requests

Neutron's default [API pipeline] serves everything except the version index,
networks, subnets, and ports through its extension router, which differs from
those three as follows. The create and update rules cover resources with the
usual body envelope, not tags, quotas, agent scheduling, or member actions.

- Showing one reads `fields` and ignores every other query parameter.
- A list with both a sorting and a `limit` error reports the sorting one.
  Network, subnet, and port lists report the `limit` error.
- A nonempty body that is not JSON returns `400 MalformedRequestBody`,
  `Malformed request body: Cannot understand JSON.`, on any method,
  including `DELETE`.
- A create whose body is empty or an empty JSON value such as `{}` or `[]`
  returns `Resource body required`; another non-object returns
  `Body contains invalid data`.
- An update with `{}` returns `Resource body required`. A missing body or a
  JSON scalar returns `400 BadRequest`, for example
  `Bad body request: Invalid format: b''.`, and a JSON array returns `500`,
  as Neutron fails on it.

See the [extension route table], the [extension resource wrapper], and the
[extension controller].

[extension route table]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/extensions.py#L285-L324
[extension resource wrapper]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/resource.py#L65-L98
[extension controller]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L619-L752

## Sort a list

Network, subnet, port, router, floating IP, security group and rule,
address scope and group, subnet pool, trunk, segment, agent, port
forwarding, IP availability, and QoS lists accept repeated
`sort_key` and `sort_dir` pairs, applied in order with ascending ID as the
last key. The keys are the served attributes that neutron-lib or the
Neutron extension marks sortable. RBAC policies have none. Empty values are
ignored. Unequal counts, an unknown key, and a direction other than `asc`
or `desc` return `400 HTTPBadRequest` with Neutron's message. Strings
compare byte by byte, so no database collation is reproduced. See the
[Neutron sort parser].
The `sorting` extension is advertised.

## Empty filter values

A filter given without a value, such as `?name=`, [keeps the empty
string][empty-filter]. It matches resources whose attribute is the empty
string and never an attribute that is null, such as an unset `subnetpool_id`,
`address_scope_id`, `port_id`, or `ipv6_ra_mode`. An empty `revision_number`
matches nothing. An attribute with a converter refuses the empty string the way
it refuses any other bad value, for example booleans, integers, port numbers,
and protocols. The segment list likewise refuses a `segmentation_id` that is
not an integer.

[empty-filter]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L72-L123

## Refused list filters

Every list above also refuses a query key that is not one of its filters
with `400 HTTPBadRequest`, for example
`['changed_since'] is invalid attribute for filtering`, naming the keys in
request order. Subnet lists also filter by `subnetpool_id` and `shared`,
and subnet pool lists by `default_quota`, `default_prefixlen`,
`min_prefixlen`, and `max_prefixlen`. Security group rule lists accept
`belongs_to_default_sg` without narrowing the result, as Neutron does, and
`normalized_cidr` likewise. Subnet lists filter by `router:external`, port
lists by `ip_allocation`, and floating IP pool and IP availability lists
refuse unknown keys too.
Filters that
neutron-lib defines on attributes outside a list's served set are refused
the same way. See
[Neutron filter validation].

## Create several resources in one request

`POST /network/v2.0/networks`, `/subnets`, `/ports`, and `/security-groups`
also accept a collection body such as `{"networks":[{"name":"a"},{"name":"b"}]}`. Items
may be wrapped in the singular name. The response is `201` with the
collection in request order. Gophercloud v2.15.0 has no helper for these
requests, so send them through its service client.

The request is all or nothing. Every item is parsed first, then the quota
is checked against the whole count (`409 OverQuota`), then each item is
authorized and created. Security groups are authorized before the quota
check. The first failure returns the single-create error and nothing remains.
An empty collection returns `400 HTTPBadRequest`, `Resources required`. See
[Neutron bulk body preparation], [Neutron bulk creation], and
[ML2 bulk transaction].

A collection that is not a list is read as Python iterates it: the characters
of a string and the keys of an object are the items. A string or array item
returns `Object '<member>' contains invalid data`, and `null`, a number, or a
boolean returns `Body contains invalid data`.

[Security group rules](network-security.md#create-and-delete-a-security-group-rule)
have their own bulk checks.
[Port forwardings](network-port-forwarding.md#bulk-create) and
[QoS rules](network-qos.md#rules) are created one by one and deleted again on
failure; see [Neutron emulated bulk creation]. Flavor
[profile associations](network-flavors.md) are created one by one too.

Neutron's default [API pipeline] sends extension resources to its
[extension controller][bulk body], which refuses these collection bodies:

| Member | Response |
| --- | --- |
| `routers`, `floatingips`, `trunks`, `subnetpools`, `segments`, `agents`, `flavors`, `service_profiles`, `default_security_group_rules`, `security_groups_default_statefulnesss` | `400 HTTPBadRequest`, `Bulk operation not supported`, before any other check. An update with the member gets the same answer. |
| `address_groups`, `address_scopes` | `500 HTTPInternalServerError` after the item and policy checks, because the core plugin claims [native bulk support][bulk dispatch] without such a method |
| `rbac_policies`, `policies` for QoS | `400 HTTPBadRequest`, `Unable to find 'rbac_policy' in request body` or `Unable to find 'policy' in request body` |

For the last row, body preparation looks for the resource name followed by
`s`. A body with `rbac_policys` or `policys` has its items checked and then
returns `500`, because the controller looks for the real collection name.

## Describe a network

Set `networks.CreateOpts.Description` in Gophercloud v2.15.0 when creating
a network. All network responses include `description`, defaulting to an
empty string. Use a `networks.UpdateOpts.Description` pointer to replace
it, an empty string to clear it, and nil to preserve it.

Descriptions preserve whitespace, line breaks, and literal percent and
plus characters. They accept at most 255 Unicode code points. Null,
non-string values, and longer values return `400 HTTPBadRequest` in the
`NeutronError` wrapper without changing the network or its children. See
the [Neutron description attribute], [Neutron description validator],
and [Neutron description validation].

Set `networks.ListOpts.Description` for exact filtering. Repeated raw
`description` values match any value and combine with the other filters.
Raw `description=` matches empty descriptions, following Neutron with
`empty-string-filtering` enabled. SandStack supports that subset without
advertising the full extension. Filters survive pagination. See the
[Neutron description filter] and [Neutron description query parsing].

Live updates and lists expose the current description. A captured
[stale detail](#hold-a-network-detail-snapshot) retains its old description until
cleared, and a pending detail outage still fails one read first.

Network descriptions use Neutron
`0ad890364c4c5d718332c53acf79240f41d1b440` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
default-branch commits for this scenario. See the [Neutron standard
network attributes] and [Neutron description response]. Description fields
are supported on the implemented networking resources. See
[extension discovery](network-extensions.md) for advertised aliases.

## Read standard and reference attributes

Networks, subnets, ports, routers, security groups, security group rules,
floating IPs, subnet pools, address groups, trunks, and QoS policies carry
Neutron's standard attributes: `created_at` and `updated_at` as
second-precision UTC times such as `2026-12-04T05:06:07Z`, and
`revision_number`. Port forwardings and address scopes carry none. A new
resource reports equal times, `updated_at` moves with each revision, and a
reset restores the fixtures with the current time. `created_at` and
`updated_at` are read-only and are not list filters. Neutron's
`changed_since` filter is registered by the
[timestamp plugin], but filter validation, which Neutron enables by default,
refuses it before the plugin sees it, so every list answers it with the
[refusal](#refused-list-filters) above. A revision increases by one for each change that
Neutron's revision plugin records, and stays the same for a no-op update:

| Resource | Starting revision | Later increments |
| --- | --- | --- |
| Network | `1` | Each attribute change, subnet create or delete, subnet name, description, DHCP, or gateway change, tag set change, and RBAC policy change |
| Subnet | `0` | Each name, description, DHCP, or gateway change, and each tag set change |
| Port | `1` | Each attribute change and device binding; a router interface port also becomes `ACTIVE` |
| Router | `1`, or `2` with a gateway | Each attribute change, interface addition or removal, and route change; clearing the gateway adds two |
| Security group | `1` | Each attribute change and rule creation or deletion |
| Security group rule | `0` | None |
| Floating IP | `0` | Each attribute change and status change |
| Subnet pool | `0` | Each attribute change and tag set change |
| Address group | `0`, plus one per address | Each attribute change, and one for each address added or removed |
| Trunk | `1`, or `0` when it [stays `DOWN`](network-trunks.md#trunk-status) | Each attribute change, status change, and tag set change |
| QoS policy | `0` | Each attribute change and rule creation, change, or deletion |

Creating, changing, or deleting a port does not revise its network. Adding
or removing a router interface and changing a gateway revise the router.
The lists of these resources filter by `revision_number`; repeated values
match any of them, and a value that is not an integer matches nothing. See
the [revision plugin] and the [revision definition].

Networks also report `mtu`, `ipv4_address_scope`, `ipv6_address_scope`,
`qinq`, and `vlan_transparent`. The MTU follows the
[provider segment](#map-networks-to-provider-segments): `1442` for Geneve,
the ML2/OVN value on a 1500-byte underlay, and `1500` for flat, VLAN, and
local networks, unless a [requested MTU](#set-a-network-mtu) replaces it.
Address scopes are `null`, and `qinq` and `vlan_transparent` are `false`.
A network create response includes `is_default`; an external network
carries it in every response. See
[auto-allocated topology](network-auto-allocated-topology.md). Network and router
`availability_zones` repeat the stored hints, as the OVN mechanism driver
does. See [network availability zones](network-availability-zones.md).

IPv4 subnets report `ipv6_address_mode` and `ipv6_ra_mode` as `null`
([IPv6 subnets](network-subnets.md#ipv6-subnets-and-dual-stack-ports)), and
every subnet takes `router:external` from its network. `subnetpool_id` is
`null` without a pool. See
[service types and DNS publishing](network-subnets.md#reserve-subnets-with-service-types). New ports report `binding:vnic_type` as `normal` and
`extra_dhcp_opts` as an empty list. See [port binding](network-port-binding.md).

## Map networks to provider segments

A network with one segment shows it to administrators as
`provider:network_type`, `provider:physical_network`, and
`provider:segmentation_id`. Other callers do not receive these keys, and
only administrators may set them, following the [Neutron provider
policies]. See the [Neutron provider attributes]. A network with several
segments shows a `segments` list instead, described in
[multiple segments](#create-a-network-with-several-segments).

SandStack follows DevStack's stock ML2/OVN configuration: the `local`,
`flat`, `vlan`, and `geneve` type drivers, Geneve project networks with
VNIs `1` to `65536`, flat networks on `public`, and VLANs on `public`
without a project allocation range. See the [DevStack ML2 options] and
[DevStack ML2/OVN Geneve range].

| Network | `network_type` | `physical_network` | `segmentation_id` |
| --- | --- | --- | --- |
| Project network without provider attributes | `geneve` | `""` | Lowest free VNI |
| Seeded external network | `flat` | `public` | `null` |
| `local` | `local` | As sent, or `null` | As sent, or `null` |

Neutron picks a free VNI at random; SandStack assigns the lowest VNI no
other Geneve network holds, so the seeded private network has `1` after a
reset and a deleted network's VNI is reused. See [Neutron segment
allocation].

An administrator can create a network with a chosen segment. A Geneve
segment without an ID receives the lowest free VNI, and a VLAN segment
needs both `public` and an ID from `1` to `4094`, because no VLAN range is
configured. Validation follows the type drivers, with `400 InvalidInput`
messages such as `network_type required` and `physical_network 'other'
unknown for flat provider network`. A flat network on `public` while the
external network exists returns `409 FlatNetworkInUse`; a held VLAN or VNI
returns `409 VlanIdInUse` or `409 TunnelIdInUse`; and a VLAN request
without an ID returns `503 NoNetworkAvailable`. See [Neutron segment
processing] and the [flat], [VLAN], [local], and [tunnel] type drivers.

An update can change only the `provider:segmentation_id` of a VLAN network.
A zero or omitted ID leaves the segment unchanged, a Geneve network returns
`Only VLAN type networks can be updated.`, and a changed type or physical
network returns `Plugin does not support updating the following provider
network attributes: provider:network_type, provider:physical_network`.
Neutron builds that list from a set, so its order can differ between
Neutron processes. Requesting the network's current VLAN ID returns
`409 VlanIdInUse`, as Neutron does. See [Neutron provider updates].

List filters `provider:network_type`, `provider:physical_network`, and
`provider:segmentation_id` match exactly, a repeated key matches any of its
values, and `provider:physical_network=` selects Geneve networks. The
filters must all match the same segment of a network. A non-integer
segmentation ID returns `400 InvalidInput`. See the [Neutron provider
filter]. Gophercloud v2.15.0 reads the attributes through
`provider.NetworkProviderExt`.

Bound ports do not block a VLAN update: Neutron [checks their
`binding:vif_type`][VLAN port check], and OVN allows every type that SandStack
reports. OVN's runtime `max_tunid` limit on VNIs is not modeled.

[VLAN port check]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L1065-L1097

### Create a network with several segments

An administrator can send a `segments` list of objects with the three
provider keys instead of the provider attributes; sending both returns
`400 SegmentsSetInConjunctionWithProviders`. In Gophercloud v2.15.0, wrap
`networks.CreateOpts` in `provider.CreateOptsExt` with `Segments`. Each
entry is validated and reserved in order like a single segment, and a
missing, `null`, or zero `provider:segmentation_id` leaves the ID to be
allocated. Another key returns `400` with `Unrecognized attribute(s)`, and
two identical segments with all values set return `400
SegmentsContainDuplicateEntry`. An empty list allocates a Geneve segment.
See the [Neutron multiple segment attribute], [Neutron segment validator],
and [Neutron segment processing].

A network that ends up with one segment reports the provider attributes.
With several, administrators receive `segments` in request order and no
provider attributes, following the [Neutron provider segment view], and the
MTU is the smallest segment MTU. `segments` on update is validated and
subject to the `update_network:segments` policy, then ignored, as ML2 does.
Changing `provider:segmentation_id` on such a network returns `Provider
network attributes can be updated only in provider networks with a single
segment.` SandStack rejects a `segments` value that is not a list of
objects, or a type or physical network that is not a string or `null`,
with `400`; Neutron fails these with an internal error.

## VLAN transparency and QinQ

`vlan_transparent` and `qinq` are set on network create only, default to
`false` and filter lists. They cannot both be `true`. As the [OVN driver]
does, SandStack allows transparency on `local`, `geneve`, `vxlan` and `vlan`
networks and QinQ on `vlan` networks only; other requests answer `400`. No
data plane applies either flag. With Gophercloud v2.15.0, use
`vlantransparent.CreateOptsExt`, `ListOptsExt` and `TransparentExt`; it has no
`qinq` field.

[OVN driver]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/ovn/mech_driver/mech_driver.py#L219-L236

## Make a network external

An administrator can send `router:external` on network create or update.
Values convert as Neutron's boolean converter does, so `"Yes"` and `1` mean
`true`, and an unconvertible value returns `400 InvalidInput` with `'maybe'
cannot be converted to boolean`. Creating with `true`, or sending the key
on any update, requires the admin-only `create_network:router:external` or
`update_network:router:external` rule; `false` on create matches the
default and needs no extra rule. See the [Neutron external network
attribute], the [create][Neutron external network policies] and
[update][Neutron external network update policy] rules, and the [Neutron
explicit attribute check]. In Gophercloud v2.15.0, wrap the options in
`external.CreateOptsExt` or `external.UpdateOptsExt`.

An external network is readable by every project, can hold router gateways
and floating IPs, and reports `is_default: false` until an administrator
makes it the default. Its subnets report
`router:external: true`. A network created as external still receives a
Geneve segment, because DevStack sets no `external_network_type`, so its
MTU is `1442`. Making a network internal again returns `409
ExternalNetworkInUse` while a router gateway uses it, and otherwise hides
it from other projects. See [Neutron external network processing].
Becoming external adds an `access_as_external` RBAC policy for `*`, and
becoming internal removes the network's `access_as_external` policies. See
[external access](network-rbac.md#grant-external-access).

## Subnet and sharing errors

A subnet create is refused in Neutron's order: the version and DHCP rules of
the CIDR, the gateway, the DNS nameserver and host route limits, the IPv6 modes,
the network, the
[allocation pools](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py),
and last a `/0` prefix or an overlap with another subnet on the network. Pool
errors name the pools and the CIDR as Neutron prints them. Changing a gateway
that a router interface holds answers `GatewayIpInUse` with that port's ID.

An administrator may change `shared` on an existing network. Sharing adds the
wildcard `access_as_shared` RBAC policy and unsharing removes it.
[Unsharing is refused](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L362-L390)
with `InvalidSharedSetting` while a subnet, or a port that is not owned by a
network service, belongs to a project without its own access to the network.

## Update network metadata

Send `PUT /network/v2.0/networks/{network_id}` with a `network` object
to change `name`, `description`, `admin_state_up`, or
`port_security_enabled`. Changing port security does not affect existing
ports. Omit a field to keep its value or send an empty object for a no-op.
An empty string clears a name or description, and
`false` disables the network administratively. With Gophercloud v2.15.0,
pass `Name`, `Description`, or `AdminStateUp` pointers in
`networks.UpdateOpts` to `networks.Update`. Nil pointers omit their fields. See the [Neutron
update reference] and [Gophercloud network options].

The network reports `DOWN` only while it has an injected outage. The
administrative state changes `admin_state_up` alone, so a disabled network
without an outage reports `ACTIVE`, as ML2 does.

## Set a network MTU

Discover `net-mtu-writable`, then send `mtu` on network create or update.
In Gophercloud v2.15.0, wrap the options in `mtu.CreateOptsExt` or
`mtu.UpdateOptsExt` and read the value through `mtu.NetworkMTUExt`.
The value converts as Neutron's integer converter does, so `"1400"` means
`1400`. A value that does not convert, including `null`, returns `400
InvalidInput` with `'big' is not an integer`; a negative value returns
`400` with `Invalid input for mtu. Reason: '-1' should be non-negative.`
See the [Neutron writable MTU attribute], [Neutron integer converter], and
[Neutron non-negative validator].

The maximum is the smallest MTU among the network's segments: `1442` for
Geneve and `1500` for flat and VLAN. Local segments do not limit it, and a
network with only local segments has a maximum of `1500`. A larger value
returns `400 InvalidInput` with `Requested MTU is too big, maximum is
1442.` `0`, the default, selects the maximum. A network reports its
requested MTU until an update replaces it. See [Neutron MTU calculation].

On update, a value below `68` on a network with subnets returns `409
NetworkMTUSubnetConflict` with `MTU of {network_id} is not valid, subnet
requires a minimum of 68`. For tokens other than `admin` and `service` it
covers only the subnets the project can see. This check runs before the maximum check and
also rejects `0`. A network with an IPv6 subnet needs at least `1280`, and a
lower value returns the same error with that minimum. Networks without
subnets accept any non-negative value. Creating a subnet applies the same
minimums to the network's MTU before a subnet pool is read. See [Neutron MTU
change validation], [Neutron subnet MTU validation], and the
[Neutron MTU conflict]. Sending
the current MTU leaves the revision unchanged. Setting `mtu` uses the
`default` policy rule, which allows the owner and administrators, because
Neutron registers no `create_network:mtu` or `update_network:mtu` rule.
See the [Neutron explicit attribute check].

## Filter the network list

Filter by `id`, `name`, `description`, `project_id`, `tenant_id`, `status`,
`admin_state_up`, `shared`, `router:external`, or the
[provider attributes](#map-networks-to-provider-segments). ID, name, description, owner, and
status matches are exact. Except for `shared`, a repeated key matches any
of its values. Different keys must all match. For example,
`?status=ACTIVE&status=DOWN` selects either status. Omit a key to leave it
unrestricted. An explicit `name=` matches unnamed networks, and `status=`
matches no networks. A list without matches returns `{"networks":[]}`.
The [tag filters](network-tags.md#filter-lists-by-tag) also apply.
See the [Neutron list reference] and [Neutron network filter schema].

`?mtu=1400` selects networks with that effective MTU, and a repeated key
matches any value. A value that is not an integer returns `InvalidInput`.
`sort_key=mtu` with `sort_dir=asc` or `desc` orders the list by MTU, with
ascending IDs breaking ties. Gophercloud's `networks.ListOpts` has no MTU
field, so pass the query string through a custom `ListOptsBuilder`. See the
[Neutron network MTU filter schema].

`?admin_state_up=false` selects administratively disabled networks, and
`?status=DOWN` selects networks with an injected outage. Combine them to
narrow either set. With Gophercloud v2.15.0, set `ID`, `Name`, `Description`,
`ProjectID`, `TenantID`, `Status`, `AdminStateUp`, or `Shared` in
`networks.ListOpts`.
Pass a pointer to `false` to select disabled networks. A nil pointer omits the filter. To filter by
`router:external`, wrap the options in `external.ListOptsExt`. Use
`router:external=false` to list only the project's private networks. See
the [Neutron external network definition].

The `project_id` and `tenant_id` filters both match the network's owner.
Repeated values within each key are alternatives; supplying both keys
requires both to match. Conflicting aliases return an empty list.
Owner filters narrow the existing visible set: another project's private
networks stay hidden, while its visible external network or a network it
shares with the token's project can match its owner. Unscoped tokens
see external networks and networks shared with all projects. Owner
query values are literal strings and do not use body length validation.
Empty owner values match no networks, following the
`empty-string-filtering` subset described above. See the [Neutron network
collection filters], [Neutron owner column alias], [Neutron description
filter], and [Neutron description query parsing]. The [Neutron network
read policy] permits these shared and external reads. [Tokens without a
project](network-policy.md#tokens-without-a-project) covers the other scopes.

Use `networks.ListOpts.ID` to select one visible network. Repeated raw
`id` values match any of those IDs and combine with other selectors.
Unknown, inaccessible, and malformed IDs return `200` with an empty list.
ID query values stay literal after normal URL query decoding and do not
use body UUID validation. Empty IDs match no networks, following the
`empty-string-filtering` subset described above. Owner and ID filters
preserve that view for unscoped tokens. Page links
retain repeated IDs. See the [Neutron network ID filter], [Neutron network
collection filters], and [Neutron description query parsing].

Use a `networks.ListOpts.Shared` pointer to filter by sharing state.
A network reports `shared: true` only to a project that an
[RBAC policy](network-rbac.md) shares it with; its owner and other
projects see `shared: false`. The external fixture reports `shared: false`.
A pointer to `true` selects networks shared with the token's project, and
a pointer to `false` selects the other visible networks. External access
and sharing are separate permissions. See the [Neutron shared network
filter] and [Neutron shared network matching].

Unlike the other implemented selectors, repeated `shared` values use the
first converted value. Thus `shared=false&shared=true` selects unshared
networks, while reversing those values selects shared networks. Every value is converted before selection, so an invalid
later value still rejects the entire query. Boolean conversion is
case-insensitive and accepts `1`, `t`, `true`, `on`, `y`, `yes` and `0`,
`f`, `false`, `off`, `n`, `no`, with surrounding whitespace stripped.

An invalid value such as `maybe` returns `400 InvalidInput` with message
`Invalid input for operation: 'maybe' cannot be converted to boolean.`
and empty `detail` in the `NeutronError` wrapper. Explicit `shared=` also
fails under the supported empty-string filtering subset. Pagination keeps
all original shared values in order. See the [Neutron boolean converter]
and [oslo.utils boolean conversion].

The list also accepts the pagination parameters below. SandStack returns
`400` for invalid boolean filter values and unsupported list parameters.
Network detail validates its query [the same way](#query-parameters-on-a-show).

### Select attributes

`fields` on the network list, detail, create, and update keeps only the named
attributes, as in [Neutron's user filter]. Subnets and ports do the same. Repeat the parameter to name several. Names the
network does not have, including an empty value, match nothing, so
`?fields=` returns empty objects. Attributes the caller's
policy hides stay hidden even when named. `fields` is preserved in page links.

## Select networks by name order

See [name-sorted network selection](network-name-sort.md) for ascending or
descending name pages, port creation on the selected network, and rename
behavior. Equal names retain ID ascending in both directions.

## Page through the network list

Use `limit` for the page size and `marker` for the network ID after which
the next page begins. The default order is ascending network ID. With
Gophercloud v2.15.0, pass `Limit` and optionally `Marker` in
`networks.ListOpts`. The SDK follows the absolute `next` URL in
`networks_links`. Omit `limit` or set it to zero to return all matches and
ignore the marker. A negative or noninteger limit returns `400`.

A marker can identify a network in the token's project even when the
current filters exclude that network. A paged request returns `404`
when its marker identifies an unknown network or a network in another
project. See the [Neutron network pagination] and [Neutron network
marker lookup].

Follow the `previous` URL with an authenticated HTTP GET to read the
preceding page. It uses the first network ID on the current page as the
marker and sets `page_reverse=True`. With a positive limit and no marker,
`page_reverse=True` starts at the last page. Reverse requests preserve the requested presentation
order, including name sorting. See the [Neutron pagination reference].

### Page links

Every paginated Neutron list in SandStack (networks, subnets, ports,
routers, floating IPs, security groups, and security group rules) builds
its `<collection>_links` with the rules of the [Neutron link helper]. The
response policy hides items before the links are built, so the counts and
markers below are those of the items the response holds:

- A page that holds `limit` items links both `next` and `previous`, even
  when no further matches exist. Following the `next` link of the last
  full page returns an empty page.
- A shorter forward page links only `previous`. A shorter reverse page
  links only `next`.
- Each link repeats the request's query parameters in their original
  order, including repeated values, without `marker` and `page_reverse`.
  It then appends `marker`: the last returned ID for `next` and the first
  returned ID for `previous`. An empty page has no marker to append.
  `previous` finally appends `page_reverse=True`.
- A response without a positive `limit` omits the links field. Such a
  response ignores `marker`, and `page_reverse=true` still [reverses the sort
  directions][reverse sort], so the whole list comes back in reverse order.

`limit` is converted [as Python converts an integer][limit parsing], so
` +2 ` and `1_0` are accepted, and a negative value is named by its converted
value in the `400 BadRequest` message. `pagination_max_limit` keeps its
default of no maximum.

[reverse sort]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/utils.py#L62-L72
[limit parsing]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L220-L229

## Resource guides

### Add an IPv4 subnet

Use the [subnet guide](network-subnets.md#add-an-ipv4-subnet) for gateways,
allocation pools, filters, DNS nameservers, and host routes.

### Allocate and release a port address

Use the [port guide](network-ports.md#allocate-and-release-a-port-address)
for automatic and explicit allocation, updates, and fixed IP searches.

### Manage a router

Use the [router guide](network-routers.md#manage-a-router) for router
metadata, list filters, and static routes.

### Set an external gateway

Use the [router gateway guide](network-routers.md#set-an-external-gateway)
to discover the external network and connect a router to it.

### Share a network with another project

Use the [network RBAC guide](network-rbac.md) to share a network with
another project, let that project create ports on it, and revoke access.

### Give a port a floating IP

Use the [floating IP guide](network-floating-ips.md) to allocate a public
address from the external network and associate it with a port.

### Tag resources

Use the [tag guide](network-tags.md) to tag networks, subnets, subnet
pools, ports, routers, security groups, and floating IPs, and to filter their lists by tag.

### Read quotas and usage

Use the [quota guide](network-quotas.md) to read the project's Neutron
quota limits and resource usage, and to exercise quota exhaustion and
recovery for networks, subnets, ports, routers, Floating IPs, security
groups, rules, RBAC policies, and subnet pools. Their creation enforces
the current limits.

### Allocate subnets from subnet pools

Use the [address group guide](network-address-groups.md) to manage named
sets of addresses.

The [agent guide](network-agents.md) lists the sandbox agents and schedules
networks and routers on them.

The [segment guide](network-segments.md) covers the segment records of
networks.

Use the [QoS guide](network-qos.md) to manage QoS policies and their
bandwidth limit rules.

Use the [service flavor guide](network-flavors.md) to manage flavors, service
profiles and flavored routers.

Use the [trunk guide](network-trunks.md) to group a parent port with VLAN
subports.

Use the [port forwarding guide](network-port-forwarding.md) to forward ports of
a floating IP to internal addresses.

Use the [subnet pool guide](network-subnet-pools.md) to create address
scopes and subnet pools and to create subnets whose CIDRs are allocated
from a pool.

### Count allocated addresses

The [IP availability guide](network-ip-availability.md) reports allocated and
total addresses per network and subnet.

### Place resources in availability zones

Use the [availability zone guide](network-availability-zones.md) to list
the Neutron zones and to create networks and routers with zone hints.

### Let Neutron build a project network

The [auto-allocated topology guide](network-auto-allocated-topology.md)
covers the default external network and `"networks": "auto"`.

### Discover extensions

Use the [extension guide](network-extensions.md) to list the Neutron
extensions SandStack implements and to read one by alias.

### Discover external resources before choosing a project

A valid [unscoped Identity token](identity-unscoped.md#resource-api-scope)
can list and read external networks and subnets and discover extensions
through a known Networking endpoint. Lists include external resources and
those shared with all projects. Private network/subnet details return `404`.
[Tokens without a project](network-policy.md#unscoped-tokens) covers tags,
other resources, and writes.

### Attach and remove a router interface

Use the [router interface guide](network-routers.md#attach-and-remove-a-router-interface)
to attach by subnet or existing port and inspect the resulting interface.

## Fail the next network list

Use the [network list control](network-list-fault.md) to fail the next valid
list from one project with `503`, then retry the same Gophercloud query.
Network resources, sharing, and internal network selection remain unchanged.

## Inject and clear a network outage

Use a created or listed network ID. This example uses the seeded ID.

```sh
network_id=43d92fea-ce36-4d02-aba4-29806839f902
fault_url="http://127.0.0.1:8080/_sandstack/network/networks/${network_id}/fault"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$fault_url"
```

Both reads now report `DOWN`. An administratively enabled network keeps
`admin_state_up: true`. Send `DELETE` to the same URL to clear the outage,
or [reset the sandbox](reset.md) to restore all fixtures.

## Hold a network detail snapshot

Use this control to test clients that observe an older detail response while
the list already shows the current network. Read the network with
`networks.Get`, then capture its current state with the administrator token.

```sh
network_id=43d92fea-ce36-4d02-aba4-29806839f902
stale_url="http://127.0.0.1:8080/_sandstack/network/networks/${network_id}/stale-detail"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$stale_url"
```

The control returns `204`. Change the network's name or administrative
state through `networks.Update`, change its tags, or create a subnet on it.
Subsequent `networks.Get` calls keep returning the captured name, status,
tags, and subnet IDs. List and update responses show the current values.
The tag subresource also reports current tags. This control preserves a
snapshot of the network detail, and each request still requires a valid
token that can see the current network.

Repeated `PUT` requests retain the original snapshot. Send `DELETE` to
expose current detail again. After clearing, a new `PUT` captures the latest
state. Clearing an existing network without a snapshot succeeds. Deleting
the network or resetting the sandbox clears the snapshot. A control request
for a missing network returns `404`.

Combine this control with the one-shot failure below to test a `503` followed
by a stale retry. The unavailable-detail failure is consumed first. The
following detail request returns the retained snapshot until it is cleared.
Capture and release are SandStack-specific controls.

## Fail the next network detail read

Use this control to test retry behavior after a transient Neutron failure.
Read the network with `networks.Get`, then arm one failure with the sandbox
administrator token.

```sh
network_id=43d92fea-ce36-4d02-aba4-29806839f902
fault_url="http://127.0.0.1:8080/_sandstack/network/networks/${network_id}/unavailable-detail"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$fault_url"
```

The control returns `204`. The next authorized, visible
`GET /network/v2.0/networks/{network_id}` returns `503` with this body.

```json
{"NeutronError":{"type":"ServiceUnavailable","message":"The service is unavailable.","detail":""}}
```

Retrying the same Gophercloud detail request succeeds with the same token
and current network state. The control changes no network fields. Network
lists and other operations continue normally, and a request rejected for
authentication, project visibility, or query parameters leaves the pending
failure in place. Concurrent detail requests consume exactly one failure.
Arming twice still schedules one failure. Send `DELETE` to the same control
URL to cancel it. Deleting the network or resetting the sandbox clears the
pending failure. A control request for a missing network returns `404`.

Arming and consumption are SandStack controls. The error status and body
follow neutron-lib `e80ebb3510605e7f703abffad23f2b7a8d0a9c1b` and Neutron
`ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f`. See the [Neutron unavailable
exception], [Neutron exception status mapping], and [Neutron error body].

## Verification

### Reference run

The conformance scenarios `network-lifecycle`, `network-updates`,
`network-list-queries`, `network-security-groups`, `network-routers`,
`network-floating-ips`, `network-project-isolation`, and `network-errors`
were compared on 2026-12-04 with DevStack `42fbe375` running Neutron
`d1f42cc3c03afe83c7b58c7630abb2a3af1c682a` and neutron-lib `5.2.0` with
ML2/OVN, Geneve tenant networks, the `ovn-router` service plugin, and the
`port_security` and `qos` extension drivers. The scenarios create, update,
tag, filter, sort, and page networks, subnets, and ports; manage security
groups and rules; attach router interfaces and gateways; associate,
move, and release floating IPs; hide resources from a second project; and
check error responses.

Observations that shaped this behavior: an administratively disabled
network stays `ACTIVE`; router interface ports are `ACTIVE`; tenant
networks report MTU `1442` and the external flat network `1500`;
`availability_zones` equals the hints because no zone is configured;
revisions follow the table in [standard attributes](#read-standard-and-reference-attributes);
the router interface response carries only identifiers; embedded rules are
ordered by ID and carry `standard_attr_id` and `tags`; and floating IPs
report `port_details`, `dns_name`, and `dns_domain`. OVN reports
floating IP status asynchronously, so the reference stores `ACTIVE`
after an association.

Remaining differences are deployment values: the database-assigned
`standard_attr_id` integers and the IPv6 subnet DevStack adds to its
public network, both allow-listed, and DevStack's OVN metadata port, which
the scenarios exclude by filtering ports on description.

In the forward port pages of `network-list-queries`, DevStack linked
`previous` from the first page, linked `next` from the last full page to
an empty page, and linked that empty page back with `page_reverse=True`
and no marker. The [page links](#page-links) follow these observations and
the Neutron source. The scenario now also pages ports in reverse and pages
networks and subnets. Those added steps have run only against SandStack so
far, because the reference deployment was unreachable.

The raw HTTP regressions are `go test ./internal/api/server -run
'TestNeutron(NetworkReports|NetworkAdministrativelyDown|RevisionNumbers|SubnetAndPort|RouterReports|SecurityGroupEmbeds|ErrorsUse)|TestNetworkDiscoveryWire|TestFloatingIPWire|TestNeutronAvailabilityZoneWire|TestNeutronListsLinkFullPagesBothWaysInRequestOrder' -count=1`.

### Unit and HTTP checks

Description tests use Gophercloud create, read, update, filtering, and
clear flows with port security, tags, availability hints, and existing
subnets. They compare stale detail with live updates and lists across a
one-shot detail failure. Raw HTTP checks cover default descriptions,
Unicode limits, rejected-request preservation, repeated and empty filters,
pagination, and private versus external-network permissions. These
source-backed checks run against SandStack without a reference OpenStack
deployment.

Owner-filter tests exercise both Gophercloud aliases, private-project
isolation, visible external networks, and the existing unscoped view.
Raw HTTP checks cover repeated values, conflicting aliases, literal query
values, and next/previous pagination retaining both aliases. Lists leave
a scheduled network detail failure pending; one detail read consumes it
and a retry sees the original network. These source-backed checks use
Neutron `0ad890364c4c5d718332c53acf79240f41d1b440` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
default-branch commits, against SandStack without a reference OpenStack
deployment.

ID-filter tests use Gophercloud and raw HTTP to check exact identity,
private-project isolation, visible external networks, and the unscoped
view. They cover repeated IDs combined with other selectors, literal
query values, next/previous pagination, and a scheduled detail failure
surviving lists before one failure and an unchanged retry. These
source-backed checks use the same Neutron and neutron-lib revisions as
the owner-filter tests against SandStack, without a reference OpenStack
deployment.

Shared-filter tests exercise explicit SDK boolean pointers, the existing
private/external and unscoped views, first-value selection for repeated
queries, conversion of later values, exact errors, combined selectors,
and next/previous pagination retaining original values. A scheduled detail
failure survives valid and invalid lists before one failure and a baseline
retry. These source-backed checks use the same Neutron and neutron-lib
revisions as the ID-filter tests, plus oslo.utils `10.3.0` at
`c235a42180fd192aeec6059cb3ed6c49b326f908` from the [OpenStack dependency
constraints]. They run against SandStack without a reference OpenStack
deployment.

Run `go test ./...` to exercise discovery, project-scoped network
lifecycle, filtered pagination, and the outage controls through Gophercloud.
The HTTP tests use the [Neutron filtering reference], [Neutron list reference],
[Neutron detail reference], [Neutron create reference], and
[Neutron delete reference]. Network update tests check partial updates and
how administrative changes and outages affect later reads. See the
[Neutron update reference].
One-shot detail outage tests check a baseline and retry through Gophercloud,
the exact HTTP error, rejected requests, concurrent consumption, cancellation,
and reset.
Stale-detail tests compare a captured response with current lists, updates,
tags, and subnets, and check clearing, recapture, reset, and one-shot outage
precedence.
The security group tests exercise SDK discovery, custom creation and
deletion, rule defaults, and project scoping over HTTP.

Encoded-path regressions exercise network detail, update, and deletion
through Gophercloud and raw HTTP. They check literal names, canonical
identity, private and external visibility, write permissions, double
encoding, port deletion guards and subnet cleanup, and independent fault,
stale-detail, and one-shot detail controls. These checks follow Neutron
`1f87c5161e006615cdfb487e385db0e1e693d1f8` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
upstream commits when added. They run against SandStack without a
reference OpenStack deployment.

DELETE-body regressions send JSON and whitespace to security group,
security group rule, and network endpoints. They check the exact error
response, unchanged SDK resource views, and successful empty-body
deletion afterwards. These checks follow Neutron
`0ad890364c4c5d718332c53acf79240f41d1b440`, verified as the latest upstream
commit when added. They run against SandStack without a reference
OpenStack deployment.

[Neutron DELETE body validation]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/pecan_wsgi/controllers/resource.py#L76-L85
[Neutron DELETE body validation in WSGI]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/v2/base.py#L566-L570
[Neutron DELETE error serialization]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L524-L536
[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Neutron network read controller]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/api/v2/base.py#L379-L400
[Neutron network mutation controller]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/api/v2/base.py#L566-L712
[Neutron network attributes]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/network.py#L49-L62
[Neutron filtering reference]: https://docs.openstack.org/api-ref/network/v2/#filtering-and-column-selection
[Neutron unavailable exception]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/exceptions/__init__.py#L80-L82
[Neutron exception status mapping]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/faults.py#L20-L30
[Neutron error body]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/api/api_common.py#L524-L536
[Neutron list reference]: https://docs.openstack.org/api-ref/network/v2/#list-networks
[Neutron network filter schema]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/network.py#L49-L83
[Neutron external network definition]: https://github.com/openstack/neutron-lib/blob/5.0.0/neutron_lib/api/definitions/external_net.py#L37-L50
[Neutron detail reference]: https://docs.openstack.org/api-ref/network/v2/#show-network-details
[Neutron create reference]: https://docs.openstack.org/api-ref/network/v2/#create-network
[Neutron update reference]: https://docs.openstack.org/api-ref/network/v2/#update-network
[Neutron delete reference]: https://docs.openstack.org/api-ref/network/v2/#delete-network
[Gophercloud network options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/networks/requests.go#L119-L143
[Neutron pagination reference]: https://docs.openstack.org/api-ref/network/v2/#pagination
[Neutron link helper]: https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/api/api_common.py#L126-L145
[Neutron network pagination]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L668-L678
[Neutron network marker lookup]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/objects/base.py#L116-L141

[Neutron description attribute]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
[Neutron description validator]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/validators/__init__.py#L318-L337
[Neutron description validation]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/attributes.py#L208-L237
[Neutron description filter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
[Neutron description query parsing]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L77-L145
[Neutron standard network attributes]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/models_v2.py#L316-L342
[Neutron description response]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/standardattrdescription_db.py#L19-L29

[Neutron network collection filters]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/db_base_plugin_v2.py#L644-L670
[Neutron owner column alias]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_base.py#L25-L45
[Neutron network read policy]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/conf/policies/network.py#L195-L216
[Neutron network ID filter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/network.py#L43-L48
[Neutron shared network filter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/network.py#L72-L80
[Neutron shared network matching]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L253-L288
[Neutron boolean converter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/converters.py#L29-L42
[oslo.utils boolean conversion]: https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/strutils.py#L187-L224
[OpenStack dependency constraints]: https://github.com/openstack/requirements/blob/9df5a54ec1a9c0dce52031fdf4490b33c6ddd4ab/upper-constraints.txt#L570
[Neutron provider attributes]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/provider_net.py#L63-L85
[Neutron provider policies]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py#L139-L360
[DevStack ML2 options]: https://github.com/openstack/devstack/blob/42fbe37595cf9f2a2f8d16b4ec02cd44e54c1f61/lib/neutron_plugins/ml2#L86-L111
[Neutron segment processing]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/managers.py#L106-L135
[flat]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/type_flat.py#L78-L109
[VLAN]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/type_vlan.py#L212-L270
[local]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/type_local.py#L57-L61
[tunnel]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/type_tunnel.py#L158-L232
[Neutron provider updates]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L1056-L1120
[Neutron provider filter]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L140-L161
[Neutron segment allocation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/helpers.py#L134-L173
[DevStack ML2/OVN Geneve range]: https://github.com/openstack/devstack/blob/42fbe37595cf9f2a2f8d16b4ec02cd44e54c1f61/lib/neutron_plugins/ovn_agent#L184-L186
[Neutron multiple segment attribute]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/multiprovidernet.py#L68-L79
[Neutron segment validator]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/multiprovidernet.py#L26-L44
[Neutron provider segment view]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/managers.py#L164-L181
[Neutron external network attribute]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/external_net.py#L37-L50
[Neutron external network policies]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py#L87-L98
[Neutron external network update policy]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network.py#L361-L372
[Neutron network MTU filter schema]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/network_mtu_writable.py#L57-L65
[Neutron explicit attribute check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/policy.py#L122-L134
[Neutron external network processing]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/external_net_db.py#L104-L154

[Neutron writable MTU attribute]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/network_mtu_writable.py#L25-L82
[Neutron integer converter]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py#L61-L76
[Neutron non-negative validator]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py#L1345-L1366
[Neutron MTU calculation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L1178-L1228
[Neutron MTU change validation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L553-L584
[Neutron subnet MTU validation]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L848-L866
[Neutron MTU conflict]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/exceptions/__init__.py#L839-L846
[Neutron bulk body preparation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L712-L747
[API pipeline]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/etc/neutron/api-paste.ini#L8-L11
[bulk body]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L723-L755
[bulk dispatch]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L514-L567
[Neutron bulk creation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/resource.py#L165-L180
[Neutron emulated bulk creation]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L402-L436
[Neutron sort parser]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L222-L254
[timestamp plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/timestamp/timestamp_db.py#L28-L52
[revision plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/revisions/revision_plugin.py
[revision definition]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/revisions.py
[Neutron filter validation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L69-L119
[ML2 bulk transaction]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L1135-L1180
[Neutron revision comparison]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/revisions/revision_plugin.py#L180-L250
[Neutron If-Match hook]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/query_parameters.py#L91-L123
[legacy controllers]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/resource.py#L93-L101
[Neutron revision parsing]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L46-L61

## Request attribute errors

Router, floating IP and security group bodies are checked in
[Neutron's order](https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/api/attributes.py#L164-L237):
unknown attributes, then read-only and missing required attributes, then values
in attribute order. These failures answer 400 `HTTPBadRequest`; a value that is
not a boolean answers 400 `InvalidInput`. A security group may be created
without a `name`.

A port binding checks `project_id` as a string, as other resources do. A
[default security group rule] reports a missing required attribute before a
value of `tenant_id` that is not a string. A port forwarding or RBAC policy
update reports a read-only `project_id`, or `project_id` and `tenant_id` that
differ, before it looks at their values.

[default security group rule]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/security_groups_default_rules.py#L60-L145
[Neutron's user filter]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/userfilters.py#L17-L51
[Neutron project attributes]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/attributes.py#L25-L51
