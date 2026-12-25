# Resource fault toggles

Use these SandStack controls to inject faults, capture stale reads, and
schedule a one-shot read or update failure. Send `X-SandStack-Admin-Token`
with the configured `SANDSTACK_ADMIN_TOKEN`. Missing, incorrect, or repeated
admin token headers receive `401` before resource state changes.

Each control path below is relative to `/_sandstack`. Replace `{id}`
with the resource's stored ID. The linked guides describe the supported resources,
states, and client-visible effects.

| Resource path | Toggle suffixes | Guide |
| --- | --- | --- |
| `/compute/servers/{id}` | `fault`, `stale-detail`, `unavailable-detail` | [Nova fault controls](compute-faults.md) |
| `/network/networks/{id}` | `fault`, `stale-detail`, `unavailable-detail` | [Networking sandbox](network.md) |
| `/network/ports/{id}` | `unavailable-update` | [Fail the next port update](network-ports.md#fail-the-next-port-update) |
| `/network/floatingips/{id}` | `unavailable-detail` | [Floating IPs](network-floating-ips.md) |
| `/image/images/{id}` | `unavailable-detail` | [Image metadata](image.md#fail-the-next-image-metadata-read) |
| `/image/images/{id}` | `deactivated`, `unavailable-download` | [Image data](image-data.md) |
| `/volume/volumes/{id}` | `fault`, `stale-detail`, `unavailable-detail` | [Block Storage sandbox](volume.md) |
| `/volume/snapshots/{id}` | `unavailable-detail` | [Volume snapshots](volume-snapshots.md) |

`PUT` enables a toggle and `DELETE` clears it. A successful request returns
`204` with an empty body. No request body is needed. Resource IDs are
decoded once per path segment: an escaped unreserved character selects the
same resource, while a double-escaped ID returns `404`. Unknown resources
also return `404` and leave existing resources unchanged. The volume `fault`
control returns `409` for a [volume with an operation in
progress](volume.md#inject-and-clear-a-volume-fault). The image `deactivated`
and `unavailable-download` controls return `409` to `PUT` for an
[image without data](image-data.md#deactivate-and-reactivate-an-image).

For example, enable an outage with `PUT` to a resource's
`unavailable-detail` URL. Its next authorized SDK detail read returns
`503`; retrying reads the same resource state. Repeating `PUT` keeps one
failure pending. Send `DELETE` before the detail read to cancel the failure.
The [sandbox reset](reset.md) also clears these toggles.

A client that retries `503` by itself consumes the one failure before its
caller sees it. openstacksdk does so for images: its
[defaults][openstacksdk retry defaults] allow five retries, and its
[Image proxy][openstacksdk Image proxy] retries `503`. Set
`image_status_code_retries: 0` in `clouds.yaml` to observe the image failures.
Its Compute, Network, and Block Storage clients report the failure unless
`{service}_status_code_retries` is set.

A port's `unavailable-update` toggle returns `503` on its next valid,
authorized API update and leaves the existing port state intact. Retrying
applies the update. Send `DELETE` to cancel a pending failure.

Project-scoped list failures have separate controls for each collection:

| Collection | Control path |
| --- | --- |
| [Networks](network-list-fault.md) | `/network/projects/{project_id}/unavailable-list` |
| [Subnets](subnet-list-fault.md) | `/network/projects/{project_id}/subnets/unavailable-list` |
| [Ports](port-list-fault.md) | `/network/projects/{project_id}/ports/unavailable-list` |
| [Images](image-list-fault.md) | `/image/projects/{project_id}/unavailable-list` |
| [Volumes](volume-list-fault.md) | `/volume/projects/{project_id}/unavailable-list` |

Their scope is the requesting project's list.

Network, subnet, port, router, Floating IP, security group, rule, and RBAC
policy quota exhaustion use separate
[project quota controls](network-quotas.md#exercise-network-quota-exhaustion)
at `/network/projects/{project_id}/network-quota`,
`/network/projects/{project_id}/subnet-quota`,
`/network/projects/{project_id}/port-quota`,
`/network/projects/{project_id}/router-quota`,
`/network/projects/{project_id}/floatingip-quota`,
`/network/projects/{project_id}/security-group-quota`,
`/network/projects/{project_id}/security-group-rule-quota`, and
`/network/projects/{project_id}/rbac-policy-quota`, with an explicit numeric
limit rather than a toggle.

## Verification

The assembled-server tests use Gophercloud v2.15.0 to read server, network,
floating IP, image, volume, and snapshot baselines. Encoded control URLs
enable one failure, preserve the baseline on retry, and cancel a pending
failure. Raw HTTP checks reject invalid admin headers and double-escaped
IDs without changing the SDK-visible state. Port update checks observe one
pre-publication failure and a successful retry through Gophercloud. The
tests exercise SandStack's own control API.

[openstacksdk retry defaults]: https://github.com/openstack/openstacksdk/blob/8999ec66a3f50c358fc4eff0dadcb6a996647b82/openstack/config/defaults.json#L3-L5
[openstacksdk Image proxy]: https://github.com/openstack/openstacksdk/blob/8999ec66a3f50c358fc4eff0dadcb6a996647b82/openstack/image/v2/_proxy.py#L82
