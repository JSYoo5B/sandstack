# Neutron ports

Use the [Networking sandbox](network.md) to authenticate and create a
private network. [Add an IPv4 subnet](network-subnets.md#add-an-ipv4-subnet)
before testing address allocation. The client uses the network's ID and
supplies a subnet ID when choosing a specific allocation pool.
To connect an existing port to a router, follow the
[router interface guide](network-routers.md#attach-and-remove-a-router-interface).

Port detail, update, and deletion decode the port ID in the URL once.
Equivalent encoded UUIDs address the same port; double-encoded IDs keep
their literal percent sequence and return `404`. JSON names and UUID
references stay literal. See [URI equivalence], [URI decoding], the
[Neutron port CRUD implementation], and [Neutron port attributes].

### Select port attributes

`fields` on the port list and detail keeps only the named attributes, as
in [Neutron's user filter]. Repeat the parameter to name several. Names the
port does not have, including an empty value, match nothing, so `?fields=`
returns empty objects. Attributes the caller's policy hides
stay hidden even when named. `fields` is preserved in page links. Port
detail validates other query parameters [as a show
does](network.md#query-parameters-on-a-show).

## Describe a port

Set `ports.CreateOpts.Description` in Gophercloud v2.15.0 to annotate a
new port. Create, detail, update, and list responses include `description`,
which defaults to an empty string. Use a non-nil
`ports.UpdateOpts.Description` pointer to replace it, including an empty
string to clear it. Omit the field to retain the existing value.

Descriptions accept up to 255 Unicode code points. Whitespace, line
breaks, combining characters, and literal percent or plus characters are
preserved. Null, non-string values, and longer strings return `400` with
`HTTPBadRequest` in the `NeutronError` wrapper. A rejected request leaves
the port and address allocation unchanged. See the [Neutron description
attribute], [Neutron string validator], and [Neutron attribute validation].

Set `ports.ListOpts.Description` for an exact description filter. Raw
`description=` selects empty descriptions. Repeated `description` values
match any of them, and other filter keys must also match. Pagination keeps
these filters. See the [Neutron description filter] and [Neutron filter
parsing]. Empty-description filtering follows Neutron with
`empty-string-filtering` enabled; SandStack supports it for ports without
advertising the complete extension. Description changes
preserve the port's address, MAC, security settings, and tags.

Description fields are supported on the implemented networking resources.
See [extension discovery](network-extensions.md) for advertised aliases.

## Configure PXE boot options

Use [extra DHCP options](network-port-extra-dhcp-options.md) to store
per-port boot metadata through Gophercloud create and update extensions.
The sandbox returns this configuration without running a DHCP server.

## Choose security groups for a new port

Omit `security_groups` when creating an ordinary port to attach the
project's default security group, which is created first if the project
has none. A list of group UUIDs attaches exactly
those groups, and an explicit `[]` or `null` creates a port without groups.
In Gophercloud, use `ports.CreateOpts.SecurityGroups`, which accepts a
pointer to a slice. Port responses include the `security_groups` array.
A value that is not a list of distinct UUIDs returns `400 HTTPBadRequest`, for
example `Invalid input for security_groups. Reason: 'default' is not a valid
UUID.`

[RBAC-shared security groups](network-security-group-rbac.md) may also be
assigned to the caller's ports; ownership of the group stays unchanged.
An unknown or inaccessible group returns `404 SecurityGroupNotFound`, and the
message names every such group.
Combining stateful and stateless groups returns `409 SecurityGroupConflict`.
Deleting a custom group used by a port returns `409 SecurityGroupInUse`.
Remove the group from its ports before deleting it. A router interface
created from a subnet has no groups. Attaching a pre-existing port to a
router preserves its memberships. See the [security group guide](network-security.md)
and [Neutron port security group binding].

## Change a port's security groups

Use `ports.UpdateOpts.SecurityGroups` to replace the current membership
list. Omit the field to preserve existing groups during other port changes.
Pass `[]` or `null` to clear all memberships. Changes to the name, fixed
address, admin state, and memberships take effect together. A port created
as a router interface from a subnet rejects a nonempty group list with
`400 PortSecurityAndIPRequiredForSecurityGroups`. A port subsequently
adopted by a router keeps its ability to use groups. See the
[Neutron port security update check].

## Find ports by security group

Discover `port-security-groups-filtering` through
[extension discovery](network-extensions.md#discover-port-filtering-by-security-group).
Set `ports.ListOpts.SecurityGroups` to a slice of group IDs. Gophercloud
sends repeated `security_groups` query values. A port matches if it has
any requested group, and a port with several matching groups appears
once. Other selectors must also match. Membership updates affect the next
list request. Ports without groups do not match a supplied group filter.

Query values stay literal and do not use body UUID validation. Unknown,
inaccessible, empty, and malformed IDs return an empty list rather than
`404` or a body-validation error. A comma-separated string is one literal
ID; use repeated query values for alternatives. Empty values follow the
supported empty-string filtering subset. Pagination preserves repeated
values. See the [Neutron port group filter schema], [Neutron port group
filtering], [Neutron group binding query], and [Neutron filter parsing].

## Disable port security and allow address pairs

Ports report `port_security_enabled` and `allowed_address_pairs`. A new
port inherits `port_security_enabled` from its network, which defaults to
`true`. Pass the field on create to override the network value. Router
and floating IP ports report `false`. In Gophercloud v2.15.0, wrap
`ports.CreateOpts` or `ports.UpdateOpts` in
`portsecurity.PortCreateOptsExt` or `portsecurity.PortUpdateOptsExt`, and
the network options in `portsecurity.NetworkCreateOptsExt` or
`portsecurity.NetworkUpdateOptsExt`. Decode responses into a struct that
embeds `portsecurity.PortSecurityExt`. See the [Neutron port security
extension driver] and the [Neutron port security attributes].

A port created with port security disabled receives no default security
group. Combining it with a nonempty `security_groups` list returns
`400 PortSecurityAndIPRequiredForSecurityGroups`. Combining it with
nonempty address pairs returns `409 AddressPairAndPortSecurityRequired`.
To disable port security on an existing port, clear both lists in the same
request or beforehand. Remaining address pairs return
`409 AddressPairAndPortSecurityRequired`. Remaining security groups return
`409 PortSecurityPortHasSecurityGroup`. The address pair check runs first.
A rejected update changes no field. See the [Neutron port security create
check] and [Neutron port security disable check].

A port whose `device_owner` starts with `network:` is created with port
security disabled and no security group, even when the request or the
network enables it, so the create refusals above apply to it. Changing
`device_owner` later keeps the port's setting. See the [Neutron trusted port
check].

Each `allowed_address_pairs` entry requires `ip_address`, either an IP
address or a CIDR, and accepts an optional `mac_address`. If `mac_address`
is omitted, the port's MAC address is used. The response keeps both
strings as sent. A list replaces the current pairs on update, and `[]` or
`null` clears them. In Gophercloud, use `ports.CreateOpts.AllowedAddressPairs`
or pass a pointer to a slice in `ports.UpdateOpts.AllowedAddressPairs`.
A pair may repeat the port's own fixed IP and MAC address. See the
[Neutron allowed address pair storage].

The following requests return `400`:

- A value that is not a list, or an entry that is not an object.
- An invalid, multicast, or zoned IP address. An IPv4 address with a
  leading zero is also rejected.
- An invalid CIDR, a CIDR that overlaps the multicast range, or `::/0`.
- An invalid, all-zero, broadcast, or multicast MAC address.
- An unknown key in an entry.
- An entry without `ip_address`, which returns `AllowedAddressPairsMissingIP`.
- A repeated pair, which returns `DuplicateAddressPairInRequest`. A pair
  without `mac_address` duplicates a pair that names the port's MAC
  address.
- More than 10 pairs, which returns `AllowedAddressPairExhausted`. This
  is Neutron's default `max_allowed_address_pair`.

Other validation failures use the `HTTPBadRequest` type. An `ip_address` that
is not a string returns `500`. See the [Neutron
address pair validator] and [Neutron address pair limit].
`port_security_enabled` accepts the values described in
[Create a network](network.md#create-a-network). For explicit
allowed-address-pair MACs, SandStack
uses Go's `net.ParseMAC`, which accepts colon, hyphen, and dotted 48-bit
forms.

## Bind a port to a device

`device_id` and `device_owner` are accepted on create and update. Both are
strings of at most 255 characters and default to empty. Other values return
`400 HTTPBadRequest`. In Gophercloud v2.15.0, set them through
`ports.CreateOpts` and `ports.UpdateOpts`.

As with Neutron's default policy, the admin and `service` roles may set them,
and so may a `member` of the port's project or the network's owner whose
request carries a
[service token](identity-tokens.md#requests-with-a-service-token). Other
callers receive `403 PolicyNotAuthorized`. An empty value in a create request
is the default and needs no extra role.

- Unless the caller is an admin, giving a port a router-interface
  `device_owner` with the ID of another project's router returns
  `409 DeviceIDNotOwnedByProject`.
- Deleting a port that is owned by a router interface, router gateway, or
  floating IP returns `409 ServicePortInUse` while the router or floating IP
  named by `device_id` exists.
- A router gateway port whose `device_owner` or `device_id` no longer names its
  router cannot be deleted either: the request returns `500`. See
  [router interfaces](network-routers.md#inspect-and-remove-the-interface).

SandStack derives router interfaces from port attributes, so a port that an
admin or service caller gives `network:router_interface` and a router ID acts
as an interface of that router. Neutron records interfaces separately and
changes them only through the [router actions](network-routers.md#attach-and-remove-a-router-interface).
See the [Neutron port policy], [Neutron port ownership check], and
[Neutron router port protection].

[Neutron port policy]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/port.py
[Neutron port ownership check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py
[Neutron router port protection]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py

## Allocate and release a port address

Use `POST /network/v2.0/ports` with a `port` object containing `network_id`.
The optional `name` defaults to empty and `admin_state_up` defaults to `true`.
By default, SandStack assigns a locally administered MAC address. To choose
a specific address on an owned network, see
[chosen MAC addresses](network-port-mac-address.md). The unbound port
reports `DOWN` and has empty `device_id` and `device_owner` fields.

Omitting `fixed_ips` assigns one address: the first free address in the
pool of the network's subnet with the lowest ID, or of the next subnet in
ID order when that pool is full. Neutron tries the IPv4 subnets in random
order; SandStack uses ID order so that allocations are reproducible. With
no subnets, the port has no fixed IP. Pass entries such as
`"fixed_ips":[{"subnet_id":"SUBNET_ID"}]` to select pools, or
`"fixed_ips":[]` to create a port without an address. When no pool has a
free address, the request returns `409 IpAddressGenerationFailure` with
`No more IP addresses available on network <network_id>.` See the
[Neutron automatic address selection]. See
[several fixed IPs on one port](#hold-several-fixed-ips-on-one-port) for
lists with more than one entry, and the
[`/31` and `/32` scenario](network-subnets.md#allocate-ports-on-31-and-32-subnets)
for automatic endpoint allocation and its distinct explicit-IP checks.

Use `GET /network/v2.0/ports` for the project's port list, which includes
router-managed ports. Filter by `id`, `name`, `description`, `project_id`,
`tenant_id`, `status`, `mac_address`, `admin_state_up`, `network_id`,
`device_id`, `device_owner`, or `security_groups`. Scalar matches are exact
after MAC normalization; group filtering uses membership as described
above. Repeating a key matches any of its values. Combining keys requires a match for
each key. Omit a key to leave it unrestricted. In a raw query, `name=`,
`device_id=`, or `device_owner=` matches ports with the corresponding
empty field. A malformed ID that decodes successfully matches no ports.
An invalid `admin_state_up` value returns `400` with `InvalidInput`.
The [tag filters](network-tags.md#filter-lists-by-tag) also apply.
Unsupported query keys return `400`. See the [port list reference],
[Neutron port filter schema], and [Neutron filtering reference].

Use `GET` or `DELETE` on the path followed by the port ID to read or remove
the port. The corresponding Gophercloud operations are `ports.Create`,
`ports.List`, `ports.Get`, and `ports.Delete`. In Gophercloud v2.15.0,
use `ID`, `Name`, `Description`, `ProjectID`, `TenantID`, `Status`,
`MACAddress`, `SecurityGroups`, `AdminStateUp`, `NetworkID`, `DeviceID`,
or `DeviceOwner` in `ports.ListOpts`.
Set `AdminStateUp` to a pointer to `false` to select administratively
disabled ports. A nil pointer omits the filter. See the
[Gophercloud port list options].

The `project_id` and `tenant_id` filters both match the port's owner.
Repeated values within each key are alternatives; both keys must match
when supplied together. Conflicting aliases return an empty list.
Filtering for another project returns `200` with an empty list and never
expands visibility. For `admin` and `service` tokens, lists cover every project's ports and owner filters select among them; see [Networking policy](network-policy.md#administrator-access). Owner query values are literal strings and do not use
body length validation. Empty owner values match no ports, following the
`empty-string-filtering` subset supported by SandStack. Pagination retains
both aliases and repeated values. See the [Neutron port collection filters],
[Neutron owner column alias], [Neutron description filter], [Neutron filter
parsing], and [Neutron project visibility].

Use `ports.ListOpts.Status` for an exact operational status filter.
[Port binding](network-port-binding.md#status) describes when a port is
`ACTIVE`, `DOWN`, or `N/A`; an administratively disabled port is `DOWN`. The
filter selects matching visible ports; unknown values match none. Repeated
raw status values are alternatives and combine with other selectors.
Status query values are literal strings and do not use body validation;
`status=` matches no ports under the supported empty-string filtering
subset. Pagination retains repeated statuses. See the [Neutron port
status filter], [Neutron initial port status], [Neutron agent port status],
and [Neutron filter parsing].

### Filter ports by MAC address

Use `ports.ListOpts.MACAddress` to select a port by MAC address.
The query converter normalizes supported EUI48 text to six lowercase
colon-separated octets. It accepts six one- or two-digit hexadecimal
words separated by colons or hyphens; three one- to four-digit words
separated by colons, hyphens, or dots; two five- or six-digit words
separated by colons or hyphens; and eleven or twelve bare hexadecimal
digits. A single terminal line feed is accepted for these formatted forms.

Formatted hexadecimal takes precedence over integer parsing. Other
inputs can use a decimal integer from zero through `281474976710655`,
with an optional sign, single underscores between digits, and surrounding
ASCII whitespace. For example, `+117965411581` selects
`00:1b:77:49:54:fd`, while the twelve bare digits `117965411581` select
`11:79:65:41:15:81`. URL-encode a literal plus in a raw query.

Repeated MAC values are alternatives after conversion and combine with
other selectors. Unrecognized values remain literal rather than using
body MAC validation; they normally return an empty list. Empty MAC values
match no ports under the supported empty-string filtering subset.
Pagination retains the original query values. EUI64 representations and
non-ASCII numeric syntax are outside this implemented subset. See the
[Neutron MAC filter], [Neutron MAC query conversion], [Neutron MAC query
matching], [netaddr EUI48 parsing], and [netaddr integer fallback].

Deleting an unbound port releases its IP. Network deletion returns
`409` while ports remain on it. Subnet deletion returns `409` while a port
holds an IP from it. DHCP and other
[automatically deleted ports](network-subnets.md) block neither. Reset clears ports and their allocations.

### Filter ports by fixed IP

Use `ports.ListOpts.FixedIPs` with `ports.FixedIPOpts.IPAddress` or
`SubnetID` to find ports with an exact address or subnet match. Gophercloud
sends each condition as a separate `fixed_ips` query value. For example,
`fixed_ips=ip_address%3D192.0.2.10&fixed_ips=subnet_id%3DSUBNET_ID` matches
ports that satisfy both conditions. Repeating an inner key matches any of
its values. These conditions combine with any other port filters in the
same request. See the [port list
reference], [Neutron fixed IP filter parser], and [Neutron fixed IP filter
query].

A port with several fixed IPs matches an `ip_address` condition when any of
its addresses matches, and a `subnet_id` condition when any of its
addresses is on that subnet; the two conditions may match different
addresses. Ports without a fixed IP are excluded when either fixed IP
filter is present. Exact values are matched as strings, so an unmatched literal
returns `200` with `ports: []`. An entry without `=` or with an empty key,
including an empty value, returns `400 InvalidInput`, `Invalid input for
operation: 'x' is not of the form <key>=[value].` Other inner keys are
ignored. Use [fixed-IP substring selection](network-port-ip-substring.md)
with `IPAddressSubstr` to select part of an allocated address, including
the supported `%` and `_` wildcard syntax. The `ip-substring-filtering`
extension is advertised for that bounded query subset.

### Sort ports by name

The port list defaults to ascending port IDs. Use
`sort_key=name&sort_dir=asc` or `sort_key=name&sort_dir=desc` to sort by
name. Ports with the same name stay in ascending ID order in either
direction. In Gophercloud v2.15.0, set `SortKey: "name"` and `SortDir: "asc"`
or `SortDir: "desc"` in `ports.ListOpts`. See the [Neutron sorting
reference] and [Gophercloud port list options].

Other sort keys and multiple pairs follow the
[sorting rules](network.md#sort-a-list). See the [Neutron sort parser].

### Page through the port list

Use a positive `limit` to page in the current sort order. By default, an
optional `marker` starts the page after the identified port. The marker
must identify an existing port in the token's project, even if the port
falls outside the current filters. With name sorting, SandStack uses the
marker port's current name and ID to find its position. An unknown marker
returns `404`. Omit `limit` or set it to `0` for an unpaged list, which
ignores the marker and direction. Invalid limits return `400`.
A repeated `limit`, `marker`, or `page_reverse`
uses its last value. See the [Neutron pagination reference], [Neutron marker query],
and [port list reference].

Set `page_reverse=true` to read the page immediately before the marker,
or omit the marker to read the last page. Both directions return ports
in the same sort order. SandStack accepts `true` in any letter case and
treats other values as false. Repeating `page_reverse` returns `400`.

`ports_links` holds absolute `next` and `previous` links that preserve
page size, sort settings, and filters, including repeated values. Link
presence and markers follow the [network page links](network.md#page-links):
a full page links both ways, and a short page links only against its
direction. See the [Neutron page links].

With Gophercloud v2.15.0, set `Limit` and optionally `Marker` in
`ports.ListOpts` for forward pagination. The pager from `ports.List`
follows `next` links when you call `AllPages`. To navigate backward,
read `ports_links` from the raw response and pass the `previous` URL to
`ServiceClient.Get`. See the [Gophercloud port list options] and
[Gophercloud port page links].

### Request a specific IPv4 address

Send a `fixed_ips` entry with `ip_address` to request that address. You
can also include `subnet_id` to select a subnet on the project's network.
If you omit it, SandStack selects the subnet on that network that contains
the address. A network address, broadcast address, or address outside the
selected subnet receives `400`. The network address of an IPv6 subnet is
available to router ports and to ports without a `device_owner`, as in the
[Neutron subnet address check]. An already allocated address receives
`409` `IpAddressAlreadyAllocated` with the message
`IP address 192.0.2.10 already allocated in subnet {subnet_id}`. See the [port create reference] and [Neutron IP allocation validation].

[Neutron subnet address check]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/ipam/utils.py#L20-L35

For a subnet containing `192.0.2.10`, use `ports.Create` with
`ports.CreateOpts.FixedIPs` in Gophercloud.

```go
port, err := ports.Create(ctx, client, ports.CreateOpts{
    NetworkID: networkID,
    FixedIPs:  []ports.IP{{SubnetID: subnetID, IPAddress: "192.0.2.10"}},
}).Extract()
```

Leave `SubnetID` out of the entry to select the subnet by address. To claim
an unused subnet gateway, request that address explicitly. Automatic
allocation skips the gateway. A router interface and a port requesting the
same gateway conflict with `409`. Deleting an unbound port releases its
address so it can be requested again.

### Hold several fixed IPs on one port

A `fixed_ips` list may contain several entries, on one subnet or on several
subnets of the port's network. Each entry has `subnet_id`, `ip_address`, or
both, and the same subnet may appear more than once to allocate more than
one address from it. Entries with `ip_address` are allocated before
subnet-only entries, so an automatic allocation never takes an address that
another entry of the same request names. The response lists the addresses
ordered by their text form and then by subnet ID. Nova interfaces report
only the first one. A port with several fixed IPs cannot be
[attached to a router by port ID](network-routers.md#attach-by-port-id),
and a floating IP needs `fixed_ip_address` to
[associate with it](network-floating-ips.md#associate-with-a-port). See the [Neutron fixed IP validator],
[Neutron fixed IP subnet selection], [Neutron fixed IP allocation order],
and [Neutron fixed IP response order].

```go
port, err := ports.Create(ctx, client, ports.CreateOpts{
    NetworkID: networkID,
    FixedIPs: []ports.IP{
        {SubnetID: firstSubnetID},
        {SubnetID: secondSubnetID, IPAddress: "198.51.100.20"},
    },
}).Extract()
```

Every entry is checked before any address is allocated, and a failed
request stores no port and no address.

| Request | Response |
| --- | --- |
| The same `ip_address` twice | `400` `HTTPBadRequest` with `Invalid input for fixed_ips. Reason: Duplicate IP address '{ip_address}'.` |
| An entry with neither `subnet_id` nor `ip_address` | `400` `InvalidInput` with `Invalid input for operation: IP allocation requires subnet_id or ip_address.` |
| Any entry on a network without subnets | `400` `InvalidInput` with `Invalid input for operation: IP allocation requires subnets for network.` |
| `subnet_id` of a subnet on another network | `400` `InvalidInput` with `Invalid input for operation: Failed to create port on network {network_id}, because fixed_ips included invalid subnet {subnet_id}.` |
| `subnet_id` that does not exist | `404` `SubnetNotFound` |
| `ip_address` outside every subnet of the network | `400` `InvalidIpForNetwork` |
| `ip_address` outside the named subnet | `400` `InvalidIpForSubnet` |
| `ip_address` held by another port | `409` `IpAddressAlreadyAllocated` |
| More subnet-only entries than free addresses | `409` `IpAddressGenerationFailure` |

### Update a port

Use `PUT /network/v2.0/ports/{port_id}` with a `port` object containing
`name`, `description`, `admin_state_up`, or `fixed_ips`. The response is
`200` with the updated port. Omitted fields retain their values. To clear
a name or set
the administrative state down, send an empty string or `false` explicitly.
See the [port update reference].

Project managers may also update `mac_address` on ports in their own
networks. See [MAC updates and regeneration](network-port-mac-address.md)
for role requirements, address-pair behavior, and the bound-port refusal.

Omit `fixed_ips` to keep the current allocation or send `[]` to release
it. A list replaces the port's addresses. An entry whose `ip_address` the
port already holds keeps that address. A subnet-only entry keeps one of the
port's remaining addresses on that subnet, the last one in response order,
when there is one. Other entries are checked and allocated as on create,
and addresses that no entry kept are released. An allocation conflict
returns `409` and preserves both the previous addresses and the port
metadata. See the [Neutron IP allocation update] and
[Neutron fixed IP update matching]. An update entry with neither
`subnet_id` nor `ip_address` returns `500` with `HTTPInternalServerError`
and `Request Failed: internal server error while processing your request.`,
because Neutron reads the missing `subnet_id` key while matching entries,
and leaves the port unchanged.

A list keeps the port's address on a SLAAC or DHCPv6-stateless subnet it does
not name. Add `"delete_subnet": true` to an entry with that `subnet_id` to
release the address; Gophercloud's `ports.IP` has no such field. The next
`fixed_ips` update without the flag adds it again. See the [Neutron fixed IP
change].

[Neutron fixed IP change]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/ipam_backend_mixin.py#L484-L553

Addresses of router interface and gateway ports can change as on any other
port, and the router's interfaces and `external_fixed_ips` follow them. Two
refusals leave the port unchanged:

| Request | Result |
| --- | --- |
| `[]` on a router interface or gateway port | `409` `ServicePortInUse` with `Port {port_id} cannot be deleted directly via the port API: Router port must have at least one IP.` |
| A list without the `ip_address` a floating IP uses, even if a `subnet_id` entry would keep it | `400` `BadRequest` with `Bad port request: Cannot update the fixed_ips of the port {port_id}, because its original fixed_ip has been associated to a floating ip.` |

A caller who cannot see another project's floating IP is not refused, and
that floating IP keeps its `fixed_ip_address`. A router with a flavor accepts
`[]`. SandStack checks every floating IP of the port; Neutron checks one. See
the [floating IP address check] and the [router port check].

[floating IP address check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1813-L1826
[router port check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/ovn_l3/plugin.py#L472-L499

In Gophercloud, use `ports.Update`. Pass a non-nil empty slice to send
`fixed_ips: []`.

```go
name, adminUp := "unaddressed-port", false
port, err := ports.Update(ctx, client, portID, ports.UpdateOpts{
    Name:         &name,
    AdminStateUp: &adminUp,
    FixedIPs:     []ports.IP{},
}).Extract()
```

### Update a port at a known revision

Read the port with `ports.Get` before submitting a conditional update.
Set `ports.UpdateOpts.RevisionNumber` to a pointer to the revision from
that read. Gophercloud v2.15.0 sends `If-Match: revision_number=N` on
`PUT /network/v2.0/ports/{port_id}`.

```go
current, err := ports.Get(ctx, client, portID).Extract()
if err != nil {
    return err
}
name := "renamed-port"
_, err = ports.Update(ctx, client, portID, ports.UpdateOpts{
    Name:           &name,
    RevisionNumber: &current.RevisionNumber,
}).Extract()
```

A stale value returns `412 RevisionNumberConstraintFailed`. Read the port
again, reconcile any changes, and retry with the refreshed revision. A stale
revision fails even when the submitted value equals the current value, and
repeating the current name with a matching revision keeps the revision and
timestamp. A duplicate MAC is reported before the revision, and a missing
security group after it. See [conditional
writes](network.md#make-a-write-conditional-on-a-revision) for the header
forms and covered resources.

A revision mismatch leaves the [one-shot update failure](#fail-the-next-port-update)
pending. A matching valid update can receive its `503` without advancing
the revision. Retry with the same constraint in that case.

## Fail the next port update

Use `PUT /_sandstack/network/ports/{port_id}/unavailable-update` with the
[administrator control header](resource-controls.md) to schedule one
failure for an existing port. Repeating `PUT` keeps one failure pending.

The next valid, authorized API update of that port returns `503
ServiceUnavailable` in the `NeutronError` envelope. The response omits
`Retry-After`. A valid update that would leave the port unchanged also
consumes the failure. The failed request leaves the port, its address
allocations, and its revision and update timestamp intact. This contract
covers published resource state. The internal ID generator sequence can
advance during validation.

Malformed, unauthorized, and cross-project requests leave the failure
pending. Rejected IP allocation, port security, and MAC changes also leave
it pending. Reads, lists, updates of other ports, and Nova's internal
port security-group changes leave this control untouched.

Retry the normal `ports.Update` call to apply the same changes. To cancel
before an update, send `DELETE` to the control URL with the administrator
header. Deleting the port or [resetting SandStack](reset.md) also clears
the scheduled failure. SandStack simulates the failure at the API boundary.

## Fail the next port list

Use the [port list control](port-list-fault.md) to fail one valid list from
a project with `503`, then retry the same Gophercloud query. Ports and
addresses remain unchanged; internal device-port queries stay independent.

## Port quota exhaustion

Use the [port quota scenario](network-quotas.md#exercise-port-quota-exhaustion)
to observe `409 OverQuota`, delete a port to free capacity, and retry with
Gophercloud. The default limit is 500. A SandStack administrator control
sets a deterministic limit; internal router-interface ports contribute
owned usage while their own creation bypasses the public quota check.

## Verification

Run `go test ./internal/api/server -run 'Test.*Port' -count=1` to exercise
port operations against the SandStack HTTP handler. Gophercloud scenarios
check allocation, release and reuse, updates, filters applied before
and after changing addresses, and port security with address pairs. Raw
HTTP tests cover request validation, response fields, and error codes for
address, deletion, port security, and address pair conflicts.
The [Neutron database implementation] and [exception types] describe pool
exhaustion and resource-in-use errors.

The conditional-update checks use Gophercloud v2.15.0 and raw HTTP against
SandStack. They exercise conflict and retry, unchanged revisions on a no-op
or failed write, and the one-shot update control. Source checks use Neutron
`be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c`, neutron-lib
`cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e`, and the [OpenStack requirements]
pins WebOb 1.8.11 and SQLAlchemy 2.1.10. The [WebOb tag matcher],
[Neutron revision parsing], [revision comparison], and [fault response]
provide the protocol expectations. Source-based parser and flush checks
exercise logical headers and database ordering separately from the
SandStack HTTP tests.

Description tests use Gophercloud create, read, update, filtering, and
delete flows, preserving unrelated port fields and released addresses.
Raw HTTP checks cover default and cleared descriptions, exact and repeated
filters, Unicode code-point limits, literal values, validation errors,
and project isolation. These source-backed checks use Neutron
`0ad890364c4c5d718332c53acf79240f41d1b440` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, the latest default-branch
commits at verification, against SandStack. No reference OpenStack
deployment was run for this scenario. See the [Neutron standard port
attributes] and [Neutron description response].

Owner-filter tests exercise both Gophercloud aliases with two projects,
OR within each key, AND across aliases and other selectors, literal query
values, and next/previous pagination. Port lists leave a scheduled parent
network detail failure pending; one network detail read consumes it and a
retry sees the original network. These source-backed checks use the same
Neutron and neutron-lib revisions as the description tests against
SandStack, without a reference OpenStack deployment.

Status-filter tests use Gophercloud and raw HTTP to select existing
`DOWN` ports, check literal nonmatching values, combine repeated statuses
with other selectors, and retain them through next/previous pagination.
Project isolation and port state remain unchanged. A scheduled parent
network detail failure survives the filtered lists before one failure and
a baseline retry. These source-backed checks use the same Neutron and
neutron-lib revisions as the owner-filter tests against SandStack,
without a reference OpenStack deployment.

MAC-filter tests exercise Gophercloud and raw HTTP with supported
representations of a real port's address, repeated normalized values,
combined selectors, project isolation, and next/previous pagination.
Filtered lists preserve port state and a scheduled parent-network detail
failure before one failure and a baseline retry. Converter unit checks
cover short words, hexadecimal precedence, ASCII decimal syntax, bounds,
and literal fallback. These checks use the same Neutron and neutron-lib
revisions as the status-filter tests and netaddr `1.3.0` at
`85a7b25304732785ddee31be3a644a77a243a978`. Neutron declares a [netaddr lower bound]; the selected [OpenStack dependency constraints] pin `1.3.0`.
They run against SandStack without a reference OpenStack deployment.

Security-group filter tests use Gophercloud and raw HTTP to select ports
by any group, avoid duplicate results for multiple memberships, and
observe membership replacement through subsequent lists. They combine
groups with other selectors, check literal nonmatching values and project
isolation, and retain repeated group values through next/previous
pagination. Lists preserve port state and a parent-network detail failure
before one failure and a baseline retry. These source-backed checks use
the same Neutron and neutron-lib revisions as the status-filter tests
against SandStack, without a reference OpenStack deployment.

Encoded-path regressions exercise port detail, update, deletion, and IP
reuse through Gophercloud and raw HTTP. They check literal names,
allocation preservation and replacement, released addresses, body
validation, double encoding, and existing authentication and ownership
checks. Parent-network detail failures remain pending across port
operations; that is a SandStack control contract. The wire checks follow
Neutron `1f87c5161e006615cdfb487e385db0e1e693d1f8` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
upstream commits when added. They run against SandStack without a
reference OpenStack deployment.

[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Neutron port CRUD implementation]: https://github.com/openstack/neutron/blob/1f87c5161e006615cdfb487e385db0e1e693d1f8/neutron/db/db_base_plugin_v2.py#L1640-L1701
[Neutron port attributes]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/port.py#L45-L79
[Neutron filtering reference]: https://docs.openstack.org/api-ref/network/v2/#filtering-and-column-selection
[Neutron pagination reference]: https://docs.openstack.org/api-ref/network/v2/#pagination
[Neutron page links]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L126-L145
[Neutron sorting reference]: https://docs.openstack.org/api-ref/network/v2/#sorting
[Neutron sort parser]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/api_common.py#L227-L254
[Neutron marker query]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/db/model_query.py#L297-L339
[port create reference]: https://docs.openstack.org/api-ref/network/v2/#create-port
[Neutron port security group binding]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/securitygroups_db.py#L1207-L1302
[Neutron port security update check]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/plugins/ml2/plugin.py#L1922-L1925
[Neutron port security extension driver]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/plugins/ml2/extensions/port_security.py#L38-L81
[Neutron port security attributes]: https://github.com/openstack/neutron-lib/blob/5.0.0/neutron_lib/api/definitions/port_security.py#L59-L74
[Neutron port security create check]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/plugins/ml2/plugin.py#L1584-L1600
[Neutron trusted port check]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/extensions/port_security.py#L65-L81
[Neutron port security disable check]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/plugins/ml2/plugin.py#L1900-L1936
[Neutron allowed address pair storage]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/allowedaddresspairs_db.py#L90-L128
[Neutron address pair validator]: https://github.com/openstack/neutron-lib/blob/5.0.0/neutron_lib/api/validators/allowedaddresspairs.py#L23-L93
[Neutron address pair limit]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/conf/extensions/allowedaddresspairs.py#L19-L29
[port list reference]: https://docs.openstack.org/api-ref/network/v2/#list-ports
[Neutron port filter schema]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/port.py#L37-L79
[Gophercloud port list options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/ports/requests.go#L24-L47
[Gophercloud port page links]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/ports/results.go#L165-L184
[port update reference]: https://docs.openstack.org/api-ref/network/v2/#update-port
[OpenStack requirements]: https://github.com/openstack/requirements/blob/610152fb0595adccb4344bb3a958a6006fa61712/upper-constraints.txt
[WebOb tag matcher]: https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/etag.py#L88-L130
[Neutron revision parsing]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/api/api_common.py#L46-L77
[revision comparison]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/services/revisions/revision_plugin.py#L301-L330
[fault response]: https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/api/api_common.py#L524-L536
[Neutron fixed IP filter parser]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/converters.py#L118-L148
[Neutron fixed IP filter query]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1724-L1742
[Neutron automatic address selection]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_pluggable_backend.py#L264-L310
[Neutron fixed IP validator]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py#L822-L864
[Neutron fixed IP subnet selection]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py#L410-L449
[Neutron fixed IP allocation order]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_pluggable_backend.py#L114-L131
[Neutron fixed IP response order]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/models_v2.py#L132-L138
[Neutron fixed IP update matching]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py#L484-L559
[Neutron IP allocation validation]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/ipam/drivers/neutrondb_ipam/driver.py#L137-L155
[Neutron IP allocation update]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/ipam_pluggable_backend.py#L429-L517
[Neutron database implementation]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py
[exception types]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/exceptions/__init__.py

[Neutron description attribute]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
[Neutron string validator]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/validators/__init__.py#L318-L337
[Neutron attribute validation]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/attributes.py#L208-L237
[Neutron description filter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
[Neutron filter parsing]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L77-L123
[Neutron standard port attributes]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/models_v2.py#L125-L161
[Neutron description response]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/standardattrdescription_db.py#L19-L29

[Neutron port collection filters]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/db_base_plugin_v2.py#L1703-L1755
[Neutron owner column alias]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_base.py#L25-L42
[Neutron project visibility]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L153-L187
[Neutron port status filter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/port.py#L102-L105
[Neutron initial port status]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/plugins/ml2/plugin.py#L1625-L1633
[Neutron agent port status]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/plugins/ml2/plugin.py#L2427-L2449
[Neutron MAC filter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/port.py#L63-L71
[Neutron MAC query conversion]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/converters.py#L356-L371
[Neutron MAC query matching]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/db_base_plugin_v2.py#L1703-L1725
[netaddr EUI48 parsing]: https://github.com/netaddr/netaddr/blob/85a7b25304732785ddee31be3a644a77a243a978/netaddr/strategy/eui48.py#L116-L197
[OpenStack dependency constraints]: https://github.com/openstack/requirements/blob/9df5a54ec1a9c0dce52031fdf4490b33c6ddd4ab/upper-constraints.txt#L133
[netaddr integer fallback]: https://github.com/netaddr/netaddr/blob/85a7b25304732785ddee31be3a644a77a243a978/netaddr/eui/__init__.py#L404-L422
[netaddr lower bound]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/requirements.txt#L16
[Neutron port group filter schema]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L287-L295
[Neutron port group filtering]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/plugins/ml2/plugin.py#L2603-L2621
[Neutron group binding query]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L393-L398

[Neutron's user filter]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/userfilters.py#L17-L51
