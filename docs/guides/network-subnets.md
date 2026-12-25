# Neutron subnets

Use the [Networking sandbox](network.md) to discover the endpoint,
authenticate, and create the network for these subnet operations.

## Add an IPv4 subnet

The subnet collection supports `POST` and `GET` at
`/network/v2.0/subnets`. Use `GET` or `DELETE` on that path followed by the
subnet ID to read or remove a subnet. Gophercloud provides `subnets.Create`,
`subnets.List`, `subnets.Get`, and `subnets.Delete` for these requests.

Subnet detail, metadata update, and deletion decode the subnet ID in the
URL once. Equivalent encoded UUIDs address the same subnet;
double-encoded IDs retain their literal percent sequence and return
`404`. JSON names and resource references stay literal. See
[URI equivalence], [URI decoding], and the [Neutron subnet CRUD implementation].

Create a subnet on a network owned by the token's project. Send `network_id`,
`ip_version: 4`, and an IPv4 `cidr` with a prefix length from 1 through 32.
The optional name defaults to an empty string and `enable_dhcp` defaults to
`true`. Prefixes `/31` and `/32` require DHCP to be disabled; see the
[narrow-prefix scenario](#allocate-ports-on-31-and-32-subnets). SandStack
normalizes the prefix. For `/1` through `/30`, the default gateway is the
first usable address. An address without a prefix length is a single host,
`/32` or `/128`, as in [Neutron CIDR conversion]. Any other `cidr` that is
not an address and prefix returns `400` `InvalidInput` with
`Invalid input for operation: 192.0.2.0/33 is not in a CIDR format.`
Overlapping subnets on one network receive `400` `InvalidInput` with
`Invalid input for operation: Requested subnet with cidr: {cidr} for network: {network_id} overlaps with another subnet.`

Set `dns_nameservers` to an ordered array of up to five distinct IPv4
addresses when creating a subnet. The default is an empty array. With
Gophercloud v2.15.0, set `subnets.CreateOpts.DNSNameservers` and read the
field on each `Subnet` returned by `subnets.Get` or `subnets.List`. See
the [subnet create reference] and [Gophercloud subnet options].

Network reads include the IDs of their subnets. Deleting a subnet removes
its ID from the network. Deleting a network also deletes its subnets.
Deleting a subnet with allocated addresses returns `409` `SubnetInUse` with
`Unable to complete operation on subnet {subnet_id}: One or more ports have an IP allocation from this subnet.`
Deleting a network with ports returns `409` `NetworkInUse` with
`Unable to complete operation on network {network_id}. There are one or more ports still in use on the network, id for these ports is: {port_ids}.`,
where the port IDs are sorted and joined with commas.

Ports owned by `network:dhcp`, `network:distributed`, or
`network:floatingip_agent_gateway` block neither deletion and are not listed in
the message. Deleting the network deletes them, and deleting the subnet removes
its addresses from them. See the [automatically deleted port owners] and
[subnet deletion].

[automatically deleted port owners]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/common/_constants.py#L78-L87

A non-admin network owner does not see another project's subnet on the network
unless the network is shared with the owner or external. Port creation skips
it, and naming it in `fixed_ips` returns `404` `SubnetNotFound`. [Deleting the
network] then removes the other subnets, keeps the network and returns `500`
`HTTPInternalServerError`. An administrator can delete it.

A `fixed_ips` update is scoped the same way. A non-admin network owner cannot
add an address from such a subnet: naming it returns `404` `SubnetNotFound`,
and an address alone returns `400` `InvalidIpForNetwork`. Addresses the port
already has stay when the request lists them. See the [Neutron candidate subnet query].

[Neutron candidate subnet query]: https://github.com/openstack/neutron/blob/93b49a8f/neutron/objects/subnet.py#L474-L477
[Deleting the network]: https://github.com/openstack/neutron/blob/93b49a8f/neutron/db/db_base_plugin_v2.py#L598-L645
A sandbox reset clears created subnets.

### Describe a subnet

Set `subnets.CreateOpts.Description` in Gophercloud v2.15.0 to annotate a
subnet. Create, detail, update, and list responses include `description`,
defaulting to an empty string. Use a `subnets.UpdateOpts.Description`
pointer to replace it, an empty string to clear it, and nil to preserve it.

Descriptions preserve whitespace, line breaks, and literal percent and
plus characters, with a limit of 255 Unicode code points. Null, non-string
values, and longer strings return `400 HTTPBadRequest` in the
`NeutronError` wrapper. Rejected requests preserve the subnet, its network,
and allocated ports. See the [Neutron description attribute], [Neutron
description validator], and [Neutron description validation].

Use `subnets.ListOpts.Description` for exact filtering. Repeated raw
`description` values match any of them and combine with the other filter
keys. Raw `description=` selects empty descriptions, following Neutron
with `empty-string-filtering` enabled. SandStack supports this subset
without advertising the entire extension. Pagination retains the filters.
See the [Neutron description filter] and [Neutron description query parsing].

This scenario follows Neutron
`0ad890364c4c5d718332c53acf79240f41d1b440` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
default-branch commits. See the [Neutron standard subnet attributes] and
[Neutron description response]. Description fields are supported on the
implemented networking resources. See [extension discovery](network-extensions.md)
for advertised aliases.

### Choose an IPv4 subnet gateway

Set `gateway_ip` at creation to choose the subnet gateway. For `/1`
through `/30`, omitting it selects the first usable address. Send JSON `null` to create a subnet
with no gateway. In Gophercloud v2.15.0, set `subnets.CreateOpts.GatewayIP`
to a pointer to the address, or leave it nil for the default. A pointer
to an empty string sends JSON `null`. See the [subnet create reference] and
[Gophercloud gateway encoding].

An IPv4 gateway within the subnet is excluded from the default allocation
pools. An interior gateway splits the usable range into two pools. A
gateway outside the subnet is accepted, and the entire usable range is
available by default, as it is when there is no gateway. An IPv6 address
or the subnet's own network or broadcast address returns `400`. A custom
pool containing the gateway returns `409`. See the [Neutron gateway
validation], [Neutron gateway pool generation], and [Neutron allocation
pool gateway check].

SandStack uses this gateway as subnet metadata and to allocate an address
for a router interface attached by subnet ID.

Use `PUT /network/v2.0/subnets/{subnet_id}` with `gateway_ip` in the
`subnet` object to change the gateway. Use `subnets.UpdateOpts.GatewayIP`
with `subnets.Update`. A nil pointer omits the field. A pointer to an
empty string sends JSON `null`, which clears the gateway. A gateway-only
update preserves the existing allocation pools and port IPs. A later router
attachment by subnet ID uses the new gateway when it is within the subnet.
See the [subnet update reference], [Gophercloud gateway update encoding],
and [Neutron gateway update].

Changing or clearing a gateway currently assigned to a router interface
returns `409` with `GatewayIpInUse`. Sending the same gateway succeeds.
A new gateway within a pool that applies after the update returns `409`
with `GatewayConflictWithAllocationPools`. See the [Neutron gateway
validation] and [Neutron gateway update].

### Set IPv4 allocation pools

At subnet creation, send `allocation_pools` with one or more `start`
and `end` pairs. Set the ranges with `subnets.CreateOpts.AllocationPools`
in Gophercloud v2.15.0. Omit the field or send `[]` or `null` to derive
the default pool. For `192.0.2.0/24` with gateway `192.0.2.1`, it spans
`192.0.2.2` through `192.0.2.254`. See the [subnet create reference],
[Gophercloud subnet options], and [Neutron allocation pool defaults].

Both endpoints are inclusive. A malformed, reversed, or out-of-bounds
range returns `400`. For `/1` through `/30`, a range containing the
network or broadcast address is out of bounds. `/31` and `/32` pools
include their endpoints as described below. A range that contains the
gateway returns `409`.
Ranges that share any address, including an endpoint, return `409`
with `OverlappingAllocationPools`. Adjacent ranges are valid and stay
separate. See the [Neutron allocation pool bounds] and [Neutron allocation
pool gateway check].

The fixture returns pools in ascending order by start address. Automatic
allocation chooses the lowest free address across all pools and skips
gaps. An explicit `fixed_ips` request can select a valid, free IPv4
address in a gap. See the [Neutron IP allocation validation] and
[Neutron automatic allocation].

To replace the pools, send `allocation_pools` in a subnet `PUT`. Omit the
field to preserve the existing pools. In Gophercloud v2.15.0, set
`subnets.UpdateOpts.AllocationPools` to a nonempty slice. To clear the
pools, send `[]` or `null` in a raw request. The SDK omits an empty slice.
After clearing, automatic allocation returns `409`. An explicit request
can still claim a valid, free IPv4 address in the subnet. Existing port
IPs stay allocated, including those outside the replacement ranges.
See the [subnet update reference], [Neutron pool replacement], and
[Neutron pool input conversion].

You can update `gateway_ip` and `allocation_pools` in the same request.
SandStack checks the resulting gateway against the resulting pools and
applies both changes together. If validation fails, the subnet retains
its previous configuration. See the [Neutron gateway update].

### Filter the subnet list

`GET /network/v2.0/subnets` lists subnets in the token's project and the
subnet of the external network. `admin` and `service` tokens list every
project's subnets; see [Networking policy](network-policy.md#administrator-access). Filter by `id`, `name`, `description`,
`project_id`, `tenant_id`, `ip_version`, `network_id`, `cidr`, `gateway_ip`, or
`enable_dhcp`. A repeated key matches any of its values. Different keys must all match,
and an omitted key leaves that field unrestricted. A CIDR filter
drops its host bits, so both `192.0.2.0/24` and `192.0.2.10/24` match a
subnet with CIDR `192.0.2.0/24`. The part after the slash can also be a
netmask or a host mask, and an address without it stands for that single
address. A value that is not a CIDR returns `400 InvalidInput` with
`Invalid input for operation: {value} is not in a CIDR format.` See the
[Neutron CIDR filter]. SandStack returns `400` for unsupported
query keys and invalid DHCP filter values. The
[tag filters](network-tags.md#filter-lists-by-tag) also apply. See the
[subnet list reference], [Neutron subnet schema], [Neutron filter parser],
and [Neutron query filters].

`fields` on the subnet list and detail keeps only the named attributes, as
in [Neutron's user filter]. Repeat the parameter to name several. Names the
subnet does not have, including an empty value, match nothing, so `?fields=`
returns empty objects. Attributes the caller's policy hides
stay hidden even when named. `fields` is preserved in page links. Subnet
detail validates other query parameters [as a show
does](network.md#query-parameters-on-a-show).

The `id` and `gateway_ip` filters match exact values, except that an IPv6
`gateway_ip` is [compressed][Neutron address conversion] first. Gateway updates
take effect in the next list request. Malformed IDs and addresses that
decode successfully return no matches, as do empty values and the
literal `null`. To include subnets with no gateway, omit `gateway_ip`.

In Gophercloud v2.15.0, pass `ID`, `Name`, `Description`, `ProjectID`,
`TenantID`, `IPVersion`, `NetworkID`, `CIDR`, `GatewayIP`, or `EnableDHCP` in
`subnets.ListOpts` to `subnets.List`. Set `EnableDHCP`
to a pointer to `false` to select subnets with DHCP disabled. Leave the
pointer nil to include both DHCP states. See the [Gophercloud subnet options].

The `project_id` and `tenant_id` filters both match the subnet's owner.
Repeated values within each key are alternatives; both keys must match
when supplied together. Conflicting aliases return an empty list.
Owner filters narrow the existing visible set: another project's private
subnets remain hidden, while its visible external subnet or a subnet on a
network it [shares](network-rbac.md) with the token's project can match
its owner. An unscoped token sees subnets of external networks and of
networks shared with all projects.
Owner query values are literal strings and do not use body length
validation. Empty owner values match no subnets, following the
`empty-string-filtering` subset described above. See the [Neutron subnet
collection filters], [Neutron subnet object conversion], [Neutron object
field conversion], [Neutron owner column alias], [Neutron query filters],
and [Neutron subnet visibility]. The [Neutron subnet read policy] permits
these shared and external subnet reads. [Tokens without a
project](network-policy.md#tokens-without-a-project) covers the other scopes.

Use `subnets.ListOpts.IPVersion` to filter by IP version. SandStack
`4` selects visible IPv4 subnets
and `6` matches none. The SDK omits a zero value; a raw `ip_version=0`
query matches none. Other converted integers such as `5` and `-1` also
match none because query conversion does not use the body's `[4, 6]`
validator. Repeated version values are alternatives and combine with
other selectors. See the [Neutron subnet IP version filter].

Integer conversion accepts decimal digits, an optional ASCII sign,
leading zeros, surrounding whitespace, single underscores between digits,
and Unicode decimal digits. The decimal repertoire follows CPython 3.14
and Unicode 16, independently of the Go compiler version. For example,
URL-encoded `+004` and `４` both select IPv4 subnets. Non-integers such as `4.0` return `400` with
`InvalidInput`, message `Invalid input for operation: '4.0' is not an integer.`,
and empty `detail` in the `NeutronError` wrapper. Any malformed repeated
value rejects the entire query. An explicit empty value also fails under
the supported empty-string filtering subset. Pagination preserves the
original version query values. These checks cover ordinary integer
values; native interpreter limits and database overflow behavior for
extreme magnitudes are outside this scenario. See the [Neutron integer converter], [Neutron
integer error], and [Neutron filter parser].

### Select subnets by name order

See [name-sorted subnet selection](network-subnet-name-sort.md) for
ascending or descending name pages followed by explicit port allocation.
Equal names retain ID ascending in both directions, and renames change
subsequent list positions.

### Page through the subnet list

Use a positive `limit` to page through matching subnets. The default order
is ascending ID.
An optional `marker` starts the page after that subnet. Send
`page_reverse=true` to get the page immediately before the marker, or
omit the marker to get the last page. Results preserve the requested presentation order
in both directions, including name sorting. A subnet visible to the token can serve as a marker
even if current filters exclude it. An unknown or inaccessible marker
is treated as omitted, so the request returns the first or last page with
`200`. See the [Neutron pagination reference], [Neutron subnet paging],
and [Neutron object marker lookup].

`subnets_links` holds absolute `next` and `previous` links that preserve
the page size and all filters, including repeated values. Link presence
and markers follow the [network page links](network.md#page-links).
Omit `limit` or use `0` for an unpaged response without links. Invalid limits return `400`.
A repeated `limit`, `marker`, or `page_reverse`
uses its last value. Only `true`, matched without regard to letter case,
enables reverse navigation.

In Gophercloud v2.15.0, set `Limit` and optionally `Marker` in
`subnets.ListOpts`. The pager from `subnets.List` follows `next` links
when you call `AllPages`. Read `subnets_links` from the raw response and
follow a `previous` URL with `ServiceClient.Get` to navigate backward.
See the [Gophercloud subnet options] and [Gophercloud subnet page links].

### Retry subnet selection

Use the [one-shot subnet list failure](subnet-list-fault.md) to exercise
an explicit retry before selecting a subnet for port allocation.

### Update subnet metadata

Send `PUT /network/v2.0/subnets/{subnet_id}` with a `subnet` object to
update `name`, `description`, `enable_dhcp`, `dns_nameservers`,
`host_routes`, `gateway_ip`, or `allocation_pools` on a subnet owned by
the token's project. A successful request returns `200` with the updated
subnet. Omitted fields keep their values. Use an empty string to clear
the name or description, or `false` to disable the DHCP flag. Pass `Name`,
`Description`, and `EnableDHCP` pointers in `subnets.UpdateOpts` to
`subnets.Update`.
See the [subnet update reference].

To replace the DNS nameservers, pass a pointer to the new slice in
`subnets.UpdateOpts.DNSNameservers`. Pass a pointer to an empty slice to
send `dns_nameservers: []` and clear the list. A nil pointer omits the
field and preserves the list. See the [Gophercloud subnet options].
A raw HTTP request can also send `null` to clear the list.
Invalid, duplicate, or excess entries return `400` and leave the subnet
unchanged. The limit matches the [Neutron DNS nameserver default].

SandStack records the DHCP flag and DNS nameservers as metadata. The
subnet's existing IPv4 allocations and router attachment remain in place.
The CIDR is set when the subnet is created.

### Configure IPv4 host routes

Set `host_routes` when creating a subnet or replace all host routes in a
subnet update. Omit the field during an update to preserve the list, or
pass `[]` or `null` to clear it. Subnet detail and list responses include
`host_routes`, which is empty by default. In Gophercloud v2.15.0, use
`subnets.CreateOpts.HostRoutes` on create and `subnets.UpdateOpts.HostRoutes`
on update. Pass a pointer to an empty slice to clear the list. Read the
routes from `Subnet.HostRoutes`. See the [Neutron host route schema] and
[Gophercloud subnet options].

Each entry has exactly two fields, `destination` and `nexthop`. Use a
canonical IPv4 destination prefix with host bits set to zero and an IPv4
next-hop address. Loopback destinations are invalid. A next hop may be
outside the subnet. A destination may appear more than once with different
next hops. SandStack accepts up to 20 distinct destination and next-hop
pairs. Invalid entries, duplicate pairs, and excess routes return `400`.
Compare routes as a set because response order is unspecified. SandStack
stores these routes as subnet metadata. See the [Neutron host route
validation], [Neutron host route limit], and [Neutron subnet IP validation].

### Read the external subnet

The fixture's external network `public` has one subnet, `public-subnet`,
with CIDR `203.0.113.0/24`. Neutron lets every project read subnets of
external networks, so `subnets.List` and `subnets.Get` return it to any
project token, with the administrative project as `project_id`. Filter by
the network ID to list only it, or by your own network ID to leave it out.
See the [Neutron subnet read policy] and [Neutron external subnet rule].

The project cannot change the external subnet. `PUT` and `DELETE` on it
return `403` with `PolicyNotAuthorized`, because Neutron reports a policy
failure on a readable resource instead of hiding it. A project's
port request on the external network returns `404`, while an
administrator's creates the port. See the [Neutron subnet update policy], [Neutron subnet delete policy],
[Neutron update authorization], and [Neutron delete authorization].

## IPv6 subnets and dual-stack ports

Send `ip_version: 6` with an IPv6 `cidr`. Without `gateway_ip` the gateway is
the network address, and the allocation pool runs from the next address to the
end of the prefix. `ipv6_address_mode` and `ipv6_ra_mode` accept `slaac`,
`dhcpv6-stateless`, `dhcpv6-stateful` or `null`; when both are set they must
match, and either requires `enable_dhcp`. `slaac` and `dhcpv6-stateless`
require a `/64` CIDR. The modes cannot be updated, and DHCP cannot be
disabled while one is set. Subnet lists filter on both modes. CIDR, gateway,
nameserver and host route addresses must match `ip_version`. DHCP requires a
prefix of at most `/126`. See the [IPv6 subnet validation],
[default gateway] and [pool generation].

A port created without `fixed_ips` takes one address from the IPv4 subnets and
one from the IPv6 subnets of its network, and fails when either family has
subnets but no free address ([port allocation]).
[Service subnets](#reserve-subnets-with-service-types) narrow both families,
automatic addresses included. Gophercloud sets
`subnets.CreateOpts.IPv6AddressMode` and `IPv6RAMode`. An IPv6 subnet can also
use [prefix delegation](network-subnet-pools.md#delegate-an-ipv6-prefix).

### Automatic addresses

Every port on a network with a `slaac` or `dhcpv6-stateless` subnet holds the
EUI-64 address that its MAC address forms on that subnet. Ports of the router
interface and centralized SNAT
[device owners](https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/constants.py#L80-L86)
are excepted: they are given an ordinary address when one is asked for. Creating the subnet adds the address to existing ports, changing the
MAC address replaces it, and a `fixed_ips` update keeps it. Choosing another
address on such a subnet returns `400 AllocationOnAutoAddressSubnet`. Deleting
the subnet removes the addresses instead of returning `SubnetInUse`. See
[automatic address allocation], [automatic addresses on existing ports] and
[subnet deletion].

Floating IPs come from IPv4 subnets of the external network. A network
without one returns `400 BadRequest`, and naming an IPv6 `subnet_id` returns
`400 ExternalIpAddressExhausted` ([floating IP address family]).

[Router interfaces](network-routers.md#ipv6-subnets) accept IPv6 subnets
whose router advertisements do not come from an external router.

[automatic address allocation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_pluggable_backend.py#L295-L350
[automatic addresses on existing ports]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_pluggable_backend.py#L556-L620
[subnet deletion]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1156-L1215
[floating IP address family]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1529-L1582
[IPv6 subnet validation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L392-L455
[default gateway]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py#L55-L63
[pool generation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/ipam/utils.py#L50-L90
[port allocation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_pluggable_backend.py#L249-L293

## Allocate ports on /31 and /32 subnets

The named scenario uses Gophercloud v2.15.0 to create an owned private
network, add a small IPv4 subnet with DHCP and gateway disabled, fill its
address pool, delete one port, and retry. Create the subnet with
`EnableDHCP` pointing to `false` and `GatewayIP` pointing to an empty
string; the latter sends `gateway_ip: null`.

| Subnet | Default allocation pool with no gateway |
|---|---|
| `192.0.2.0/31` | `192.0.2.0` through `192.0.2.1` |
| `192.0.2.8/32` | `192.0.2.8` only |

Each endpoint is included. Explicit allocation pools may also include
these same addresses. With one subnet on a network, `ports.Create` can
omit `fixed_ips` for automatic allocation. After all addresses are in
use, another create returns `409 IpAddressGenerationFailure` with
`No more IP addresses available on network <network_id>.` Deleting one
port frees its address, and a retry reuses that sole free address.
Existing ports and subnet state remain unchanged by exhaustion. The
wire diagnostic follows the [pool exhaustion error].

Neutron's ordinary allocator samples pool addresses. SandStack allocates
deterministically, so compatibility checks compare the allocated address
set and the reuse of a single available address. These behaviors follow
[narrow pool generation], the [upstream pool cases], and [automatic IPAM allocation].

Explicit fixed-IP validation has different boundaries from automatic
allocation. With `subnet_id` supplied, explicitly requesting the lower
`/31` endpoint or the sole `/32` address returns `400 InvalidIpForSubnet`:
`IP address <IP> is not a valid IP for the specified subnet.` The upper
`/31` endpoint is valid when free. Without a subnet ID, an IPv4 address outside the valid addresses of all
network subnets returns `400 InvalidIpForNetwork` with
`IP address <IP> is not a valid IP for any of the subnets on the specified network.`
See [explicit IP validation], [port address errors], and
[netaddr broadcast semantics].

DHCP remains incompatible with these prefixes. Creating a `/31` or
`/32` with `enable_dhcp: true`, or enabling it on an existing subnet,
returns `400 InvalidInput` with
`Invalid input for operation: Subnet has a prefix length that is incompatible with DHCP service enabled.`
A rejected update leaves the subnet unchanged. See [narrow DHCP validation].

Gateway metadata also follows separate native rules, with DHCP disabled:

| Gateway input | `/31` | `/32` |
|---|---|---|
| Explicit `null` | Accepted; both addresses are available. | Accepted; the sole address is available. |
| Omitted | `409 IpamValueInvalid`: the generated upper endpoint is invalid as a gateway. | Accepted with a gateway one address above the host, outside the prefix, when that address fits IPv4. |
| Explicit in-prefix endpoint | `400 InvalidInput`. | `400 InvalidInput`. |
| Explicit IPv4 address outside the prefix | Accepted. | Accepted. |

The generated `/31` failure message is
`Gateway IP <gateway> cannot be the network or broadcast IP address <CIDR>`
without a final period. Explicit endpoint gateways return
`Invalid input for operation: Gateway is not valid on subnet.`
For `255.255.255.255/32`, omitting the gateway overflows the native IPv4
arithmetic and returns `500 HTTPInternalServerError` with
`Request Failed: internal server error while processing your request.`
An explicit null gateway supports that maximal singleton, including safe
exhaustion and address reuse. Failed creation leaves the parent network
unchanged. See [default gateway generation], [IPAM gateway validation],
[netaddr address addition], and [native unexpected error conversion].

The scenario covers private IPv4 subnet and port data APIs. It adds no
IPv6 or narrow-prefix router/Floating IP dataplane contract.

## Reserve subnets with service types

A subnet takes `service_types`, a list of device owners, on create and update.
Any caller who may write the subnet [may set it](network-policy.md#rules). An address for a port is then taken only from subnets
that list the port's `device_owner` or list nothing, preferring those that list
it. Router gateways, router interfaces, floating IPs, and server ports follow
the same selection. A port create request selects as a port without an owner.

When no subnet of the network qualifies, the request returns
`409 IpAddressGenerationFailureNoMatchingSubnet`. Naming a subnet that does not
qualify while another one does returns `400 InvalidInput`. Updating
`service_types` does not move existing addresses.

Each entry must start with `network:`, `neutron:`, `baremetal:`, `manila:`, or
`compute:`; otherwise the request returns `400 InvalidSubnetServiceType`.
SandStack stores a repeated entry once. See the [service type validator], the
[subnet selection query], and the [address allocation].

Subnets also accept and report the boolean `dns_publish_fixed_ip`, which
defaults to `false`. SandStack publishes no DNS records, and it accepts the
related network, port, and floating IP attributes
[without storing them](network-extensions.md#send-dns-attributes). See the
[DNS publishing definition].

[service type validator]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py#L1492-L1520
[subnet selection query]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/subnet.py#L170-L196
[address allocation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_pluggable_backend.py#L255-L292
[DNS publishing definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/subnet_dns_publish_fixed_ip.py

## Subnet quota exhaustion

Use the [subnet quota scenario](network-quotas.md#exercise-subnet-quota-exhaustion)
to observe a `409 OverQuota`, free capacity by deleting a subnet, and retry
through Gophercloud. The project limit defaults to 100 and can be overridden
through a dedicated SandStack administrator control.

## Verification

Narrow-prefix checks use Gophercloud and raw HTTP to compare complete
allocation pools, allocated address sets, exhaustion/reuse, explicit IP
errors, gateway metadata, DHCP create/update failures, and unchanged
resources on rejection. Ordinary `/30` regressions verify the native
network-specific exhaustion message and address-specific invalid-IP
messages. Application tests cover explicit pool bounds, safe maximum
IPv4 iteration, and address-error context for public create/update,
router gateways, and Floating IPs. Source revisions are Neutron
`4d42ed43b40574400da4b931716a50e9752c5fe9`, neutron-lib
`5da6489a724035ee44107a2ef114e157c08bff62`, and netaddr `1.3.0`.
These are source-backed SandStack checks; no reference deployment was run.

Description tests exercise Gophercloud create, read, update, clearing, and
filtered lists while preserving gateway, allocation pools, DNS, routes,
DHCP, tags, and allocated ports. Raw HTTP checks cover the default field,
Unicode limits, rejected-request preservation, literal and repeated
filters, pagination, and external-subnet permissions. Parent-network
detail failures remain pending across subnet operations. These
source-backed checks run against SandStack without a reference OpenStack
deployment.

Owner-filter tests exercise both Gophercloud aliases, private-project
isolation, visible external subnets, and the existing unscoped view.
Raw HTTP checks cover repeated values, conflicting aliases, literal query
values, and next/previous pagination retaining both aliases. Lists leave
a scheduled parent-network detail failure pending; one network detail
read consumes it and a retry sees the unchanged network. These
source-backed checks use Neutron
`0ad890364c4c5d718332c53acf79240f41d1b440` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
default-branch commits, against SandStack without a reference OpenStack
deployment.

IP-version tests use Gophercloud and raw HTTP to select IPv4 subnets,
combine converted and repeated values with other selectors, preserve
private/external visibility, and retain version queries through
next/previous pagination. They check exact conversion failures, whole
query rejection for mixed valid and invalid values, unchanged state, and
a parent-network detail failure surviving valid and invalid lists before
one failure and a baseline retry. Parser unit checks cover integer
syntax and Unicode decimal digits. These source-backed checks use the
same Neutron and neutron-lib revisions as the owner-filter tests against
SandStack, without a reference OpenStack deployment.

Run `go test ./...` to check subnet lifecycle, filters, allocation pools,
and gateway changes through Gophercloud. The raw HTTP tests use the
[subnet create reference], [subnet list reference], and [subnet update
reference] to check request and response behavior.

Subnet tests verify DNS nameserver order, replacement, clearing, omission,
and validation against the [subnet update reference], [Neutron subnet schema],
and [Neutron nameserver validation].
The subnet host route scenario checks creation and reads, replacement,
omission, clearing, and invalid updates against the [Neutron host route
schema] and [Neutron host route validation].
Gateway update tests check pool and port address preservation, conflicts,
and attachment with the updated gateway.

Encoded-path regressions exercise subnet detail, update, and deletion
through Gophercloud and raw HTTP. They check literal names, DHCP updates,
unchanged port allocations, in-use deletion guards, body validation,
double encoding, and existing visibility and write boundaries. These
checks follow Neutron `1f87c5161e006615cdfb487e385db0e1e693d1f8` and
neutron-lib `e41f4032161fb41dcef9c751c015592ebe769734`, verified as the
latest upstream commits when added. They run against SandStack without a
reference OpenStack deployment.

[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Neutron subnet CRUD implementation]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/db_base_plugin_v2.py#L1016-L1217
[subnet create reference]: https://docs.openstack.org/api-ref/network/v2/#create-subnet
[Neutron subnet read policy]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/conf/policies/subnet.py#L123-L144
[Neutron external subnet rule]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/conf/policies/subnet.py#L59-L64
[Neutron subnet update policy]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/conf/policies/subnet.py#L186-L199
[Neutron subnet delete policy]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/conf/policies/subnet.py#L249-L263
[Neutron update authorization]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/api/v2/base.py#L665-L683
[Neutron delete authorization]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/api/v2/base.py#L577-L598
[Gophercloud gateway encoding]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/subnets/requests.go#L158-L169
[Gophercloud gateway update encoding]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/subnets/requests.go#L234-L244
[Neutron gateway validation]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L701-L824
[Neutron gateway update]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L1024-L1106
[Neutron gateway pool generation]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/ipam/utils.py#L54-L84
[Neutron allocation pool defaults]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/ipam/drivers/neutrondb_ipam/driver.py#L62-L86
[Neutron pool replacement]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/ipam/drivers/neutrondb_ipam/driver.py#L289-L298
[Neutron pool input conversion]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/converters.py#L183-L202
[Neutron allocation pool bounds]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/ipam_backend_mixin.py#L296-L359
[Neutron allocation pool gateway check]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/ipam_backend_mixin.py#L465-L470
[Neutron automatic allocation]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/ipam/drivers/neutrondb_ipam/driver.py#L161-L224
[subnet list reference]: https://docs.openstack.org/api-ref/network/v2/#list-subnets
[Neutron pagination reference]: https://docs.openstack.org/api-ref/network/v2/#pagination
[Neutron subnet paging]: https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/db/db_base_plugin_common.py#L317-L327
[Neutron object marker lookup]: https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/objects/base.py#L132-L141
[Gophercloud subnet page links]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/subnets/results.go#L177-L196
[subnet update reference]: https://docs.openstack.org/api-ref/network/v2/#update-subnet
[Neutron filter parser]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L77-L123
[Neutron query filters]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
[Neutron subnet schema]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/subnet.py#L42-L119
[Neutron host route schema]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/subnet.py#L105-L111
[Neutron host route validation]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/validators/__init__.py#L904-L939
[Neutron subnet IP validation]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L701-L755
[Neutron host route limit]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/common.py#L64-L67
[Neutron nameserver validation]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/validators/__init__.py#L867-L901
[Neutron DNS nameserver default]: https://docs.openstack.org/neutron/2026.1/configuration/neutron.html#DEFAULT.max_dns_nameservers
[Gophercloud subnet options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/subnets/requests.go
[Neutron IP allocation validation]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/ipam/drivers/neutrondb_ipam/driver.py#L137-L155

[Neutron description attribute]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
[Neutron description validator]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/validators/__init__.py#L318-L337
[Neutron description validation]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/attributes.py#L208-L237
[Neutron description filter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
[Neutron description query parsing]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L77-L145
[Neutron standard subnet attributes]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/models_v2.py#L198-L261
[Neutron description response]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/standardattrdescription_db.py#L19-L29

[Neutron subnet collection filters]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/db_base_plugin_common.py#L317-L327
[Neutron subnet object conversion]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/objects/subnet.py#L338-L346
[Neutron object field conversion]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/objects/base.py#L511-L534
[Neutron owner column alias]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_base.py#L25-L45
[Neutron subnet visibility]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/models_v2.py#L251-L260
[Neutron subnet read policy]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/conf/policies/subnet.py#L123-L143
[Neutron subnet IP version filter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/subnet.py#L48-L53
[Neutron integer converter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/converters.py#L61-L76
[Neutron integer error]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/exceptions/__init__.py#L402-L411

[narrow pool generation]: https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/ipam/utils.py#L50-L78
[upstream pool cases]: https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/tests/unit/ipam/test_utils.py#L84-L93
[automatic IPAM allocation]: https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/ipam/drivers/neutrondb_ipam/driver.py#L161-L249
[explicit IP validation]: https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/ipam/utils.py#L20-L47
[netaddr broadcast semantics]: https://github.com/netaddr/netaddr/blob/1.3.0/netaddr/ip/__init__.py#L1098-L1109
[narrow DHCP validation]: https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/db/db_base_plugin_v2.py#L728-L746
[default gateway generation]: https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/db/ipam_backend_mixin.py#L55-L63
[IPAM gateway validation]: https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/ipam/requests.py#L131-L148
[netaddr address addition]: https://github.com/netaddr/netaddr/blob/1.3.0/netaddr/ip/__init__.py#L451-L463
[native unexpected error conversion]: https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/api/api_common.py#L514-L521

[pool exhaustion error]: https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L419-L425
[port address errors]: https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L309-L332

[Neutron's user filter]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/userfilters.py#L17-L51
[Neutron CIDR filter]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_common.py#L317-L327
[Neutron address conversion]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/converters.py#L205-L244
[Neutron CIDR conversion]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py#L229-L244
