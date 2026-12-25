# Floating IPs in the Networking sandbox

[Networking sandbox](network.md)

Use the [Identity fixture](identity.md) to authenticate. Give a server port
a public address in four steps:

1. Discover the external network and connect a router to it, as described
   in [Set an external gateway](network-routers.md#set-an-external-gateway).
2. Attach the port's IPv4 subnet to the same router, as described in
   [Attach and remove a router interface](network-routers.md#attach-and-remove-a-router-interface).
3. Create a port with a fixed IPv4 address on that subnet, as described in
   [Allocate and release a port address](network-ports.md#allocate-and-release-a-port-address).
4. Allocate a floating IP on the external network and associate it with
   the port.

Floating IP detail, update, and deletion decode the floating IP ID in
the URL once. Equivalent encoded UUIDs address the same resource;
double-encoded IDs retain their literal percent sequence and return
`404`. JSON descriptions and UUID references stay literal. See
[URI equivalence], [URI decoding], and the [Neutron floating IP CRUD implementation].

## Allocate and associate a floating IP

Use the project's `X-Auth-Token`. Each floating IP belongs to the token's
project, and other projects cannot read or change it. `admin` and
`service` tokens reach every project's floating IPs; see
[Networking policy](network-policy.md).

| Request | Gophercloud v2.15.0 call | Result |
| --- | --- | --- |
| `POST /network/v2.0/floatingips` | `floatingips.Create` | `201` with the new floating IP. |
| `GET /network/v2.0/floatingips` | `floatingips.List` | `200` with the project's floating IPs matching any filters, or every project's for `admin` and `service`. |
| `GET /network/v2.0/floatingips/{floatingip_id}` | `floatingips.Get` | `200` with one floating IP. |
| `PUT /network/v2.0/floatingips/{floatingip_id}` | `floatingips.Update` | `200` with the changed association, hosting router, or description. |
| `DELETE /network/v2.0/floatingips/{floatingip_id}` | `floatingips.Delete` | `204`. The address returns to the external pool. |

Send a `floatingip` object with the required `floating_network_id`. You can
also send `subnet_id`, `floating_ip_address`, `port_id`,
`fixed_ip_address`, and `description`, and you can set `project_id` or
`tenant_id` to the token's project. An `admin` or `service` token may set
them to another project, which then owns the floating IP and is charged
for its quota. In Gophercloud, set `FloatingNetworkID`, `SubnetID`,
`FloatingIP`, `PortID`, `FixedIP`, `Description`, and `ProjectID` in
`floatingips.CreateOpts`. SandStack allocates the lowest free address in
the allocation pool of `subnet_id`, or of the external network's first
subnet when `subnet_id` is absent or `null`.

`floating_ip_address` requests one address instead. It passes the
`create_floatingip:floating_ip_address` rule only for `admin` or a
`manager` of the owning project, so a `member` receives `403` with
`(rule:create_floatingip and rule:create_floatingip:floating_ip_address) is disallowed by policy`.
The address may lie anywhere in the subnet except its network and
broadcast addresses, also outside the allocation pool. Without
`subnet_id`, SandStack uses the first external subnet that contains it.
See the [Neutron floating IP address policy] and [Neutron floating IP port
fixed IPs]. Router gateways
and floating IPs share that pool. See [Neutron floating IP subnet
selection] and [Neutron fixed IP subnet checks]. See the [floating IP create reference], [Neutron floating IP
attributes], and [Neutron floating IP creation].

Responses contain `id`, `project_id`, `tenant_id`, `description`,
`floating_network_id`, `floating_ip_address`, `router_id`, `port_id`,
`fixed_ip_address`, and `status`. With neither a port nor a hosting router,
an allocation shows `null` for `router_id`, `port_id`, and `fixed_ip_address`.
See [Neutron floating
IP response]. A router-only allocation has a non-null `router_id` and null
`port_id` and `fixed_ip_address` as described below.

### Describe a floating IP

Set `floatingips.CreateOpts.Description` or a
`floatingips.UpdateOpts.Description` pointer in Gophercloud v2.15.0.
Omitted updates retain the current description; a pointer to an empty
string clears it. Descriptions default to empty and preserve whitespace,
line breaks, and literal percent and plus characters, up to 255 Unicode
code points. Null, non-string values, and longer strings return
`400 HTTPBadRequest` in the `NeutronError` wrapper. Rejected requests
preserve addresses, associations, and ports. See the [Neutron description
attribute], [Neutron description validator], and [Neutron description validation].

Use `floatingips.ListOpts.Description` for exact filtering. Repeated raw
`description` values are alternatives and combine with existing selectors
and tags. Raw `description=` follows Neutron with
`empty-string-filtering` enabled; SandStack supports this subset without
advertising the entire extension. Query values remain literal and are
not limited by the body's length validator. Pagination retains these
filters. See the [Neutron description filter] and [Neutron description query parsing].

### Choose a hosting router during creation

Send `router_id` in the create request to select an owned router with an
external gateway on `floating_network_id`. The router can host the floating
IP without a direct interface on the internal port's subnet. Omit `port_id`
to allocate an address on the router alone. A router-only allocation remains
`DOWN` and keeps its router when its description is updated. Omitting
`router_id`, or setting it to `null`, uses automatic router selection when a
port is supplied. See [Neutron explicit floating IP router selection] and
[Neutron router-only floating IP tests].

Gophercloud v2.15.0 accepts an extended create options builder for this field.

```go
type RouterCreateOpts struct {
    floatingips.CreateOpts
    RouterID string `json:"router_id"`
}

func (opts RouterCreateOpts) ToFloatingIPCreateMap() (map[string]any, error) {
    return gophercloud.BuildRequestBody(opts, "floatingip")
}

created, err := floatingips.Create(ctx, client, RouterCreateOpts{
    CreateOpts: floatingips.CreateOpts{FloatingNetworkID: externalNetworkID},
    RouterID: routerID,
}).Extract()
```

An unknown router or another project's router returns `404 RouterNotFound`.
A router with no gateway on the requested external network returns
`409 Conflict`. A malformed router UUID returns `400 HTTPBadRequest`.
These checks follow Neutron `ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f`
and neutron-lib `e80ebb3510605e7f703abffad23f2b7a8d0a9c1b`.
See [Neutron explicit floating IP router selection] and
[Neutron writable router attribute].

For an allocation with a port, a subsequent update that omits `router_id`
uses automatic router selection again. If the selected router has no direct
internal interface and no other router qualifies, that update returns
`404 ExternalGatewayForFloatingIPNotFound` and preserves the floating IP.
See [Neutron association update with explicit routers].

### Change the hosting router

Send `router_id` in an update to select a different hosting router. The same
ownership and external gateway checks apply as during creation. The
`floating-ip-router-writable` extension is listed by
[extension discovery](network-extensions.md). An update can change the
description, port, and router together. A failed request preserves all fields.
See [Neutron association update with explicit routers].

For Gophercloud v2.15.0, extend its update options builder.

```go
type RouterUpdateOpts struct {
    floatingips.UpdateOpts
    RouterID *string `json:"router_id,omitempty"`
}

func (opts RouterUpdateOpts) ToFloatingIPUpdateMap() (map[string]any, error) {
    body, err := opts.UpdateOpts.ToFloatingIPUpdateMap()
    if err != nil {
        return nil, err
    }
    if opts.RouterID != nil {
        var routerID any = *opts.RouterID
        if *opts.RouterID == "" {
            routerID = nil
        }
        body["floatingip"].(map[string]any)["router_id"] = routerID
    }
    return body, nil
}

updated, err := floatingips.Update(ctx, client, floatingIPID, RouterUpdateOpts{
    RouterID: &routerID,
}).Extract()
```

Updating an associated port with an explicit router retains the port even
when `port_id` is omitted. Supplying `port_id: null` and a router creates a
router-only association. When no port is supplied for an existing router-only
allocation, an explicit router replaces the host, while a null or omitted
router keeps it. For an
allocation with a port, a null router uses automatic selection. The null
value is represented by a pointer to an empty string in the builder above.
See [Neutron association update with explicit routers].

Associating a port with an existing router-only allocation validates the
requested router or automatic selection, then retains the original hosting
router. Sending `port_id: null` while it has no port keeps the hosting router.
See [Neutron association update with explicit routers].

### Associate with a port

Associating a port sets `port_id`, sets `fixed_ip_address` to the port's
fixed IPv4 address, and sets `router_id` to the router that connects the
port's subnet to the floating IP's external network. The port must belong
to the token's project. When several routers qualify, SandStack prefers
the router whose interface holds the subnet's gateway address and
otherwise picks the lowest router ID. Neutron does not define an order for
the remaining candidates. See [Neutron router selection] and [Neutron port
association checks].

To change the association, send `PUT` with `port_id` and an optional
`fixed_ip_address`. Send `port_id: null` to disassociate. In Gophercloud,
pass `PortID` as a pointer in `floatingips.UpdateOpts`. A pointer to an
empty string sends `null`. An update that names other attributes but not
`port_id` keeps the current association. An empty update,
`{"floatingip": {}}`, drops it like `port_id: null`, and a floating IP on a
router alone keeps its router. See the [floating IP update reference],
[Neutron association update], and [Neutron empty association update].

For a port with several fixed IPv4 addresses, `fixed_ip_address` selects
one of them, and the router is chosen for that address's subnet. Without
`fixed_ip_address` the request returns `400` with `BadRequest` and
`Bad floatingip request: Port {port_id} has multiple fixed IPv4 addresses.  Must provide a specific IPv4 address when assigning a floating IP.`
Moving an association to another address of the same port returns
`409 NeutronDbObjectDuplicateEntry` when that address already has a floating IP
on the external network, as the upstream [unique constraint] does. The message
follows the MySQL driver.

A [port update](network-ports.md#update-a-port) that does not name the address
a floating IP uses returns `400`.
See [Neutron internal address selection].

| Request | Result |
| --- | --- |
| Unknown or inaccessible `floating_network_id` | `404` with `NetworkNotFound`. |
| Network without `router:external` | `400` with `BadRequest`. |
| `subnet_id` that is not a UUID | `400` with `HTTPBadRequest` and `Invalid input for subnet_id. Reason: '{value}' is not a valid UUID.` |
| Unknown `subnet_id` | `404` with `SubnetNotFound` and `Subnet {subnet_id} could not be found.` |
| `subnet_id` on another network | `400` with `InvalidInput` and `Invalid input for operation: Failed to create port on network {network_id}, because fixed_ips included invalid subnet {subnet_id}.` |
| Unknown port or another project's port | `404` with `PortNotFound`. |
| `fixed_ip_address` without `port_id` | `400` with `BadRequest`. |
| Port without a fixed IPv4 address, or `fixed_ip_address` that is not one of the port's IPv4 addresses | `400` with `BadRequest`. |
| Port with several fixed IPv4 addresses and no `fixed_ip_address` | `400` with `BadRequest`. |
| No router connects the port's subnet to a gateway on the external network | `404` with `ExternalGatewayForFloatingIPNotFound`. |
| The port's fixed IP already has a floating IP on the same external network | `409` with `FloatingIPPortAlreadyAssociated`. |
| External allocation pool is exhausted | `409` with `IpAddressGenerationFailure`. |
| `floating_ip_address` from a token without `admin` or `manager` | `403` with `PolicyNotAuthorized`. |
| `floating_ip_address` that is not an IP address | `400` with `HTTPBadRequest` and `Invalid input for floating_ip_address. Reason: '{value}' is not a valid IP address.` An IPv4 address with leading zeros returns `'{value}' is not an accepted IP address, '{address}' is recommended` as the reason. |
| `floating_ip_address` already in use | `409` with `IpAddressAlreadyAllocated` and `IP address {address} already allocated in subnet {subnet_id}` |
| `floating_ip_address` outside every external subnet | `400` with `InvalidIpForNetwork` and `IP address {address} is not a valid IP for any of the subnets on the specified network.` |
| `floating_ip_address` outside `subnet_id` | `400` with `InvalidIpForSubnet` and `IP address {address} is not a valid IP for the specified subnet.` |
| `project_id` or `tenant_id` of another project from a token without `admin` or `service` | `400` with `BadRequest`. |
| `floating_network_id` or another read-only field in an update | `400` with `BadRequest`. |

A failed request allocates no address. See [Neutron L3 exceptions],
[Neutron IPAM exceptions], and the [Neutron IP address validator].

### Status

Neutron stores a new floating IP as `DOWN`, and an L3 agent later reports
`ACTIVE` for associated addresses and `DOWN` for addresses it removes.
SandStack applies the agent's result immediately after each response. A
create response shows `DOWN`, and an update response shows the status from
before the update. Subsequent reads and lists show `ACTIVE` while the
floating IP is associated and `DOWN` otherwise. SandStack ignores the
router's administrative state and does not model the agent's `ERROR`
status. See [Neutron initial floating IP status] and [Neutron L3 agent
status reports].

### Filter and page through floating IPs

Filter by `id`, `description`, `project_id`, `tenant_id`,
`floating_network_id`, `port_id`, `router_id`, `status`, `fixed_ip_address`,
or `floating_ip_address`. Matches are exact. A repeated
key matches any of its values, and different keys must all match.
Allocations without a port never match `port_id` or `fixed_ip_address`
filters. Router-only allocations can match `router_id`. The
[tag filters](network-tags.md#filter-lists-by-tag) also apply.
Other query parameters return `400`. In
Gophercloud, set the matching fields in `floatingips.ListOpts`. See the
[floating IP list reference].

Set `floatingips.ListOpts.ProjectID` or `TenantID` to filter by owner.
Both response fields name the same project. Repeated values within either
key are alternatives; when both keys are supplied, both must match.
Conflicting owner filters return an empty list. Owner filters never expand
the token's project visibility, so for other roles filtering for another
project returns `200` with an empty list. `admin` and `service` tokens
list every project's floating IPs, and owner filters select among them. Query values are literal strings and do
not use body length validation. See the [Neutron floating IP collection
filters], [Neutron object filter conversion], [Neutron object field
conversion], [Neutron owner column alias], [Neutron owner filter matching],
[Neutron description query parsing], and [Neutron project visibility].

See [address-sorted selection](network-floating-ip-address-sort.md) for
textual address pages followed by association with a routed port.

Use a positive `limit` with optional `marker` and `page_reverse` to page
through floating IPs. The default order is ascending floating IP ID.
Reverse pages preserve the requested presentation order, and
`floatingips_links` carries absolute `next` and `previous` links that
retain repeated owner and other filters and follow the [network page
links](network.md#page-links). A visible
marker anchors the list even when other filters exclude it.

A missing, deleted or private foreign marker is ignored: a forward request
starts at the first matching window, and a reverse request starts at the
last matching window. This differs from network pagination's marker404.
Zero or omitted limits return all matches and ignore markers;
[`page_reverse=true` then reverses their order](network.md#page-links). Detail reads for unknown or private foreign IDs still return
`404 FloatingIPNotFound`; cursor handling changes no resource visibility.
See the [Floating IP paged collection], [Floating IP object pager], and
[Floating IP scoped marker lookup].

These marker checks use Neutron
`67bc7d90880916d27afca40ac976fd6435888fdf` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, checked against the latest
default branches when added. Gophercloud tests resume with a deleted
cursor, select an owned address and associate it with a routed port.
The address's pending detail503 survives paging and association, then
one detail failure is followed by a retry with current metadata. Raw
HTTP and application tests cover missing/private markers in both
directions, filtered-out visible anchors, unpaginated behavior, full
metadata and unchanged detail404. These are source-backed local checks
without a reference OpenStack deployment.

### Select floating IP attributes

`fields` on the floating IP list and detail keeps only the named
attributes, as in [Neutron field selection]. Repeat the parameter to name
several; empty values and names the floating IP does not have are ignored,
so a request with no matching name returns empty objects. Attributes the caller's policy hides
stay hidden even when named. `fields` is preserved in page links. Floating
IP detail [ignores other query parameters](network.md#extension-resource-requests).

### Dependent resources

While a floating IP is associated through a router:

- Removing the router interface for the port's subnet returns `409` with
  `RouterInterfaceInUseByFloatingIP`. See [Neutron interface checks].
- Clearing or replacing the router's external gateway returns `409` with
  `RouterExternalGatewayInUseByFloatingIp`. See [Neutron gateway removal].
- Changing the port's fixed IP returns `400`. See [Neutron fixed IP guard].

A router-only floating IP also prevents clearing or replacing its router's
gateway. Deleting a router with no internal interfaces returns `409` with
`RouterExternalGatewayInUseByFloatingIp` while it hosts any floating IP.
Delete those floating IPs before deleting the router. See
[Neutron gateway removal] and [Neutron router deletion].

Deleting the port disassociates its floating IPs. They remain allocated
with `null` association fields and `DOWN` status. A caller without the admin or
`service` role receives `409 FipAssociated`, and the port stays, when any of
those floating IPs belongs to a project other than the caller's, even when the
caller owns the port or its network. This refusal comes before the `If-Match`
revision check. See [Neutron port
disassociation]. [Reset the sandbox](reset.md) to remove all floating IPs.

Deleting the external network first deletes its floating IPs that have neither
a port nor a router, even when the network then stays because of `409
NetworkInUse`. A network owner who is not an administrator receives `404
FloatingIPNotFound`, and the network stays, when one of them belongs to another
project. See the [Neutron network deletion callback].

[Neutron network deletion callback]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/external_net_db.py#L156-L159

### Omissions

Floating IP responses
report `dns_name` and `dns_domain` as empty strings, even when
[creation sent them](network-extensions.md#send-dns-attributes), and `port_details`
with the associated port's `name`, `network_id`, `mac_address`,
`admin_state_up`, `status`, `device_id`, and `device_owner`, or `null`
without a port. An administrator can associate a port of another project, and
`port_details` then describes that port too. They include `qos_policy_id` and `qos_network_policy_id`, as
described under [Networking QoS](network-qos.md). A missing floating IP returns `404`
`FloatingIPNotFound` with `Floating IP {floatingip_id} could not be found`,
without a final period.
See
[port forwarding](network-port-forwarding.md) for forwarding single ports.
Packet forwarding is outside this scope.

## Fail the next floating IP detail read

Send `PUT` to
`/_sandstack/network/floatingips/{floatingip_id}/unavailable-detail` with
`X-SandStack-Admin-Token`. The control returns `204` and schedules one
failure for that allocation. Repeating `PUT` keeps one failure scheduled.
The next authorized `floatingips.Get` returns `503` with a `NeutronError`
whose type is `HTTPServiceUnavailable`, message is
`Floating IP details are temporarily unavailable.`, and `detail` is empty.
The response uses JSON and `Cache-Control: no-store`, with no `Retry-After`
header. This injected response is a SandStack test control.

To test association polling, allocate an unassociated `DOWN` floating IP,
arm the failure, and associate its port. Lists show `ACTIVE`; the association
response retains the previous status as described in [Status](#status).
The next detail read fails once, and a retry through the
same Gophercloud client reads the current association and status. The
failure leaves addresses, selectors, descriptions, and tags unchanged.

Lists, association updates, tag operations, and Nova's server IP views
leave the detail failure pending. Network detail failures are independent.
Authentication, project scope, request validation, and ownership checks run
before consumption. Rejected requests leave the failure pending: invalid
authentication returns `401`, a valid unscoped token receives the sandbox's
project-scope `403`, and another project's detail request returns `404`.

Send `DELETE` to the control URL to cancel a pending failure with `204`.
Both methods require the administrator token and return `404` for a missing
allocation. Deleting the floating IP or [resetting the sandbox](reset.md)
clears its pending failure, including before a later allocation reuses
the ID or address.

Normal detail visibility and the generic HTTP fault envelope follow Neutron
`ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f`, verified as the latest upstream
commit when this scenario was added, at the implemented Neutron v2.0 API.
See [Neutron floating IP detail fields], [Neutron floating IP read policy],
[Neutron HTTP fault conversion], and [Neutron HTTP fault body].

## Floating IP quota exhaustion

Use the [Floating IP quota scenario](network-quotas.md#exercise-floating-ip-quota-exhaustion)
to observe `409 OverQuota`, delete an allocation to free capacity, and
retry through Gophercloud. The default project limit is 50; a dedicated
SandStack administrator control can override it deterministically.

## Verification

Run `go test ./...` to exercise allocation, association through the
router gateway, disassociation, filtering, pagination, error statuses,
explicit hosting router changes, router-only allocations, and the effects on routers
and ports. Gophercloud v2.15.0 tests cover the
client flow. HTTP tests use the [floating IP create reference],
[floating IP list reference], [floating IP details reference],
[floating IP update reference], and [floating IP delete reference].
The detail outage tests use Gophercloud to observe association changes
through one transient failure, check independent lists, tags, and Nova
address reads, and assert the injected response and control errors over
HTTP. Application tests cover concurrent consumption and cleanup on
deletion, reset, and ID reuse. These checks run against SandStack; no
reference OpenStack deployment was observed for this control scenario.

Description tests use SDK create, read, update, filtering, omission,
clearing, and address reuse while preserving the association, router,
status, tags, and port view. A pending detail failure survives lists and
updates and is consumed by one detail read. Raw HTTP checks cover exact
validation errors, Unicode limits, rejected lease and binding changes,
access rules, repeated filters, and next/previous pagination. These
source-backed checks follow Neutron
`0ad890364c4c5d718332c53acf79240f41d1b440` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
default-branch commits, against SandStack without a reference OpenStack
deployment. See the [Neutron standard floating IP attributes].

Owner-filter tests exercise both Gophercloud aliases, project isolation,
OR within repeated values, AND across aliases and other selectors, literal
query values, and next/previous pagination. Lists leave a scheduled detail
failure pending; one detail read consumes it and a retry sees the unchanged
allocation. These source-backed checks use the same Neutron and neutron-lib
revisions as the description tests and run against SandStack without a
reference OpenStack deployment.

Encoded-path regressions exercise floating IP detail, association
updates, and deletion through Gophercloud and raw HTTP. They check
canonical identity, literal descriptions, disassociation and reassociation,
address reuse, authorization, double encoding, and body validation.
Updates leave the one-shot detail failure pending, and an equivalent
encoded detail request consumes it. These checks follow Neutron
`0ad890364c4c5d718332c53acf79240f41d1b440` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
upstream commits when added. They run against SandStack without a
reference OpenStack deployment.

[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Neutron floating IP CRUD implementation]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/l3_db.py#L1655-L1784
[floating IP create reference]: https://docs.openstack.org/api-ref/network/v2/#create-floating-ip
[floating IP list reference]: https://docs.openstack.org/api-ref/network/v2/#list-floating-ips
[floating IP details reference]: https://docs.openstack.org/api-ref/network/v2/#show-floating-ip-details
[floating IP update reference]: https://docs.openstack.org/api-ref/network/v2/#update-floating-ip
[floating IP delete reference]: https://docs.openstack.org/api-ref/network/v2/#delete-floating-ip
[Neutron floating IP attributes]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/l3.py#L106-L148
[Neutron L3 exceptions]: https://github.com/openstack/neutron-lib/blob/5.0.0/neutron_lib/exceptions/l3.py#L43-L69
[Neutron floating IP creation]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/l3_db.py#L1514-L1649
[Neutron floating IP subnet selection]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/l3_db.py#L1557-L1565
[Neutron fixed IP subnet checks]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/db/ipam_backend_mixin.py#L410-L438
[Neutron floating IP response]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/l3_db.py#L1250-L1283
[Neutron floating IP detail fields]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/l3_db.py#L1250-L1283
[Neutron floating IP read policy]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/conf/policies/floatingip.py#L102-L121
[Neutron HTTP fault conversion]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/api/api_common.py#L486-L494
[Neutron HTTP fault body]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/api/api_common.py#L524-L536
[Neutron router selection]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/l3_db.py#L1294-L1343
[Neutron internal address selection]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1376-L1409
[Neutron port association checks]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/l3_db.py#L1364-L1410
[Neutron association update]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/l3_db.py#L1446-L1509
[Neutron empty association update]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L1476-L1490
[Neutron floating IP address policy]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/floatingip.py#L61-L77
[Neutron floating IP port fixed IPs]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1554-L1569
[Neutron IPAM exceptions]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/ipam/exceptions.py#L34-L35
[Neutron IP address validator]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py#L689-L743
[Neutron initial floating IP status]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/services/l3_router/l3_router_plugin.py#L186-L199
[Neutron L3 agent status reports]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/agent/l3/router_info.py#L1012-L1025
[Neutron interface checks]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/l3_db.py#L1113-L1140
[Neutron gateway removal]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/l3_db.py#L464-L498
[Neutron fixed IP guard]: https://github.com/openstack/neutron/blob/ba84fbf374cc7f5055eb2ff4ebc34d2a19cbbc3d/neutron/db/l3_db.py#L1816-L1829
[Neutron port disassociation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1869-L1897
[Neutron explicit floating IP router selection]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/l3_db.py#L1345-L1444
[Neutron router-only floating IP tests]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/tests/unit/extensions/test_l3.py#L3500-L3557
[Neutron writable router attribute]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/floatingip_router_writable.py#L51-L61
[Neutron association update with explicit routers]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/l3_db.py#L1446-L1492
[Neutron router deletion]: https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/l3_db.py#L625-L653

[Neutron description attribute]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L27
[Neutron description validator]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/validators/__init__.py#L318-L337
[Neutron description validation]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/attributes.py#L208-L237
[Neutron description filter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L212-L250
[Neutron description query parsing]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/api_common.py#L77-L145
[Neutron standard floating IP attributes]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/models/l3.py#L73-L115

[Neutron floating IP collection filters]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/l3_db.py#L1786-L1801
[Neutron owner column alias]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_base.py#L25-L45
[Neutron owner filter matching]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L221-L250
[Neutron project visibility]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/model_query.py#L153-L173
[Neutron object filter conversion]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/objects/router.py#L416-L426
[Neutron object field conversion]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/objects/base.py#L511-L534

[Floating IP paged collection]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/l3_db.py#L1786-L1801
[Floating IP object pager]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/objects/base.py#L132-L141
[Floating IP scoped marker lookup]: https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/objects/db/api.py#L24-L35
[Neutron field selection]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L290-L345

## Refused requests

A refused association or floating network carries
[Neutron's message](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1357-L1545):
`Bad floatingip request: ...` names the network or port for a network that is
not external or has no IPv4 subnet, a port without a usable fixed IPv4 address,
and a `fixed_ip_address` without a `port_id`. An unreachable port answers
`404 ExternalGatewayForFloatingIPNotFound` with the external network, subnet, and
port IDs, and an already associated fixed IP answers
`409 FloatingIPPortAlreadyAssociated` with both addresses and IDs. A DHCP port
cannot take a floating IP, and its message keeps the unfilled placeholder
[`Port %(id)s`](https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L1377-L1380) as Neutron's does.

[unique constraint]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/models/l3.py#L109-L113
