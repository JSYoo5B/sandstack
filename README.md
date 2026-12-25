# SandStack

SandStack is a lightweight OpenStack test sandbox with programmable faults.
It runs as an ephemeral dependency for automated tests of OpenStack clients.
The fixture supports Keystone password and application credential
authentication, application credential management, and catalog discovery.
Nova covers server creation and deletion, server reads, power actions,
locks, action history, console output, metadata, flavor lookup, volume
attachment, key pairs, and server groups. Glance covers image creation, upload, download, deletion, and sharing.
Lifecycle operations cover Neutron networks, subnets, ports, logical
routers with external gateways, and floating IPs, as well as Cinder volumes,
snapshots, backups with restore, volume transfers, and uploads to Glance
images.
Tests can alter fixture state, observe stale reads, and reset the sandbox
between cases.

The [emulation decision](docs/decisions/0002-emulate-openstack-apis.md)
describes what the sandbox is designed to emulate.

## Run the sandbox

With Go 1.25 or later, start a sandbox with a disposable user and project.

```sh
export SANDSTACK_USERNAME=fixture-user
export SANDSTACK_PASSWORD=fixture-password
export SANDSTACK_PROJECT=fixture-project
export SANDSTACK_ADMIN_TOKEN=fixture-admin-token
go run ./cmd/sandstack
```

Optionally set `SANDSTACK_ADMIN_PASSWORD` to give the bootstrap `admin` user
a password, as described in the [Identity bootstrap](docs/guides/identity.md#bootstrap).

It listens on `127.0.0.1:8080` by default. Use
`http://127.0.0.1:8080/identity/v3` as the Identity URL with domain `Default`
for the user and project. For scenarios that cross a project boundary,
create projects, users, and grants through the Keystone API with an
administrator token from the SandStack control, as described in
[Additional identities](docs/guides/identity.md#additional-identities).
The four variables above are required. State is kept in memory, so a restart
starts from the fixtures.

Tests that run in parallel can start one sandbox each. Build it once with
`go build -o sandstack ./cmd/sandstack`, start that binary with
`SANDSTACK_LISTEN_ADDR=127.0.0.1:0`, and read the chosen address from the
`SandStack listening` line on standard error. Killing a `go run` process leaves
the server that it started running.

| Variable | Use |
| --- | --- |
| `SANDSTACK_LISTEN_ADDR` | Listen address instead of `127.0.0.1:8080`. |
| `SANDSTACK_PUBLIC_URL` | HTTP or HTTPS origin that clients use to reach SandStack, for the URLs in responses. Unset or empty takes the scheme and host of each request. |
| `SANDSTACK_COMPLETE_VOLUME_OPERATIONS` | `true` [finishes volume operations](#held-states) at once. Unset or empty means `false`; any value that is not a boolean stops startup. |
| `SANDSTACK_RECLAIM_INSTANCE_INTERVAL` | Seconds that a deleted server stays [`SOFT_DELETED`](docs/guides/compute-servers.md#soft-deletion). Unset, empty or `0` deletes servers at once; any other value that is not a whole number of seconds stops startup. |
| `SANDSTACK_BAREMETAL` | `true` serves the [Bare Metal API](docs/guides/bare-metal.md). Unset or empty means `false`; any value that is not a boolean stops startup. |
| `SANDSTACK_DNS` | `true` serves the [DNS API](docs/guides/dns.md). Unset or empty means `false`; any value that is not a boolean stops startup. |
| `SANDSTACK_KEY_MANAGER` | `true` serves the [Key Manager API](docs/guides/key-manager.md). Unset or empty means `false`; any value that is not a boolean stops startup. |
| `SANDSTACK_LOAD_BALANCER` | `true` serves the [Load Balancer API](docs/guides/load-balancer.md). Unset or empty means `false`; any value that is not a boolean stops startup. |
| `SANDSTACK_PLACEMENT` | `true` serves the [Placement API](docs/guides/placement.md). Unset or empty means `false`; any value that is not a boolean stops startup. |

The token's catalog lists the service endpoints: `/identity/v3`,
`/compute/v2.1/{project_id}`, `/network`, `/image` and
`/volume/v3/{project_id}`, and `/baremetal`, `/dns`, `/key-manager`,
`/load-balancer` and `/placement` when those services are on. To try the API
with `curl`, get a token as in the
[Identity guide](docs/guides/identity.md#configuration). SandStack controls are
under `/_sandstack` and take `SANDSTACK_ADMIN_TOKEN` in the `X-SandStack-Admin-Token` header.

## Use the `openstack` CLI

Point the client at the sandbox as the fixture user:

```sh
export OS_AUTH_URL=http://127.0.0.1:8080/identity/v3 OS_IDENTITY_API_VERSION=3
export OS_USERNAME=fixture-user OS_PASSWORD=fixture-password OS_USER_DOMAIN_NAME=Default
export OS_PROJECT_NAME=fixture-project OS_PROJECT_DOMAIN_NAME=Default
openstack catalog list
```

To act as the administrator, start SandStack with `SANDSTACK_ADMIN_PASSWORD` too,
then set `OS_USERNAME` and `OS_PROJECT_NAME` to `admin` and `OS_PASSWORD` to that
password. For a system-scoped token, unset `OS_PROJECT_NAME` and
`OS_PROJECT_DOMAIN_NAME` and set `OS_SYSTEM_SCOPE=all`. The policies of
[Compute](docs/guides/compute-policy.md#domain--and-system-scoped-tokens) and
[Block Storage](docs/guides/volume-policy.md#domain--and-system-scoped-tokens)
refuse most requests of such a token, as Nova and Cinder do.

The optional services need the client's plugins: `python-octaviaclient`,
`python-designateclient`, `python-barbicanclient`, `osc-placement`, and
`python-ironicclient`.

## Held states

Some operations stay in a transitional status until a test finishes or fails
them: [volume creation](docs/guides/volume.md) and other volume operations,
[snapshots](docs/guides/volume-snapshots.md), and
[backups and restores](docs/guides/volume-backups.md). A new volume therefore
stays `creating`. Server [builds](docs/guides/compute-servers.md#wait-for-the-server),
[actions](docs/guides/compute-actions.md#hold-server-actions) such as reboot,
rebuild and resize, and [images](docs/guides/compute-snapshots.md) finish at
once unless a test holds them.

Clients that do not call the controls, such as the `openstack` CLI, can run
with `SANDSTACK_COMPLETE_VOLUME_OPERATIONS=true`. Volume creation and
extension, snapshot and backup creation, restore, migration and re-imaging
then succeed as if their completion control ran at once. The response still
reports the transitional status; the next read shows the outcome. Requests
that fail, including a volume type no backend can host, still fail, and
injected faults still apply.

## Not served

SandStack is a control-plane emulator: it runs no instances, network traffic
or storage. It also serves no VPNaaS, FWaaS, BGP or metering APIs, no
Glance `web-download` import or image location registration, and no federated
sign-in route; it trusts no identity from request headers.

## Guides

The [Identity guide](docs/guides/identity.md)
covers token invalidation, reauthentication, and
[application credentials](docs/guides/identity-application-credentials.md). The
[Compute guide](docs/guides/compute.md) covers Nova server operations and
links to the [server boot guide](docs/guides/compute-servers.md),
[snapshot guide](docs/guides/compute-snapshots.md),
[resize guide](docs/guides/compute-resize.md),
[shelve guide](docs/guides/compute-shelve.md),
[rescue guide](docs/guides/compute-rescue.md),
[external event guide](docs/guides/compute-external-events.md),
[service guide](docs/guides/compute-services.md),
[fault controls](docs/guides/compute-faults.md),
[metadata guide](docs/guides/compute-metadata.md),
[key pair guide](docs/guides/compute-keypairs.md),
[server group guide](docs/guides/compute-server-groups.md),
[server share guide](docs/guides/compute-server-shares.md),
[host aggregate guide](docs/guides/compute-aggregates.md),
[limits guide](docs/guides/compute-limits.md),
[usage guide](docs/guides/compute-usage.md),
[availability zone guide](docs/guides/compute-availability-zones.md),
[action history guide](docs/guides/compute-actions.md),
[console output guide](docs/guides/compute-console.md), and
[policy guide](docs/guides/compute-policy.md). The
[Networking guide](docs/guides/network.md) covers Neutron resources and
network downtime. The [Image guide](docs/guides/image.md) covers Glance
downloads and image deactivation and links to the
[member](docs/guides/image-members.md), [import](docs/guides/image-import.md),
and [metadata definition](docs/guides/image-metadefs.md) guides. The [Block Storage guide](docs/guides/volume.md)
covers provisioning, metadata, and errors, with separate
[snapshot](docs/guides/volume-snapshots.md),
[retype](docs/guides/volume-retype.md),
[backup](docs/guides/volume-backups.md),
[transfer](docs/guides/volume-transfers.md),
[limits](docs/guides/volume-limits.md),
[summary](docs/guides/volume-summary.md),
[list filter](docs/guides/volume-list-filters.md),
[generic group](docs/guides/volume-groups.md),
[attach action](docs/guides/volume-attach-actions.md),
[attachments](docs/guides/volume-attachments.md),
[image upload](docs/guides/volume-upload-image.md), and
[policy](docs/guides/volume-policy.md) guides.
The [Load Balancer guide](docs/guides/load-balancer.md) covers the optional
Octavia API, the [DNS guide](docs/guides/dns.md) the optional Designate API,
the [Key Manager guide](docs/guides/key-manager.md) the optional Barbican API,
the [Placement guide](docs/guides/placement.md) the optional Placement API, and
the [Bare Metal guide](docs/guides/bare-metal.md) the optional Ironic API.
The [resource control guide](docs/guides/resource-controls.md) describes shared
admin-token and resource-ID behavior for fault controls.
[Unknown paths and unsupported methods](docs/guides/unmatched-requests.md)
describes error responses outside the supported operations.
[Health checks](docs/guides/healthcheck.md) describes each service's
`/healthcheck` path.

[Inspect recent requests](docs/guides/requests.md) to verify what a client
attempted. [Reset the sandbox](docs/guides/reset.md) between test cases to
restore fixtures and invalidate issued tokens.

See the [decision index](docs/decisions/README.md) for architecture and
[Contributing](CONTRIBUTING.md) for development guidance.
