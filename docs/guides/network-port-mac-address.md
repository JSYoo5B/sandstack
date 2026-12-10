# Create a port with a chosen MAC address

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

## Network ownership and scope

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
the MAC ownership check. This scenario adds no administrator cross-project
permissions. MAC updates, bound-VIF checks, and post-creation regeneration
are outside it; `mac_address` remains unsupported in port updates. The
full `port-mac-address-regenerate` extension remains unadvertised.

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

Gophercloud tests exercise chosen-MAC creation, typed reads and filters,
address-pair inheritance, duplicate rejection, cross-network reuse,
delete/retry, and shared-network ownership boundaries. HTTP checks cover
conversion, null regeneration, error bodies, and state preservation.
Application tests cover allocation and failure ordering, service-port
collisions, cleanup, and deterministic generation. Parser expectations
come from the pinned source executed under CPython 3.14.10. These are
source-backed SandStack checks, without a reference OpenStack deployment
observation or runtime Python dependency.
