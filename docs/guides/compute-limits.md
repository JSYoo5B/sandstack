# Limits in the Compute sandbox

[Compute sandbox](compute.md)

Use the project token from the [Identity fixture](identity.md) to read
the Nova quota limits of the token's project and the resources it uses.
This guide follows Nova at commit
`6c8054c4143b4f4821295d74c90f23cc473142a7`.

## Read absolute limits

Use `limits.Get` in Gophercloud v2.15.0 with `nil` options. It sends
`GET /limits` under the project-scoped Compute endpoint. Nova v2.1
returns `200` with `{"limits":{"rate":[],"absolute":{...}}}`. `rate` is
always empty. See the [Nova limits controller], [Nova limits view], and
[Gophercloud limits].

At v2.1, `absolute` holds exactly these keys. Nova removes the network
keys at 2.36 and the personality keys at 2.57, but SandStack serves only
v2.1. See the [Nova limits response schema].

| Key | Value | Enforced by SandStack |
|---|---|---|
| `maxTotalInstances` | 10 | No |
| `maxTotalCores` | 20 | No |
| `maxTotalRAMSize` | 51200 (MiB) | No |
| `maxServerMeta` | 128 | Yes, on server create, rebuild, and metadata writes |
| `maxImageMeta` | 128 | Yes, on server snapshots |
| `maxPersonality` | 5 | No |
| `maxPersonalitySize` | 10240 | No |
| `maxTotalKeypairs` | 100 | Yes, per user |
| `maxServerGroups` | 10 | Yes, per project |
| `maxServerGroupMembers` | 10 | Yes, per user in a group |
| `maxTotalFloatingIps` | -1 | No |
| `maxSecurityGroups` | -1 | No |
| `maxSecurityGroupRules` | -1 | No |

The limits are the defaults of Nova's `[quota]` options. Instances,
cores, and RAM share Nova's names and values, but SandStack does not
reject a boot that exceeds them. The floating IP and security group
limits belong to the removed nova-network quotas. Nova keeps them as
resources without a configuration option, so their limit is `-1`. See
[Nova quota defaults], [Nova quota resources], and [Nova default limit].

From microversion 2.36 the floating IP and security group limits and
their usage keys are absent, and from 2.39 `maxImageMeta` is absent and
server snapshots no longer check it. See [Limits and image
metadata](compute-microversion-changes.md#limits-and-image-metadata).

## Read current usage

The same `absolute` object reports the project's usage:

- `totalInstancesUsed` counts the project's servers in every state,
  including `ERROR`, `SHUTOFF`, and servers still building.
- `totalCoresUsed` and `totalRAMUsed` add the vCPUs and MiB of RAM of
  each counted server's current flavor. A resized server awaiting
  confirmation counts with its new flavor.
- `totalServerGroupsUsed` counts the project's server groups.
- `totalFloatingIpsUsed` and `totalSecurityGroupsUsed` are always `0`.

A deleted server stops counting at once. Nova's default quota driver
counts non-deleted instances that are not soft-deleted from the
instance records. A resource without a counter reports zero usage. See
[Nova instance counts] and [Nova usage default].

Every project reads only its own usage. A server booted by an
[additional fixture](identity.md#additional-identities) project changes
that project's counts and leaves the primary project's counts unchanged.

## Read another project's limits

`limits.GetOpts{TenantID: projectID}` sends `?tenant_id=`. Nova checks
`os_compute_api:limits:other_project` whenever `tenant_id` is present,
and its default rule requires the admin role. A token without `admin`
gets `403` for any `tenant_id`, including its own project. An
administrator token reads the named project's limits and usage. Other
query parameters are ignored, as Nova's v2.1 query schema allows. See
[Compute policy](compute-policy.md), the [Nova limits policies], and the
[Nova limits query schema].

## Verification

Run `go test ./...`. Unit tests check the default limits and the usage
counts for servers in `ERROR`, flavors, server groups, another project,
and deleted servers. A Gophercloud test boots an `m1.small` server in an
additional fixture project and checks the full absolute limits and the
unchanged primary project usage. Another checks the `403` for
`tenant_id`. A raw HTTP test checks the exact v2.1 key set and values on
the projectless and project-scoped URLs against the pinned Nova source.
No reference deployment was observed.

[Nova limits controller]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/limits.py#L41-L76
[Nova limits view]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/views/limits.py#L22-L93
[Nova limits response schema]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/schemas/limits.py#L33-L78
[Nova limits query schema]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/schemas/limits.py#L18-L27
[Nova limits policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/limits.py#L36-L66
[Nova quota defaults]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/conf/quota.py#L57-L183
[Nova quota resources]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/quota.py#L1417-L1447
[Nova default limit]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/quota.py#L887-L889
[Nova usage default]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/quota.py#L115-L127
[Nova instance counts]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/objects/instance.py#L1650-L1678
[Gophercloud limits]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/limits/requests.go#L11-L42
