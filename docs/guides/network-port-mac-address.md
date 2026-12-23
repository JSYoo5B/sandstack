# Choose or regenerate a port MAC address

Use Gophercloud v2.15.0 `ports.CreateOpts.MACAddress` to create a port
with a specific MAC on a network owned by the caller's project. Create,
detail, and list responses retain its canonical lowercase six-octet
address. Use `ports.ListOpts.MACAddress` to find it; existing
[MAC filters](network-ports.md#filter-ports-by-mac-address) normalize alternate text forms.
The scenario covers API configuration, not packet forwarding or DHCP
traffic.

The caller may omit the field to keep ordinary generated-MAC behavior.
The ML2 `port-mac-address-regenerate` creation profile also accepts JSON
`mac_address: null`, generating a new address while retaining explicit
field presence for policy checks. Use `ServiceClient.Post` or a request
builder for null; the SDK's ordinary string field omits an empty value.
An explicit empty JSON string is invalid.

## Canonicalize and validate the input

The source baseline uses netaddr 1.3.0. Text forms such as
`02-AA-BB-CC-DD-01` canonicalize to `02:aa:bb:cc:dd:01`. Decimal and
low-valued EUI64 representations follow the same sanitizer before MAC
validation. Zero and broadcast addresses are invalid. Other multicast
addresses pass this port-address validator; the stricter rules for
explicit allowed-address-pair MACs are separate.

| JSON input | Result |
| --- | --- |
| `"02-AA-BB-CC-DD-01"` | `02:aa:bb:cc:dd:01` |
| `1`, `true`, or `"１"` | `00:00:00:00:00:01` |
| `"00:00:00:00:00:00:00:01"` | `00:00:00:00:00:01` |
| `false` or `0` | `400 HTTPBadRequest`, with the canonical zero address in the diagnostic |
| `"ff:ff:ff:ff:ff:ff"` or malformed text | `400 HTTPBadRequest` |
| A floating-point number, list, or object | Generic `500 HTTPInternalServerError` from the native uncaught converter error |
| An EUI value above 48 bits that reaches EUI48 formatting | Generic `500 HTTPInternalServerError` |

Validation errors use the `NeutronError` envelope, for example:

```json
{"NeutronError":{"type":"HTTPBadRequest","message":"Invalid input for mac_address. Reason: '00:00:00:00:00:00' is not a valid MAC address.","detail":""}}
```

## Observe network-wide uniqueness

A requested MAC must be unused by every port on that network, including
ports owned by other projects and service ports. The same MAC on another
network is allowed. A duplicate returns `409 MacAddressInUse`:

```json
{"NeutronError":{"type":"MacAddressInUse","message":"Unable to complete operation for network <network_id>. The mac address 02:aa:bb:cc:dd:01 is in use.","detail":""}}
```

A rejected duplicate creates no port or IP lease. Delete the original
port to release its MAC and address, then retry. Duplicate-MAC detection
precedes IP allocation, explicit security-group attachment validation,
and extra DHCP option storage. After the MAC check, IP allocation errors
precede port-security and security-group attachment errors. As with other late creation failures,
implicit default security-group initialization can remain after rejection.
Body validation, quota enforcement, and creation policy run before that
initialization.

When an allowed-address-pair entry omits its MAC, it inherits the final
chosen port MAC. If inheritance makes two pairs identical,
`400 DuplicateAddressPairInRequest` precedes DHCP-option storage errors.
The diagnostic is `Request contains duplicate address pair: mac_address
<mac> ip_address <ip>.`; raw duplicates with no submitted MAC use `None`,
while resolved duplicates report the chosen MAC. Existing groups, tags,
timestamps, quota accounting, and
subnet allocation retain their normal behavior. Generated requests also
avoid collisions with existing explicitly chosen addresses. SandStack's
generator remains deterministic through the injected ID source; native
random-address distribution is not reproduced.

## Network ownership on creation

A project may create ordinary automatically addressed ports on a
[shared network](network-rbac.md). Choosing a MAC, including explicit
null regeneration, additionally requires network ownership in the
supported project-member scenario. A shared-network recipient receives
`403 PolicyNotAuthorized` before any port or default-group creation.
For a request containing only the basic fields and MAC, the diagnostic is
`(rule:create_port and rule:create_port:mac_address) is disallowed by policy`.
Other explicitly supplied policy-enforced fields contribute their native
clauses to this diagnostic.

Missing or hidden networks retain `404 NetworkNotFound`; base network
visibility is checked before the MAC-specific rule. A quota failure precedes
the MAC ownership check.

## Update a port MAC address

Use Gophercloud v2.15.0 `ports.UpdateOpts.MACAddress` with `ports.Update`
to change a port's MAC on a network owned by the port's project. The
fixture user starts with `member`. Obtain a Keystone
[administrator token](identity.md#administrator-tokens), resolve the
`manager` role ID, and use [a project user grant](identity-grants.md#routes)
to grant that role to the fixture user on the network's project. Authenticate
as the fixture user again with that project scope and use the resulting
token for the network request.

`PUT /ports/{port_id}` returns `200` with the updated `port`. String
values use the same canonicalization and validation as creation. For
regeneration, use `ServiceClient.Put` to send
`{"port":{"mac_address":null}}`. This generates a different unused MAC
on the same network. Omission preserves the current MAC. Sending its
current canonical value still requires MAC update authorization. When the
request changes no other field, the revision and update timestamp stay the
same. Use detail reads and the MAC list filter to observe the result.

An explicit MAC, including null, requires `manager` on the owned network,
or `admin` or `service` on the requesting scope. The latter roles bypass
the MAC-specific network ownership check for a port in the token's project.
`admin` and `service` also reach ports of other projects; see
[Networking policy](network-policy.md).
A caller without the necessary role or network ownership receives
`403 PolicyNotAuthorized`. For a MAC-only request the diagnostic is
`(rule:update_port and rule:update_port:mac_address) is disallowed by policy`.

For an authorized change, IP allocation errors in the same request take
precedence over `409 MacAddressInUse`. On creation, MAC uniqueness is
checked first. A rejected update preserves the original port and its
allocations. Omit `allowed_address_pairs` to keep the stored pairs, including
their existing MACs. When supplying replacement pairs, entries with an
omitted MAC inherit the resulting port MAC.

A real MAC change on a port with a `network:` device owner returns
`409 UnsupportedPortDeviceOwner`. For a router interface, the pinned
diagnostic is `Operation mac address update is not supported for device_owner
network:router_interface on port <built-in function id>.` An authorized
request that supplies the same MAC passes this check.

A new MAC, including a regenerated one, on a port whose `binding:vif_type` is
neither `unbound` nor `binding_failed` answers `409 PortBound`. Ports with a
`network:` device owner follow the service-port rule above instead, as the OVN
driver gives them no host. Dataplane behavior is outside this profile.

## Source and verification

The baseline is Neutron `be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c`,
neutron-lib `cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e`, and netaddr
1.3.0 `85a7b25304732785ddee31be3a644a77a243a978`, pinned by OpenStack
[requirements](https://github.com/openstack/requirements/blob/610152fb0595adccb4344bb3a958a6006fa61712/upper-constraints.txt).

- [MAC sanitizer and null generation](https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/converters.py#L343-L372).
- [MAC validation](https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/validators/__init__.py#L646).
- [netaddr EUI interpretation](https://github.com/netaddr/netaddr/blob/85a7b25304732785ddee31be3a644a77a243a978/netaddr/eui/__init__.py#L330-L427).
- [Network and MAC checks before allocation](https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/db/db_base_plugin_v2.py#L1549-L1587).
- [Creation policy](https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/port.py#L159).
- [Request conversion and HTTP errors](https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/api/v2/base.py#L774).
- [MAC update policy](https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/conf/policies/port.py#L557-L573).
- [Explicit null regeneration on update](https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/definitions/port_mac_address_regenerate.py#L28-L37).
- [ML2 bound-VIF check](https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/plugins/ml2/plugin.py#L485-L495).
- [Service-port MAC update restriction](https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/db/db_base_plugin_v2.py#L1541-L1547).
- [IP updates before the port row write](https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/db/ipam_pluggable_backend.py#L457-L482) and [MAC uniqueness in that write](https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/db/ipam_backend_mixin.py#L110-L118).
- [ML2 port and address-pair update order](https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/plugins/ml2/plugin.py#L2010-L2040) and [omitted pair MAC inheritance](https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/db/allowedaddresspairs_db.py#L107-L111).

Gophercloud tests exercise chosen-MAC creation and update, typed reads and
filters, address-pair inheritance, duplicate rejection, cross-network reuse,
delete/retry, and shared-network ownership boundaries. HTTP checks cover
conversion, null regeneration, error bodies, and state preservation.
Application tests cover allocation and failure ordering, service-port
collisions, cleanup, and deterministic generation. Parser expectations
come from the pinned source executed under CPython 3.14.10. These are
source-backed SandStack checks, without a reference OpenStack deployment
observation or runtime Python dependency.
