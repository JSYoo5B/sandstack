# Read server IP addresses

[Compute sandbox](compute.md)

Use a project-scoped Compute client to read a server's current fixed and
floating IP addresses without fetching the full server detail.

## Read all network labels or one label

Gophercloud v2.15.0 exposes both list operations:

```go
pages, err := servers.ListAddresses(compute, serverID).AllPages(ctx)
addresses, err := servers.ExtractAddresses(pages)

networkPages, err := servers.ListAddressesByNetwork(compute, serverID,
    networkLabel).AllPages(ctx)
networkAddresses, err := servers.ExtractNetworkAddresses(networkPages)
```

`GET /servers/{server_id}/ips` returns `200` with an `addresses` object
mapping network labels to address arrays.
`GET /servers/{server_id}/ips/{network_label}` returns the same array under the
selected label directly, without the `addresses` wrapper. Each entry
contains only `version` and `addr`. Fixed addresses precede floating
addresses within a label. These endpoints omit the address type and MAC
fields used by full server detail. See [Nova IP controller] and [Nova IP view].

Both reads decode the server ID path segment once. The one-label read
also decodes the label once, preserving literal percent sequences and
`+` characters in the network name. See [Compute path handling](compute.md).

An instance with no networks returns `{"addresses":{}}`. A known network
with no allocated address has an empty array. An unknown label returns
`404` with `Instance is not a member of specified network`. A missing or
another project's server returns `404`. Invalid authentication returns
`401`; a valid unscoped token requires project scope and receives `403`.
Both project-prefixed and projectless Compute URLs are supported. As in the
other Compute endpoints, a URL project different from the token's project
returns `400`.

At the implemented microversion `2.1`, extra query parameters are ignored.
The response contains all matching addresses in one page. This flow does
not implement the stricter query validation introduced upstream in `2.102`.
See [Nova IP query schema].

## Observe address changes independently of detail faults

Attach or detach a
[network interface](compute-servers.md#attach-and-detach-interfaces) or change a
[floating IP association](network-floating-ips.md). The next IP list reads
the current network state. Server detail's one-shot `503` and retained
snapshot controls do not affect these endpoints, and reading IPs leaves
the pending detail failure in place. These reads also do not add a server
action record.

IP lists expose allocated addresses while a server is held in `BUILD`.
This differs from full server detail, which hides its address map during
the build. The standalone controller reads the network information without
that state check. See [Nova network information] and the
[build control](compute-servers.md).

## Verification

This flow follows Nova
`1163791aba29c321054c0e08f053d2e0fb6d763b`, verified as the latest upstream
commit when added, at microversion `2.1`. Gophercloud tests compare all-label
and one-label reads and observe floating address changes with pending detail
controls. Raw HTTP checks cover address visibility during a held build,
the response wrappers and fields, ownership and authentication, unknown
labels, and ignored query parameters. Application tests verify live
lookups and detached results. These tests run against SandStack; no
reference OpenStack deployment was observed.
Encoded-path regressions also change live interfaces and security groups
while detail is held stale, then compare IP, interface, and group reads and
confirm that the pending detail failure remains untouched.

[Nova IP controller]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/ips.py#L37-L64
[Nova IP view]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/views/ips.py#L28-L55
[Nova IP query schema]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/schemas/ips.py
[Nova network information]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/common.py#L292-L327
