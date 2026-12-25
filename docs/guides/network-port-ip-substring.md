# Select a port by part of its fixed IP

Use `ports.FixedIPOpts.IPAddressSubstr` in Gophercloud v2.15.0 to select an
allocated IPv4 address before [binding its port to a server](compute-servers.md).
Authenticate with the [Identity fixture](identity.md) and discover the
Networking v2 client as in the [Networking sandbox](network.md).

```go
opts := ports.ListOpts{
    NetworkID: networkID,
    FixedIPs: []ports.FixedIPOpts{
        {IPAddressSubstr: "10.66.0.1", SubnetID: subnetID},
    },
    Limit: 1,
}
pages, err := ports.List(client, opts).AllPages(ctx)
```

For addresses `10.66.0.10`, `10.66.0.11`, and `10.66.0.20`, this selects
the first two. The substring can occur anywhere in the canonical address;
it is not a CIDR or a prefix-only selector. Repeated `ip_address_substr`
conditions are alternatives. Subnet, exact IP, network, name, device and
other supported port conditions must also match. Project visibility
remains in force. Pagination retains the original repeated `fixed_ips`
query values, including duplicates.

The native query uses SQL `LIKE` with `%` on both sides of each operand.
Consequently `%` matches zero or more characters and `_` matches one
character. For example, `10.66.0.1_` selects `.10` and `.11`, and
`10.66.%` selects all three sample addresses. Dots and other ordinary
characters are literal. An empty operand or `%` matches every port with an
allocated address, while a port with `fixed_ips: []` remains excluded.
Gophercloud omits an empty `IPAddressSubstr` field; use raw
`fixed_ips=ip_address_substr%3D` to send that empty operand explicitly.

The parser splits each `fixed_ips` entry at the first `=` and applies
Python whitespace trimming to the substring key and value. An unknown
inner key or malformed entry returns `400`. An operand with a backslash selects nothing when it also needs a character that no address
holds, as `^10\.` does with its `^`. Any other backslash returns `400` with
`Fixed IP substring filters do not support backslash escaping.`, because
MySQL and PostgreSQL read it as an escape in `LIKE` and SQLite does not.
This scenario covers canonical IPv4 addresses; it adds no IPv6
provisioning or SQL backend configuration.

Select one unbound port with the SDK, then pass its ID as
`servers.Network{Port: selected.ID}` to the existing server create flow.
The port retains its fixed address while its device ID and owner identify
the new server. Other ports and the parent network remain unchanged.
Filtering and binding leave a pending parent-network
[detail outage](network.md#fail-the-next-network-detail-read) untouched;
one subsequent network GET fails with `503` and an explicit retry returns
the baseline network state.

## Extension and verification

SandStack advertises `ip-substring-filtering` with the native descriptor's
name, description and update timestamp. This shim has no new attributes
or extension dependencies. Its advertisement covers the supported query
subset above, including the explicit escaping and IPv4 limits.

The baseline is Neutron `be191840c3d7a746ed33717b74fad1d57cbbbe6b`
and neutron-lib `e41f4032161fb41dcef9c751c015592ebe769734`, verified as
their latest default-branch commits for this scenario. The [ML2 query]
adds the `LIKE` alternatives to the existing exact-filter query; the
[fixed-IP converter] defines splitting, trimming and repeated operands;
the [extension descriptor] defines its discovery metadata. Exact IP and
subnet selectors retain their existing [fixed-IP guide](network-ports.md#filter-ports-by-fixed-ip)
contract.

Gophercloud tests select paginated candidates, combine subnet conditions,
exercise wildcards, bind a selected port through Nova, and observe a
pending network failure without other state changes. Raw HTTP tests
check literals, wildcards, empty operands, Python whitespace, first-equals
parsing, repeated queries through pages, project isolation, escaping
rejection and extension metadata. Application tests check wildcard
backtracking, allocation exclusion, address changes, release and reuse.
Run `go test ./...` to execute these source-backed checks against
SandStack. No reference Neutron deployment or SQL backend comparison was
run for this scenario.

[ML2 query]: https://github.com/openstack/neutron/blob/be191840c3d7a746ed33717b74fad1d57cbbbe6b/neutron/plugins/ml2/plugin.py#L2617-L2626
[fixed-IP converter]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/converters.py#L118-L148
[extension descriptor]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/ip_substring_port_filtering.py#L20-L63
