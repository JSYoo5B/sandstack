# Routers in the Networking sandbox

[Networking sandbox](network.md)

Use the [Identity fixture](identity.md) to authenticate. Prepare an
[IPv4 subnet](network-subnets.md#add-an-ipv4-subnet) or a
[port with a fixed IP](network-ports.md#allocate-and-release-a-port-address)
before attaching an interface.

Router detail, update, deletion, interface actions, and extra-route actions
decode the router ID in the URL once. Equivalent encoded UUIDs address
the same router; double-encoded IDs retain their literal percent sequence
and return `404`. Names and UUID references in JSON stay literal. See
[URI equivalence], [URI decoding], and the [Neutron router CRUD implementation].

## Manage a router

The router body also reports `enable_snat`, which is `true` without a gateway.
It filters and sorts lists, and sending it outside `external_gateway_info` is
`400`, as the [router-enable-snat definition] declares.

Use the project's `X-Auth-Token` on the v2.0 network endpoint. SandStack
creates each router in the token's project. A supplied `project_id` or
`tenant_id` must match that project, except for `admin` and `service`.
Router, floating IP, and security group creates check this before any
attribute, so a mismatch of the two keys or a foreign project is
`400 HTTPBadRequest` even when the body has other errors. See the
[Neutron owner check]. Send a `router` object with an optional
`name`, `description`, and `admin_state_up`. The name and description
default to empty strings and the administrative state defaults to up. The
router starts with `status: ACTIVE` even if you create it with
`admin_state_up: false`. See [Neutron router initialization].

| Request | Gophercloud call | Result |
| --- | --- | --- |
| `POST /network/v2.0/routers` | `routers.Create` | `201` with the created router. |
| `GET /network/v2.0/routers` | `routers.List` | `200` with the project's routers matching any supplied filters. |
| `GET /network/v2.0/routers/{router_id}` | `routers.Get` | `200` with the router's current metadata. |
| `PUT /network/v2.0/routers/{router_id}` | `routers.Update` | `200` with updated router metadata. |
| `DELETE /network/v2.0/routers/{router_id}` | `routers.Delete` | `204` and the router disappears from subsequent reads. |

A router without a gateway shows `external_gateway_info: null`. Responses
omit `gw_port_id` because Neutron removes attributes that no API
definition declares. See [Set an external gateway](#set-an-external-gateway)
and [Neutron response attribute filtering]. A new router starts with
`routes: []`.

### Describe a router

Use `routers.CreateOpts.Description` and
`routers.UpdateOpts.Description` to set a description. Omit an update
field to preserve it, or pass a pointer to an empty string to clear it.
Descriptions preserve whitespace, line breaks, and literal percent and
plus characters, up to 255 Unicode code points. Null, non-string values,
and longer strings return `400 HTTPBadRequest` in the `NeutronError`
wrapper. Rejected requests preserve gateway, routes, and interface ports.
See the [Neutron description attribute], [Neutron description validator],
and [Neutron description validation].

### Filter the router list

Filter the token's routers by exact `id`, `name`, `description`, `project_id`,
`tenant_id`, `admin_state_up`, or `enable_snat`. A repeated key matches any of its values.
Different keys must all match. Omitted keys leave those fields unrestricted.
SandStack accepts these filters, the [tag filters](network-tags.md#filter-lists-by-tag), and
the pagination options below. A `status` query returns
`400`. The fixture reports operational `status: ACTIVE` for both
administrative states. See the [router list reference] and [Neutron router
filter schema].

In Gophercloud v2.15.0, pass `ID`, `Name`, `Description`, `ProjectID`,
`TenantID`, and `AdminStateUp` in `routers.ListOpts` to `routers.List`.
Set `AdminStateUp` to a pointer to `false` to find administratively
disabled routers. Leave it nil to
include both states.

Raw `description=` matches empty descriptions, following Neutron with
`empty-string-filtering` enabled. SandStack supports this subset without
advertising the whole extension. Description filters are literal; the
body's 255-character limit does not constrain query values. See the
[Neutron description filter] and [Neutron description query parsing].

The `project_id` and `tenant_id` filters both match the router's owner.
Repeated values within each key are alternatives; supplying both keys
requires both to match. Conflicting aliases return an empty list.
Filtering for another project returns `200` with an empty list and never
expands visibility. For `admin` and `service` tokens, lists cover every project's routers and owner filters select among them; see [Networking policy](network-policy.md#administrator-access). Owner query values are literal strings and do not use
body length validation. Empty owner values match no routers, following
the `empty-string-filtering` subset described above. See the [Neutron router
collection filters], [Neutron owner column alias], [Neutron description
filter], [Neutron description query parsing], and [Neutron project visibility].

Use `routers.ListOpts.ID` to select one visible router. Repeated raw
`id` values select any of those IDs and combine with other selectors.
Unknown, inaccessible, and malformed IDs return `200` with an empty list.
ID query values remain literal after normal URL query decoding; they do
not use the body's UUID validator. An empty ID matches no router,
following the `empty-string-filtering` subset described above. Page links
retain repeated IDs. See the [Neutron router ID filter], [Neutron router
collection filters], and [Neutron description query parsing].

### Select router attributes

`fields` on the router list and detail keeps only the named attributes, as
in [Neutron field selection]. Repeat the parameter to name several; empty
values and names the router does not have are ignored, so a request with no
matching name returns empty objects. Attributes the caller's policy hides
stay hidden even when named. `fields` is preserved in page links. Router detail [ignores other query parameters](network.md#extension-resource-requests).

### Select routers by name order

See [name-sorted router selection](network-router-name-sort.md) for
ascending or descending name pages followed by interface attachment.
Equal names retain ID ascending in both directions; renaming changes
subsequent list positions.

### Page through the router list

Use a positive `limit` to page through matches. The default order is
ascending router ID.
The optional `marker` starts the page after that router. Set
`page_reverse=true` to get the page before the marker, or omit the marker
to get the last page. Both directions preserve the requested presentation
order, including name sorting. A router visible to the token can serve as a marker even if the
current filters exclude it. Unknown or inaccessible markers return
`404`. With `limit` omitted or set to `0`, the response is unpaged and
ignores the marker and direction. Invalid limits return `400`.
A repeated `limit`, `marker`, or `page_reverse`
uses its last value. Only `true`, matched without regard to letter case,
enables reverse navigation. See the [Neutron pagination reference] and
[Neutron router marker lookup].

`routers_links` holds absolute `next` and `previous` links that preserve
the current filters, repeated filter values, and the page size. Link
presence and markers follow the [network page links](network.md#page-links).

In Gophercloud v2.15.0, set `Limit` and optionally `Marker` in
`routers.ListOpts`. The pager from `routers.List` follows `next` links
when you call `AllPages`. For reverse navigation, read `routers_links`
from the raw response and pass a `previous` URL to `ServiceClient.Get`.
See the [Gophercloud router list options] and [Gophercloud router page links].

### Update router metadata

Send a `router` object containing any of `name`, `description`, or
`admin_state_up`. Fields you omit keep their current values, and an empty
`router` object returns the current metadata. A supplied empty string
clears the name or description. An explicit `false` sets the administrative
state to down. The sandbox reports `ACTIVE` independently of the
administrative state. Updates retain project ownership and existing
interface attachments. See the [router update reference].

Use `routers.UpdateOpts` with `routers.Update`. Pass a pointer to an empty
string or `false` to send those values in `Description` or `AdminStateUp`
respectively. To clear the router name, send `{"router":{"name":""}}` as
a raw request. Gophercloud omits an empty `UpdateOpts.Name`.

### Replace static routes

Use `PUT /network/v2.0/routers/{router_id}` with `routes` in the `router`
object. In Gophercloud, pass a pointer to a `[]routers.Route` as
`UpdateOpts.Routes` in `routers.Update`. The supplied list replaces all
current routes. Omit `routes` to preserve them. Use an empty slice, or send
`routes: []` or `routes: null` over HTTP, to clear them. Read the resulting
routes with `routers.Get` or `routers.List`. See the [router update reference]
and [Neutron route attribute definition].

Each route requires a network-aligned IPv4 or IPv6 prefix as `destination` and
an IP address as `nexthop`. The next hop must belong to the subnet of one of
the router's interface or gateway addresses and differ from every one of
those addresses, including each address in `external_fixed_ips`. When a
request changes `external_gateway_info`, Neutron checks the routes against
the interface addresses and every subnet of the new gateway network, but
not against the gateway's own addresses, so a gateway can move to an
address that a route names as its next hop. Without an interface or a new
gateway network, it checks the current gateway port instead, so clearing the
gateway keeps the routes. This check runs before the check for floating IPs that
use the gateway. An invalid route
returns `400` and rejects the entire update. A next hop that fails these checks
returns `InvalidRoutes` with `Invalid format for routes: {routes}, {reason}`,
where the reason is `the nexthop is not connected with router` or `the nexthop
is used by router`. A malformed list in a router update returns
`HTTPBadRequest` with `Invalid input for routes. Reason: {reason}.`; so do
repeated routes and loopback destinations. See the [Neutron route validator]. The fixture models route
configuration. Packet forwarding is outside this scope. See
[Neutron extra route validation], [Neutron route address collection], and
[Neutron gateway route check].

### Add or remove selected extra routes

Use `PUT /network/v2.0/routers/{router_id}/add_extraroutes` with Gophercloud's
`extraroutes.Add` or `PUT /network/v2.0/routers/{router_id}/remove_extraroutes`
with `extraroutes.Remove`. Supply a pointer to a `[]routers.Route` in
`extraroutes.Opts.Routes`. Both requests require a `routes` array inside the
`router` object. As Neutron does, a missing `routes` value, a route without
`destination` or `nexthop`, and any body or `router` value that is not an
object return `500` `HTTPInternalServerError`; see the
[Neutron extra route member actions]. Other keys are ignored. An empty array
is a no-op. Each response returns `200` with a `router` object containing the
resulting routes. See the
[add extra routes reference] and [remove extra routes reference].

The responses of the extra route and external gateway actions also carry
`distributed`, `gw_port_id`, `ha` and `ha_vr_id` for every caller, because
these actions skip the [Neutron member action] attribute filter. `ha_vr_id`
is the lowest number free among the project's routers at creation.

The action URL decodes only its router ID. Route destinations and next
hops in JSON still require CIDR and IP syntax. `add_extraroutes` returns
`500` for percent-encoded strings such as `192.0.2.0%2F24`, and
`remove_extraroutes` matches no route with them. See the URI rules above and
[Neutron atomic extra route actions].

The actions match each route by its destination and next hop and preserve
unrelated routes. Adding a pair that already exists or removing an absent
pair succeeds without a change. Multiple routes can share a destination if
their next hops differ. The same route validation applies to the resulting
set. A resulting set that fails validation returns `400` and leaves the
router's previous routes intact. See [Neutron extra route member actions].

## Set an external gateway

Discover the fixture external network with `GET
/network/v2.0/networks?router:external=true`. In Gophercloud v2.15.0,
wrap `networks.ListOpts` in `external.ListOptsExt` with `External` set to a
pointer to `true`, and decode `external.NetworkExternalExt` with
`networks.ExtractNetworksInto`. The network is named `public`, reports
`router:external: true` and `shared: false`, and belongs to a separate
administrative project. It has one subnet, `203.0.113.0/24`, with gateway
`203.0.113.1` and allocation pool `203.0.113.2` through `203.0.113.254`.
Every project can read the network. Updating or deleting it returns `403`
with `PolicyNotAuthorized`, and creating a port on it returns `404`. See
the [Neutron external network definition], [Neutron network read policy],
[Neutron network write policy], [Neutron update and delete authorization],
and [Neutron network ownership check].

Set `external_gateway_info` to `{"network_id": "<external network ID>"}`
when you create or update a router. In Gophercloud, pass
`routers.GatewayInfo{NetworkID: id}` as `GatewayInfo` in
`routers.CreateOpts` or `routers.UpdateOpts`. The response then shows the
network ID, `enable_snat: true`, and `external_fixed_ips` with the
allocated external subnet address, chosen as for a
[port without `fixed_ips`](network-ports.md#allocate-and-release-a-port-address). The gateway port belongs to no project, so port reads and lists in the
router's project do not show it. Setting the same network again keeps the
current address. See the [router update reference], [Neutron gateway
response], [Neutron gateway mode response], and [Neutron SNAT default].

An `admin` token may also send `enable_snat` in `external_gateway_info`,
as a boolean or a boolean string such as `"false"` or `"off"`. The value
applies to the gateway and appears in the response. Each gateway update
that omits `enable_snat`, including setting the same network again, sets
it back to `true`. The `create_router:external_gateway_info:enable_snat`
and `update_router:external_gateway_info:enable_snat` rules allow only
`admin`, so another token receives `403` with, for example,
`(rule:create_router and (rule:create_router:external_gateway_info and (rule:create_router:external_gateway_info:network_id and rule:create_router:external_gateway_info:enable_snat))) is disallowed by policy`.
A value that is not a boolean returns `400` with `InvalidInput` and
`Invalid input for operation: '{value}' cannot be converted to boolean.`
See the [Neutron gateway mode update], the [Neutron SNAT rules], and the
[Neutron boolean conversion].

An `admin` token may also send `external_fixed_ips` in
`external_gateway_info`, a list of entries each holding `subnet_id`,
`ip_address`, or both. In Gophercloud, set `ExternalFixedIPs` in
`routers.GatewayInfo`. A `subnet_id` alone takes the lowest free address
in that external subnet, and repeating it allocates another address. An
`ip_address` alone selects the external subnet that contains it, and it
may lie outside the allocation pool. Entries with `ip_address` are
allocated first. The gateway port holds every allocated address, and
`external_fixed_ips` in the response lists them ordered by their text form
and then by subnet ID. An empty list keeps the default allocation.

When the router already has a gateway on the same network, a list whose
subnet IDs or addresses differ from the gateway's current ones replaces
the gateway port's addresses as a [port update](network-ports.md#update-a-port)
does: listed addresses the port holds stay, a subnet-only entry keeps one
of the port's remaining addresses on that subnet, other entries are
allocated, and unlisted addresses are released. The port keeps its ID. A
list with the same subnet IDs and addresses, or an omitted or empty list,
keeps the current addresses. The
`create_router:external_gateway_info:external_fixed_ips` and
`update_router:external_gateway_info:external_fixed_ips` rules allow only
`admin`, so another token receives `403` with, for example,
`(rule:create_router and (rule:create_router:external_gateway_info and (rule:create_router:external_gateway_info:network_id and rule:create_router:external_gateway_info:external_fixed_ips))) is disallowed by policy`,
including for an empty list. Format errors are checked before the policy
and return `400` with `HTTPBadRequest` and
`Invalid input for external_gateway_info. Reason: {reason}.`, where the
reason follows the [Neutron fixed IP validator]. A rejected request leaves
the router and its gateway unchanged. See the [Neutron gateway port
creation], [Neutron gateway address update], [Neutron fixed IP subnet
selection], the [Neutron fixed IP update matching], and the [Neutron
external fixed IP rules].

| `external_fixed_ips` entry | Result |
| --- | --- |
| Not a list, or an entry that is not an object | `400` with `HTTPBadRequest` and `Invalid data format for fixed IP: '{value}'`. |
| Malformed or repeated `ip_address`, or malformed `subnet_id` | `400` with `HTTPBadRequest`. |
| `ip_address` equal to an external subnet's gateway | `400` with `BadRequest` and `Bad router request: External IP {address} is the same as the gateway IP.` |
| `ip_address` outside every external subnet | `400` with `InvalidIpForNetwork`. |
| `ip_address` outside the named subnet | `400` with `InvalidIpForSubnet`. |
| Unknown `subnet_id` | `404` with `SubnetNotFound`. |
| `subnet_id` on another network | `400` with `InvalidInput` and `Failed to create port on network {network}, because fixed_ips included invalid subnet {subnet}.` |
| Neither `subnet_id` nor `ip_address` | `400` with `InvalidInput` and `IP allocation requires subnet_id or ip_address.` |
| `ip_address` already in use | `409` with `IpAddressAlreadyAllocated`. |

Send `external_gateway_info: null` or `{}` to clear the gateway and release
its address. Like Neutron, SandStack treats `false`, `0`, `""`, and `[]` the
same way. See the [Neutron dictionary validators]. In Gophercloud, pass
`&routers.GatewayInfo{}`. Deleting a router also releases its gateway
address. See [Neutron gateway replacement] and [Neutron router deletion].

| Request | Result |
| --- | --- |
| Unknown or inaccessible `network_id` | `404` with `NetworkNotFound`. An `admin` or `service` token can use any network, including on another project's router. |
| Network without `router:external` | `400` with `BadRequest`. |
| `external_gateway_info` not a dictionary, without `network_id`, with another key, or with a `network_id` that is not a UUID | `400` with `HTTPBadRequest` and `Invalid input for external_gateway_info. Reason: {reason}.` |
| External subnet overlaps a router interface subnet | `400`. The reverse order, attaching an overlapping interface after the gateway, also returns `400`. |
| Clearing a gateway that a static route uses for its next hop while the router has an interface | `400` with `InvalidRoutes`. The gateway remains. |
| External allocation pool is exhausted | `409` with `IpAddressGenerationFailure`. A router creation request creates nothing. |
| Clearing or replacing a gateway that serves floating IPs | `409` with `RouterExternalGatewayInUseByFloatingIp`. See [Dependent resources](network-floating-ips.md#dependent-resources). |

See the [Neutron gateway attribute], [Neutron gateway mode attribute],
[Neutron router gateway policy], [Neutron router gateway update policy],
[Neutron gateway validation], and [Neutron gateway subnet checks]. With a
gateway, a static route can use a next hop on an external subnet that
holds a gateway address, other than the gateway's own addresses. See
[Neutron route validation].

Every project can read the external subnet through subnet lists and
details, but cannot update or delete it. See
[Read the external subnet](network-subnets.md#read-the-external-subnet).
Multiple external gateways and packet forwarding are outside this section.
To give a port a public address through the gateway, see
[Floating IPs](network-floating-ips.md).

## Multiple external gateways

SandStack serves `external-gateway-multihoming`,
`enable-default-route-bfd` and `enable-default-route-ecmp`, following
Neutron's [gateway actions]. `external_gateways` lists the gateway of
`external_gateway_info` first, then the others. It is read-only on router
create and update; change it with `PUT /routers/{id}/{action}` and a body
such as `{"router":{"external_gateways":[{"network_id":"..."}]}}`.

Gophercloud v2.15.0 has `routers.AddExternalGateways`,
`routers.UpdateExternalGateways` and `routers.RemoveExternalGateways`. Read
`external_gateways` with `ExtractInto`, as `routers.Router` omits it. It has no
default route or HA fields.

| Action | Effect |
| --- | --- |
| `add_external_gateways` | Add one port per entry; the first becomes `external_gateway_info` on a router without a gateway |
| `update_external_gateways` | Make the gateways match the list, the first entry being `external_gateway_info`; `[]` removes all |
| `remove_external_gateways` | Remove the port matched by each entry; no entries (`[]`, `{}`, `null`) removes nothing |

An entry matches a port by network, and by `external_fixed_ips` when the
network has several ports. An unmatched or ambiguous entry answers `500
UnableToMatchGateways`, and removing from a router without gateways `500
UnableToRemoveGateways`. The last port on a network that floating IPs use
cannot be removed (`409 RouterExternalGatewayInUseByFloatingIp`). Removing
the `external_gateway_info` port, with any floating IP on the router
refused, promotes the next gateway. Each port changes on its own, so a
later refusal keeps the earlier changes. Malformed bodies answer `500`, and
a body without `external_gateways` changes nothing. An `{}` entry adds no
gateway; `remove_external_gateways` answers it with `500`, typed
`UnableToRemoveGateways` on a router without a gateway. Members may use all
three actions; `enable_snat` and `external_fixed_ips` require an
administrator for add and update.

A floating IP can use any gateway port's network to reach a router, as
Neutron's [floating IP router lookup] does.

[floating IP router lookup]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1291-L1360

`enable_default_route_bfd` and `enable_default_route_ecmp` default to
`false` and only administrators may set them. SandStack stores and reports
them; no data plane applies them. A `null` leaves the stored flag unchanged.
As in Neutron, a create request may send `null` without the role, because it
is the default, but an update that names the flag is checked even when it is
`null`. See the [Neutron attribute policy check].

[Neutron attribute policy check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/policy.py#L122-L134

[gateway actions]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_extra_gws_db.py

An action applies `qos_policy_id` only from the entry that sets
`external_gateway_info`: the first entry of `update_external_gateways`, or of
`add_external_gateways` on a router without a gateway. `null` removes the
policy and other entries ignore the key. See the [gateway QoS binding].

[gateway QoS binding]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_gateway_ip_qos.py

## High availability flag

The OVN provider makes every router highly available, so `l3-ha` reports
`ha` as `true` to administrators. `ha: true` is accepted and `ha: false`
answers `400 InvalidInput`; both require an administrator, and so does
`ha: null` in a create or update request. The behavior
follows the [OVN router driver].

[OVN router driver]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/l3_router/service_providers/driver_controller.py

## Attach and remove a router interface

A body that is not a JSON object, or a `router` value that is not one,
returns `500`. A `null` or empty body returns `400` on
`add_router_interface` and `500` on `remove_router_interface`.

Use the router's project token or an administrator token for both actions.
The request fields are top-level `subnet_id` and `port_id`; other fields are
ignored. A missing or forbidden router is refused before the fields are
checked. Request errors return `BadRequest` with `Bad router request:
{reason}.`

Ownership follows the [Neutron interface ownership checks]:

- By port, a project can attach a port it owns, or one on a network it owns.
  The port's subnets can belong to another project, such as on a shared
  network. A fixed IP outside the allocation pools of another project's subnet
  returns `400`. A port the caller cannot see returns `404 PortNotFound`.
- By subnet, a project can attach its own subnet, or one on a network that an
  `access_as_shared` RBAC policy shares with that project by name. A globally
  shared network does not qualify. The new interface port belongs to the
  router's project.
- An administrator can attach any project's subnet or port.
- Owning a network does not show its owner another project's subnet on it, as
  [Neutron's subnet query] scopes by subnet owner and RBAC. Attaching such a
  subnet, or a port with an address on it, returns `404 SubnetNotFound`.

[Neutron's subnet query]: https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/db/model_query.py#L134-L170

- `PUT /network/v2.0/routers/{router_id}/add_router_interface` uses
  Gophercloud's `routers.AddInterface` with exactly one of `SubnetID` and
  `PortID` in `AddInterfaceOpts`. An HTTP request with both or neither
  returns `400`. Attaching a subnet of a visible network that the caller may
  not use, such as the external subnet, returns `400` saying that the subnet is
  not owned by project making the request.
- `PUT /network/v2.0/routers/{router_id}/remove_router_interface` uses
  `routers.RemoveInterface` with one or both fields in
  `RemoveInterfaceOpts`. If you send both, they must identify the same
  interface. A mismatch returns `400` with `NeutronError.type` set to
  `SubnetMismatchForPort`.

The [remove interface reference] describes `409` for mismatched selectors.
SandStack follows Neutron's implementation. `SubnetMismatchForPort`
inherits from `BadRequest`, which maps to HTTP `400`. See the
[Neutron subnet mismatch exception] and [Neutron HTTP fault mapping].

Both actions return `200` with an unwrapped interface object that has
only `id`, `network_id`, `port_id`, `subnet_id`, `subnet_ids`, and
`project_id`. Its `id` is the router's ID, `port_id` identifies the
interface port, and `subnet_ids` contains the affected subnet's ID.
Router bodies also report `enable_snat` from the gateway or `true`
without one, the [default route flags and gateway
list](#multiple-external-gateways), and `flavor_id` as `null` unless a
[flavored router](network-flavors.md#create-a-flavored-router) set it.
A missing router returns `404` `RouterNotFound`
with `Router {router_id} could not be found`, without a final period.

### Attach by subnet ID

SandStack creates a port with the subnet's gateway address as its fixed
IP. The subnet must have a usable gateway within its CIDR. A missing or
off-subnet gateway returns `400` for this attachment method. A subnet
gateway already in use returns `409` with `IpAddressAlreadyAllocated`. See [Neutron
interface creation].

### Attach by port ID

Pass an existing port with an empty `device_id` and at least one fixed IP:
at most one IPv4 address and any number of IPv6 addresses. Its
`device_owner` may be set; the attachment replaces it. The port keeps its
original ID, fixed IP, and MAC address. The port's fixed IP is used even
if the subnet has no usable gateway. A port that is already attached
returns `409` with `PortInUse`. A port with no fixed IP returns `400`. A port
with more
than one IPv4 fixed IP, on one subnet or on several, returns `400` with
`BadRequest` and
`Bad router request: Cannot have multiple IPv4 subnets on router port.`
and stays unattached. See [Neutron port validation], [Neutron attachment by
port], and [Neutron router port subnet checks].

### IPv6 subnets

Attaching an IPv6 subnet by ID adds its gateway address to the router's
existing IPv6 interface port on the same network, so one port holds several
prefixes. `subnet_id` and `subnet_ids` then name only the added subnet.
Without such a port, SandStack creates one. Attaching by port reports every
subnet of the port. A subnet with `ipv6_address_mode` but no `ipv6_ra_mode`
takes router advertisements from an external router and returns `400`. As
under ML2/OVN, a router can hold several IPv6 ports of one network. See
[Neutron interface creation] and [Neutron IPv6 port rule].

Removing an IPv6 subnet from a port that has other addresses releases only
that subnet's address and keeps the port. Removing by port ID removes the port
and reports all its subnets, with `subnet_id` naming the first one. See
[Neutron interface removal].

A gateway on an external network with IPv6 subnets takes an address from them
as other ports do, including the automatic addresses of SLAAC subnets. See
[Neutron automatic addresses].

A subnet created later on an external network also [gives an
address][Neutron gateway subnet update] to every router gateway there that holds
no address of the subnet's IP version, and `external_fixed_ips` lists it. When
a gateway cannot take an address, as from a subnet whose `service_types` name
another service, SandStack creates the subnet and leaves the gateway
unchanged, while Neutron returns the port update error after storing the
subnet. Changing the `gateway_ip` of a subnet does not change router ports.

[Neutron gateway subnet update]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L2196-L2228

### Inspect and remove the interface

Use `ports.Get` on the returned `port_id`. To discover a router's managed
interface ports, call `ports.List` with `DeviceID` set to the router ID and
`DeviceOwner` set to `network:router_interface` in `ports.ListOpts`.
Adding a new interface on a subnet already present on the router, or on a
subnet that overlaps one already present, returns `400` with `Router already
has a port on subnet {id}` or `Cidr {cidr} of subnet {id} overlaps with cidr
{cidr} of subnet {id}`. A gateway reserves every subnet of its external
network, so another subnet of that network that holds no gateway address
reports the overlap with itself. See [Neutron router subnet checks].

While the interface exists, deleting its port, router, subnet, or network
directly returns `409`; router deletion reports `RouterInUse` and lists the
attached port IDs. Remove the interface first. Removing it deletes
the interface port and releases its fixed IP, including when you supplied
an existing port. The remaining resources can then be deleted if their
other dependencies are clear. See [Neutron interface removal] and
[Neutron removal by port].

Interface removal returns `409` while a route uses that interface's subnet
for its next hop. Replace or clear those routes before removing the
interface. See [Neutron extra route validation].
Interface removal also returns `409` while a floating IP is associated
through that interface. See [Dependent
resources](network-floating-ips.md#dependent-resources).

The router records its interface and gateway ports separately from their
`device_id` and `device_owner` attributes. Updating those attributes does not
create an interface, and clearing them does not remove one: the router still
refuses deletion and overlapping subnets. Removing an interface also accepts a
port that only carries the router's ID and `network:router_interface`, as
[Neutron router port lookup] does. Direct port deletion is refused according to
the port's current attributes. A gateway port whose attributes no longer name
the router is still referenced by it, so deleting that port returns `500` and
keeps it; Neutron's [gateway port foreign key] has no delete action. See [Neutron router port records].

Packet forwarding is outside this scope.
[Reset the sandbox](reset.md) to clear the created routers, interfaces, and
ports.

## Router quota exhaustion

Use the [router quota scenario](network-quotas.md#exercise-router-quota-exhaustion)
to observe `409 OverQuota`, delete a router to free capacity, and retry
through Gophercloud. The default project limit is 10; a dedicated
SandStack administrator control can override it deterministically.

## Verification

Run `go test ./...` to exercise the router scenarios through Gophercloud.
The router tests use the [router create reference], [router list reference],
[router details reference], [router update reference], and
[router delete reference]. Route tests check replacement, atomic addition
and removal, validation, and blocked interface removal. Interface tests
cover both attachment selectors, port identity, allocation reuse, and
blocked deletions using the [add interface reference] and
[remove interface reference]. Gateway tests cover external network
discovery and ownership, address allocation and release, administrator-only
options, overlap and route checks, and reset.

Description tests exercise SDK filtering, update, omission, and clearing
with a gateway, attached interface, routes, and tags. Raw HTTP checks
cover default and literal values, Unicode limits, exact validation errors,
rejected-request preservation, permissions, repeated filters, and
next/previous pagination. These source-backed checks follow Neutron
`0ad890364c4c5d718332c53acf79240f41d1b440` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
default-branch commits, against SandStack without a reference OpenStack
deployment. See the [Neutron standard router attributes].

Owner-filter tests exercise both Gophercloud aliases with two projects,
OR within each key, AND across aliases and other selectors, literal query
values, and next/previous pagination preserving repeated owner values.
Reads retain the router's gateway, routes, and interface state. These
source-backed checks use the same Neutron and neutron-lib revisions as
the description tests against SandStack, without a reference OpenStack
deployment.

ID-filter tests use Gophercloud and raw HTTP to check exact identity,
project isolation, repeated IDs combined with other selectors, literal
query values, and next/previous pagination. They compare the router and
its attached ports before and after list requests. These source-backed
checks use the same Neutron and neutron-lib revisions as the owner-filter
tests against SandStack, without a reference OpenStack deployment.

Encoded-path regressions exercise router detail, update, interface
attachment and removal, and deletion through Gophercloud and raw HTTP.
They check canonical router and port identity, literal names, gateway IP
allocation, in-use deletion guards, authorization, double encoding, body
UUID validation, and parent-network detail-failure independence. These
checks follow Neutron `1f87c5161e006615cdfb487e385db0e1e693d1f8` and
neutron-lib `e41f4032161fb41dcef9c751c015592ebe769734`, verified as the
latest upstream commits when added. They run against SandStack without a
reference OpenStack deployment.

Extra-route path regressions use SDK add and remove actions with encoded
router IDs, then compare the route set through canonical reads. They
check union, duplicate and absent-pair handling, authorization, double
encoding, query and body validation, and pending parent-network detail
failures. These checks follow the same Neutron and neutron-lib revisions
listed above and run against SandStack without a reference deployment.

[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Neutron router CRUD implementation]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/l3_db.py#L356-L412
[Neutron atomic extra route actions]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/extraroute_atomic.py#L20-L38
[router create reference]: https://docs.openstack.org/api-ref/network/v2/#create-router
[router list reference]: https://docs.openstack.org/api-ref/network/v2/#list-routers
[Neutron pagination reference]: https://docs.openstack.org/api-ref/network/v2/#pagination
[Neutron router marker lookup]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L689-L700
[Gophercloud router list options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/layer3/routers/requests.go#L22-L39
[Gophercloud router page links]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/layer3/routers/results.go#L131-L149
[Neutron router filter schema]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/l3.py#L65-L104
[router details reference]: https://docs.openstack.org/api-ref/network/v2/#show-router-details
[router update reference]: https://docs.openstack.org/api-ref/network/v2/#update-router
[router delete reference]: https://docs.openstack.org/api-ref/network/v2/#delete-router
[add extra routes reference]: https://docs.openstack.org/api-ref/network/v2/#add-extra-routes-to-router
[remove extra routes reference]: https://docs.openstack.org/api-ref/network/v2/#remove-extra-routes-from-router
[add interface reference]: https://docs.openstack.org/api-ref/network/v2/#add-interface-to-router
[remove interface reference]: https://docs.openstack.org/api-ref/network/v2/#remove-interface-from-router
[Neutron router initialization]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L258-L287
[Neutron route attribute definition]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/extraroute.py#L36-L45
[Neutron extra route validation]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/extraroute_db.py#L83-L155
[Neutron extra route member actions]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/extraroute_db.py#L173-L252
[Neutron interface ownership checks]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L814-L980
[Neutron interface creation]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/l3_db.py#L982-L1042
[Neutron router port subnet checks]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L814-L838
[Neutron port validation]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/l3_db.py#L763-L812
[Neutron attachment by port]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/l3_db.py#L869-L882
[Neutron router subnet checks]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/l3_db.py#L709-L738
[Neutron interface removal]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/l3_db.py#L1212-L1235
[Neutron removal by port]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/l3_db.py#L1159-L1179
[Neutron subnet mismatch exception]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/exceptions/__init__.py#L386-L396
[Neutron HTTP fault mapping]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/faults.py#L19-L29
[Neutron response attribute filtering]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/api/v2/base.py#L159-L192
[Neutron external network definition]: https://github.com/openstack/neutron-lib/blob/5.0.0/neutron_lib/api/definitions/external_net.py#L37-L50
[Neutron network read policy]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/conf/policies/network.py#L195-L216
[Neutron network write policy]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/conf/policies/network.py#L283-L294
[Neutron update and delete authorization]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/api/v2/base.py#L577-L598
[Neutron network ownership check]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/api/v2/base.py#L777-L796
[Neutron gateway response]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/l3_db.py#L237-L256
[Neutron gateway mode response]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/l3_gwmode_db.py#L35-L76
[Neutron SNAT default]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/conf/db/l3_gwmode_db.py#L19-L23
[Neutron dictionary validators]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py
[Neutron gateway replacement]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/l3_db.py#L464-L586
[Neutron router deletion]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/l3_db.py#L639-L681
[Neutron gateway attribute]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/l3.py#L92-L104
[Neutron gateway mode attribute]: https://github.com/openstack/neutron-lib/blob/5.0.0/neutron_lib/api/definitions/l3_ext_gw_mode.py#L39-L50
[Neutron router gateway policy]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/conf/policies/router.py#L105-L157
[Neutron router gateway update policy]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/conf/policies/router.py#L272-L322
[Neutron route address collection]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/extraroute_db.py#L97-L124
[Neutron gateway route check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L432-L455
[Neutron gateway validation]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/l3_db.py#L413-L457
[Neutron route validation]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/extraroute_db.py#L83-L124
[Neutron gateway subnet checks]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/l3_db.py#L709-L738

[Neutron description attribute]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
[Neutron description validator]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/validators/__init__.py#L318-L337
[Neutron description validation]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/attributes.py#L208-L237
[Neutron description filter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
[Neutron description query parsing]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L77-L145
[Neutron standard router attributes]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/models/l3.py#L48-L70

[Neutron router collection filters]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/l3_db.py#L687-L700
[Neutron owner column alias]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_base.py#L25-L45
[Neutron project visibility]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L153-L187
[Neutron router ID filter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/l3.py#L65-L70
[Neutron gateway mode update]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_gwmode_db.py#L50-L78
[Neutron SNAT rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/router.py
[Neutron boolean conversion]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py#L29-L42
[Neutron fixed IP validator]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py#L822-L864
[Neutron gateway port creation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L374-L455
[Neutron gateway address update]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L562-L606
[Neutron fixed IP update matching]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py#L484-L559
[Neutron fixed IP subnet selection]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py#L410-L449
[Neutron external fixed IP rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/router.py#L144-L157
[Neutron field selection]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L290-L345
[Neutron router port records]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1050-L1111
[Neutron router port lookup]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/ports.py#L649-L686
[Neutron route validator]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py
[gateway port foreign key]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/models/l3.py
[Neutron IPv6 port rule]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py
[Neutron automatic addresses]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_pluggable_backend.py#L295-L350
[Neutron owner check]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/attributes.py
[router-enable-snat definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/router_enable_snat.py

[Neutron member action]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L225-L272
