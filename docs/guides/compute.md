# Compute sandbox

Use the Compute sandbox to test how a client reacts when a running server
reports an instance fault. Authenticate using the
[Identity fixture](identity.md). Use the public `compute` endpoint in
`RegionOne` from the service catalog. `GET /servers/detail` lists the
project's `fixture-server`. Use its ID to read `GET /servers/{server_id}`.
In Gophercloud, `NewComputeV2` selects the endpoint and `servers.List` and
`servers.Get` read these resources.

The catalog uses `/compute/v2.1`. The project-qualified and
projectless URLs accept an `X-Auth-Token` from the fixture project. Without
a microversion header the responses use baseline Nova v2.1 fields for
server identity, ownership, timestamps, and state; see
[Microversions](#microversions) for later ones. The image ID refers to the [Glance fixture](image.md).
The flavor ID refers to the [Nova flavor fixture](#read-the-server-flavor).

Server GET and detailed lists include `OS-DCF:diskConfig` as `AUTO` or
`MANUAL`. See [Disk configuration views](compute-disk-config.md) for default
values and live versus retained reads.

Server and flavor detail reads decode their matched ID path segment once.
For example, `/flavors/%31` reads flavor `1`, while `/flavors/%2531`
looks for the literal ID `%31` and returns `404`. Project-qualified
Compute URLs also compare the decoded project ID with the token's project.
Detail response links use the canonical IDs. See [URI unreserved characters]
and [URI decoding].

## First steps

With the [`openstack` CLI set up](../../README.md#use-the-openstack-cli),
boot a server on a network of its own and stop it:

```sh
openstack network create demo
openstack subnet create --network demo --subnet-range 10.0.0.0/24 demo-subnet
openstack server create --image fixture-image --flavor m1.tiny --network demo --wait demo
openstack server stop demo
openstack server show demo -c status -c addresses
```

[Hold a build](compute-servers.md#wait-for-the-server) to see it in `BUILD`, then
fail it:

```sh
CONTROL=http://127.0.0.1:8080/_sandstack/compute
curl --fail -X PUT -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$CONTROL/hold-builds"
SERVER=$(openstack server create --image fixture-image --flavor m1.tiny --network demo held -f value -c id)
openstack server show held -c status
curl --fail -X PUT -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$CONTROL/servers/$SERVER/fail-create"
openstack server show held -c status -c fault
curl --fail -X DELETE -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$CONTROL/hold-builds"
```

Delete the servers before the network:

```sh
openstack server delete --wait demo held
openstack network delete demo
```

## Microversions

SandStack advertises Compute API microversions **2.1** to **2.104** and
negotiates them as Nova does on every Compute route. Gophercloud sends
`ServiceClient.Microversion` in both `OpenStack-API-Version: compute X.Y`
and `X-OpenStack-Nova-API-Version: X.Y`. The standard header wins; its last
comma-separated `compute` entry is used, the service name is compared
without case, and entries for other services are ignored. Without a
`compute` entry, the last value of the legacy header is used. A request
with neither is served at 2.1, and `latest` selects 2.104.

| Requested version | Status | Fault message |
| --- | --- | --- |
| Absent, `2.1` to `2.104`, or `latest` | Normal | None |
| `X.Y` outside 2.1 to 2.104 | `406` `computeFault` | `Version X.Y is not supported by the API. Minimum is 2.1 and maximum is 2.104.` |
| Not `MajorNum.MinorNum` | `400` `badRequest` | `API Version String ... is of invalid format. Must be of format MajorNum.MinorNum.` |

Responses after negotiation, including later faults, carry
`OpenStack-API-Version: compute X.Y`, `X-OpenStack-Nova-API-Version: X.Y`,
and `Vary` for both headers. A `406` echoes the requested version in the
same headers; a `400` for an invalid version carries none of them. The
token is checked first, and the URL project comparison follows
negotiation. See the [Nova version negotiation], [Nova negotiation
faults], [Nova fault headers], [Nova version limits], and
[microversion-parse header parsing].

The [changes by microversion](compute-microversion-changes.md) list what
each microversion from 2.2 to 2.104 changes.

### Discover the microversion range

Like Nova, any other path below `/compute` that selects no version, such
as `/compute/v3`, answers every method with `300` and a `choices` list
without reading a token. Each `self` link repeats the whole request path
below `/compute/v2.1/`, as Nova's view does. Paths below the unserved
`/compute/v2` answer `404`. See Nova's [URL map] and [version choices].

[URL map]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/etc/nova/api-paste.ini#L20-L31
[version choices]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/versions.py#L30-L93

`GET /compute/` lists the Compute API versions without authentication
and without negotiating a microversion. It returns `200` with one
`versions` entry with `id` `v2.1`, `status` `CURRENT`, `version` `2.104`,
`min_version` `2.1`, `updated` `2013-07-23T11:33:21Z`, and a `self` link
to `/compute/v2.1/`. Nova's deprecated `v2.0` entry is absent because
SandStack does not serve the legacy v2 API.

`GET /compute/v2.1/` returns `200` with the same values in a `version`
object, a `describedby` link to `http://docs.openstack.org/`, and
`media-types` with type `application/vnd.openstack.compute+json;version=2.1`.
It needs no token and negotiates the microversion. The project-qualified
`GET /compute/v2.1/{project_id}/` returns the same document for a token
whose project matches the URL, and `/compute/v2.1` also answers without
the trailing slash. Links use the configured public URL, or
the request host otherwise. See the [Nova version routes], [Nova versions
controller], and [Nova version view].

As in Nova, `/compute/` and `/compute/v2.1` answer every method with the
same document and `200`, so `HEAD`, `OPTIONS`, `POST`, and `DELETE` do not
return `405`. A `Content-Type` other than JSON, the Compute JSON media type,
or `text/plain` gets `415`, and a `POST` or `PUT` body that is not JSON gets
`400`. See [Nova request handling]. Other methods on the project-qualified
document return `404`.

[Nova request handling]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L505-L660

In Gophercloud v2.15.0, `apiversions.List` and `apiversions.Get(ctx,
client, "v2.1")` read these documents from the catalog client, and
`utils.GetSupportedMicroversions` and `utils.RequireMicroversion` read
the range from the catalog endpoint directly. See [Gophercloud compute
version URLs] and [Gophercloud version discovery].

## Projects

Every server belongs to the project that created it and records the
creating user. The fixture server belongs to the primary
[Identity fixture](identity.md) project. An
[additional fixture](identity.md#additional-identities) project uses its own
token and endpoint to list the same flavors and to boot, operate, and
delete its own servers. That covers actions, metadata, console output,
snapshots, resize, rebuild, security groups, interfaces, server groups,
and attachments of its own volumes. Key pairs belong to the user and
server groups to the project. Each project reads its own
[limits and usage](compute-limits.md), and an administrator changes them
with [quota sets](compute-quotas.md).

Nova shows a non-admin token the flavors that are public or granted to its
project, and lists the enabled ones. Both fixture flavors are public, so
every project sees them. An administrator can add private flavors and
grant them to projects. See [Flavor management](compute-flavors.md).

Nova reads an instance with a project filter for a non-admin token, so
another project's server raises `InstanceNotFound` and returns `404`.
SandStack returns the response it gives for an unknown server ID to
reads, updates, actions, and deletes of another project's server. Lists
cover only the token's project unless an administrator sets
`all_tenants`, as described in [List servers in all
projects](compute-policy.md#list-servers-in-all-projects). See the [Nova
instance lookup] and [Nova instance query].

Every route checks Nova's default policy for the token's roles. A
`reader`-only token cannot change servers, and a project-scoped `admin`
token can act on any project's server. See [Compute
policy](compute-policy.md).

When `networks` is omitted, Nova chooses among the project's own networks
that are not shared and every shared network. The external `public`
network belongs to another project, so without a shared network an
additional fixture project starts with no available network and boots
servers without ports. After the project creates a network with a
subnet, Nova creates the server's port there, owned by the project. See
[Choose networks](compute-servers.md#choose-networks) and the [Nova
available networks]. A [snapshot](compute-snapshots.md) creates an image
owned by the server's project.

## Read the server flavor

After `servers.Get`, pass the returned `Flavor["id"]` to `flavors.Get`
using the same authenticated Compute client. Nova v2.1 answers
`GET /flavors/{flavor_id}` with `200` and a `flavor` object. Fixture
flavor `1` is the public, enabled `m1.tiny` with one vCPU, 512 MiB RAM,
and 1 GiB root disk. Flavor `2` is `m1.small` with one vCPU, 2048 MiB
RAM, and 20 GiB root disk. Use it as a [resize](compute-resize.md) target.
The sandbox starts with the ten public flavors that [DevStack
creates][DevStack flavors], none with ephemeral disk or swap:

| ID | Name | vCPUs | RAM (MiB) | Root disk (GiB) |
| --- | --- | --- | --- | --- |
| `1` | `m1.tiny` | 1 | 512 | 1 |
| `2` | `m1.small` | 1 | 2048 | 20 |
| `3` | `m1.medium` | 2 | 4096 | 40 |
| `4` | `m1.large` | 4 | 8192 | 80 |
| `5` | `m1.xlarge` | 8 | 16384 | 160 |
| `c1` | `cirros256` | 1 | 256 | 1 |
| `d1` | `ds512M` | 1 | 512 | 5 |
| `d2` | `ds1G` | 1 | 1024 | 10 |
| `d3` | `ds2G` | 2 | 2048 | 10 |
| `d4` | `ds4G` | 4 | 4096 | 20 |

Nova v2.1 serializes zero swap as an empty string, which Gophercloud
decodes as zero. Unknown flavors return `404`. See the [Nova flavor
reference], [Nova flavor response], [Nova flavor samples], and
[Gophercloud flavor lookup].

### Select a flavor by minimum capacity

Use `flavors.ListDetail` with `flavors.ListOpts{MinRAM: 512, MinDisk: 1}`
to select flavors through `GET /flavors/detail`. RAM is measured in MiB
and disk in GiB. Each supplied minimum is inclusive. A flavor must meet
both when they are supplied together. The list uses the same fields as
the detail response and orders flavors by ID, as Nova's default sort
does. `minRam=8193` returns only `m1.xlarge`. When every flavor falls below
a minimum, the response is `200` with an empty `flavors` array. See the
[Nova flavor list sort].

Both flavor lists accept `minRam`, `minDisk`, `is_public`, which only an
administrator's list applies, `limit`, `marker`, `sort_key`, and `sort_dir`.
See [Page flavor lists](compute-flavors.md#page-flavor-lists), the
[Nova detailed flavor list], and [Gophercloud flavor list options].

### List flavor summaries before selecting a project

`GET /flavors` returns the same filtered flavors with only `id`, `name`,
and `links` on each row. Read the returned ID with `flavors.Get` to inspect
its capacity, then use it in `servers.CreateOpts.FlavorRef`. The basic list
accepts the same query parameters and returns `{"flavors":[]}` when no flavor
matches.

Gophercloud v2.15.0 has no basic flavor list helper. Use its authenticated
service client directly:

```go
var result struct {
    Flavors []struct {
        ID   string `json:"id"`
        Name string `json:"name"`
    } `json:"flavors"`
}
_, err := compute.Get(ctx, compute.ServiceURL("flavors")+"?minRam=513",
    &result, nil)
flavor, err := flavors.Get(ctx, compute, result.Flavors[0].ID).Extract()
```

Basic and detailed lists also accept a live
[unscoped token](identity-unscoped.md). Nova authenticates the user for
these reads and exposes public flavors without a project role. Use a known
versioned Compute endpoint, such as `http://127.0.0.1:8080/compute/v2.1/`,
to build a `gophercloud.ServiceClient{ProviderClient: unscoped,
Endpoint: computeEndpoint}`. The unscoped token has no service catalog.
Flavor detail and server creation require project scope. Exchange the
unscoped token for the discovered project before reading a flavor by ID
or creating a server. A project-prefixed URL with an unscoped token returns
`400` `Malformed request URL: URL's project_id '{id}' doesn't match Context's
project_id 'None'`. A scoped token's project ID takes the place of `None`.

This discovery flow follows Nova
`1163791aba29c321054c0e08f053d2e0fb6d763b`, verified as the latest upstream
commit when added, at microversion `2.1`. From 2.55 each row also has
`description`; see [Microversions](compute-flavors.md#microversions). See the
[Nova basic flavor view], [Nova flavor read controller], and
[Nova user authentication]. The detail read's project requirement follows
[Nova flavor database context] and [Nova project context requirement]; the
URL check follows [Nova URL project check].

### Read flavor extra specs

Use `flavors.ListExtraSpecs(ctx, compute, flavorID).Extract()` with
Gophercloud v2.15.0 to inspect flavor capabilities before creating a server.
`GET /flavors/{flavor_id}/os-extra_specs` returns `200` with
`{"extra_specs":{}}`. Both fixture flavors start with no extra specs. An
administrator can [write extra specs](compute-flavors.md#write-extra-specs).

`flavors.GetExtraSpec` sends
`GET /flavors/{flavor_id}/os-extra_specs/{key}`. A key read on either
fixture returns `404` with `Flavor {id} has no extra specs with key {key}.`.
An unknown flavor returns `404` with `Flavor {id} could not be found.`
before looking up the key. Key paths are decoded once and preserve a
literal `+`.

These reads require a project-scoped token. A live unscoped token receives
`403` before flavor or key lookup. Both project-prefixed and projectless
Compute URLs are supported. Below microversion 2.102, extra query
parameters are ignored; from 2.102 they are refused, as
[Unknown query parameters](compute-microversion-changes.md#unknown-query-parameters)
describes. See [Nova extra-spec reads],
[Nova extra-spec policy], and [Nova extra-spec query schema].

This discovery flow follows Nova
`1163791aba29c321054c0e08f053d2e0fb6d763b`, verified as the latest upstream
commit when it was added.

## Read server IP addresses

Use [server IP address reads](compute-addresses.md) to list current fixed
and floating addresses for all network labels or one label independently
of server detail faults.

## List server summaries

Use `servers.ListSimple` in Gophercloud v2.15.0 for `GET /servers`.
Nova v2.1 returns a `servers` array with each server's ID, name, and
links. The links point to the same resources as the detailed list.
Use the returned ID with `servers.Get` to read the full server.
A list with no matches returns `{"servers":[]}`. See the [Nova server
summary schema] and [Gophercloud basic list].
Use [server pagination](compute-pagination.md) to follow basic or detailed
pages with `Limit` and `Marker`, preserving the view and project URL form.

## Filter the detailed server list

The same filters apply to basic and detailed lists.

The detailed list supports a single `status` filter. Use `?status=ACTIVE`,
`?status=ERROR`, `?status=SHUTOFF`, `?status=PAUSED`, or
`?status=SUSPENDED` to select a state. Values match without regard to
case. An empty, nonmatching, or unknown status produces an empty `servers`
array.

Set `servers.ListOpts.Name` to a regular expression. An unanchored pattern
matches a substring of the current display name. Use `^fixture-server$`
to match the whole name. When both filters are present the server must
match both. An omitted filter leaves its field unrestricted. SandStack uses
Go's regular expression syntax. Nova evaluates patterns in its database,
where the supported syntax can vary. An empty or malformed name pattern
returns `400`. See [query parameters](compute-pagination.md#query-parameters)
for repeated and unrelated keys. See the
[Compute list reference] and [Gophercloud list options].
Use the [current image-reference filter](compute-image-filter.md) to select
servers by their stored image ID alongside these conditions and pagination.
Use [flavor selection](compute-flavor-filter.md) to select the current
public fixture flavor and observe membership through resize confirmation.
Use [fixed IPv4 substring selection](compute-ip-filter.md) to find servers
from live bound-port addresses in the advertised Neutron mode.
Use [changes-since polling](compute-changes-since.md) to select hosted
`ACTIVE` records by their current update time and a timezone-aware checkpoint.

## Rename a server

Use `servers.Update` with the fixture server ID and
`servers.UpdateOpts{Name: "new name"}` in Gophercloud v2.15.0. It sends
`PUT /servers/{server_id}` with `{"server":{"name":"new name"}}`.
A name must have 1 to 255 printable characters in Nova's supported range, with
no leading or trailing whitespace. One final newline is accepted and dropped,
also for rebuild, `createImage`, and `createBackup`. The request also accepts
`OS-DCF:diskConfig`, the access IPs, and the fields that later microversions
add. An empty `server` object keeps the name and update timestamp. A body that
breaks Nova's update schema returns `400` with Nova's message, and a repeated
key keeps its last value. See the [Nova update reference], [Nova update schema],
[Nova name validation], and [Gophercloud update options].

The `200` response contains the updated server in Nova's v2.1 update
format. Use detail and detailed list to read its extended power state and
attached volumes. The update preserves the power state, faults, and
attachments. It returns live state even while a detail snapshot or one-shot
detail outage is set. See the [Nova update response].

The update URL decodes the server ID once. Send the name as a JSON string;
literal percent sequences in that name are preserved. The URI rules linked
above apply to the server's path segment.

## Read and replace server metadata

See [Read and replace server metadata](compute-metadata.md#read-and-replace-server-metadata).

### Merge server metadata

See [Merge server metadata](compute-metadata.md#merge-server-metadata).

### Use an individual metadata item

See [Use an individual metadata item](compute-metadata.md#use-an-individual-metadata-item).

## Stop and start a server

Use the fixture server ID with `servers.Stop` and `servers.Start` in
Gophercloud v2.15.0. Both send `POST /servers/{server_id}/action` under
the same project-scoped Compute endpoint. Send `{"os-stop":null}` to
stop or `{"os-start":null}` to start. A successful action returns `202`
with an empty body. See the [Nova stop reference], [Nova start reference],
and [Gophercloud server actions].

Start, stop, reboot, pause, unpause, suspend, resume, lock, and unlock
decode the server ID in the action URL once. An equivalent encoded UUID
targets the same server and applies the same lock and state checks.
Double-encoded ID text retains its literal percent sequence and returns
`404`. Both project-prefixed and base URLs follow the URI rules above.
See the [Nova power action handlers].

Stop changes `ACTIVE` or `ERROR` to `SHUTOFF` and clears the current
instance fault. Live reads report `OS-EXT-STS:vm_state` as `stopped` and
`OS-EXT-STS:power_state` as `4`. Start changes `SHUTOFF` to `ACTIVE`.
A server in `ERROR` keeps its last power state: `0` if it was never
launched, `4` after a failed evacuation of a stopped server, and otherwise
the state its guest had before the failure. See the [Nova error state].
Repeating either action or calling it in an unsupported state returns
`409` `Cannot '{action}' instance {server_id} while it is in vm_state
{vm_state}`, as do reboot, pause, unpause, suspend, and resume. SandStack completes each accepted transition before it responds.
Check the new state on the same server through detail or the detailed
list. Both actions preserve existing Cinder volume attachments. The stale
detail snapshot and the next-detail-read outage controls still apply to
subsequent detail reads.

## Reboot a server

Use `servers.Reboot` with `servers.SoftReboot` or `servers.HardReboot`
in Gophercloud v2.15.0. It sends `POST /servers/{server_id}/action` with
`{"reboot":{"type":"HARD"}}` or its soft equivalent. Nova v2.1 accepts
uppercase, title case, and lowercase spellings. Unknown types and extra
fields return `400`. An accepted action returns `202` with an empty body.
See the [Nova reboot reference], [Nova reboot schema], and [Gophercloud
reboot options].

Soft reboot requires `ACTIVE`. Hard reboot accepts `ACTIVE`, `SHUTOFF`,
`PAUSED`, `SUSPENDED`, or `ERROR`. A soft reboot in any of the latter
states returns `409` and preserves the state. A successful hard reboot can
recover the injected instance fault. SandStack completes the reboot before
responding, so live detail and detailed list show `ACTIVE` immediately.
Nova runs reboots asynchronously. Stale detail snapshots and scheduled
detail failures remain in place. See the [Nova reboot state checks].

Either reboot also [settles the volumes][Nova stale attachments] that Nova and
Cinder disagree about, even when the reboot then fails:

- The server drops an attachment that Cinder no longer has, for example after
  `os-reset_status` with `attach_status` `detached`, so the volume can be
  attached again. A lost root volume also leaves the list, and deleting the
  server keeps that volume. It attaches again as a data volume. The server
  still counts as volume-backed, and its rebuild returns `500`.
- Cinder deletes an attachment that names the server but that Nova did not
  create, on volumes of the project that requests the reboot.

## Pause and unpause a server

Use `servers.Pause` and `servers.Unpause` with the fixture server ID in
Gophercloud v2.15.0. They send `POST /servers/{server_id}/action` with
`{"pause":null}` or `{"unpause":null}`. Nova v2.1 accepts any value for
the action key. A second action key or an extra field returns `400`. An
accepted action returns `202` with an empty body. See the [Nova pause
reference], [Nova pause schema], and [Gophercloud pause operations].

Pause requires `ACTIVE` and unpause requires `PAUSED`. Any other state,
including an injected `ERROR`, returns `409`. A paused server reports
`OS-EXT-STS:vm_state` as `paused` and `OS-EXT-STS:power_state` as `3`.
Stop, start, and soft reboot return `409` while it is paused. Hard reboot
returns it to `ACTIVE`. See the [Nova pause state checks], [Nova status
mapping], and [Nova power states].

SandStack completes each accepted transition before it responds, so live
detail and the detailed list show the new state immediately. Nova pauses
asynchronously. A paused server accepts volume attachment and metadata
writes. Existing attachments, stale detail snapshots, and scheduled detail
failures remain in place.

## Suspend and resume a server

Use `servers.Suspend` and `servers.Resume` with the fixture server ID in
Gophercloud v2.15.0. They send `POST /servers/{server_id}/action` with
`{"suspend":null}` or `{"resume":null}`. The body rules and responses
match pause: any value for the action key, `400` for a second key or an
extra field, and `202` with an empty body. See the [Nova suspend
reference], [Nova resume reference], [Nova suspend schema], and
[Gophercloud suspend operations].

Suspend requires `ACTIVE` and resume requires `SUSPENDED`. Any other state,
including `PAUSED` or an injected `ERROR`, returns `409`. A suspended
server reports `OS-EXT-STS:vm_state` as `suspended`. Nova stores the
power state reported by the hypervisor driver. SandStack reports `4`,
the shutdown value the libvirt driver reports after it saves the guest
memory state. Stop, start, pause, and soft reboot return `409` while the
server is suspended. A server with memory encryption or accelerators [cannot be
suspended](compute-servers.md#servers-with-guest-security-settings). Hard reboot returns it to `ACTIVE`. See the [Nova
suspend state checks], [Nova suspend completion], [libvirt suspend], and
[libvirt power states].

SandStack completes each accepted transition before it responds. A
suspended server accepts metadata writes but rejects volume attachment and
detachment with `409`. Detaching a volume that is not attached returns
`404` before the state check. See the [Nova detach state checks] and
[Nova detach request order]. As Nova does for every `DELETE`, detachment
ignores a request body. Existing attachments, stale detail
snapshots, and scheduled detail failures remain in place.

## Lock and unlock a server

Use `servers.Lock` and `servers.Unlock` with the fixture server ID in
Gophercloud v2.15.0. They send `POST /servers/{server_id}/action` with
`{"lock":null}` or `{"unlock":null}`. Nova v2.1 accepts any value for the
action key. From microversion 2.73 the value must be `null` or an object
with a `locked_reason`; see [Lock reason](compute-microversion-changes.md#lock-reason).
An action body without exactly one distinct key returns `400` `Malformed request
body`, and an unknown key returns `400` `There is no such action: {key}`.
A repeated key keeps its last value. Refused `reboot`, `lock`, `createImage`,
`resize`, `rebuild`, `rescue`, `addSecurityGroup`, `removeSecurityGroup`,
`os-getConsoleOutput`, and `trigger_crash_dump` bodies carry Nova's schema validation messages at the request's microversion,
before the server lookup. See [Nova action dispatch],
[Nova server action schemas], [Nova rescue schema], [Nova security group action
schema], and [Nova console output schema]. An accepted action returns `202` with an empty body. See the [Nova
lock reference], [Nova unlock reference], [Nova lock schema], and
[Gophercloud lock operations].

Lock and unlock work in any server state, including an injected `ERROR`.
Repeating lock leaves the server unchanged. Unlock succeeds on an unlocked
server and updates the server timestamp each time it runs. Lock updates
the timestamp when it locks the server. See the [Nova lock operations].

A locked server rejects requests from the fixture project with `409`
`conflictingRequest` and the message `Instance {server_id} is locked`.
A token with the `admin` role skips this check, as Nova's `is_admin`
callers do. See [Locks](compute-policy.md#locks).
The lock applies to stop, start, reboot, pause,
unpause, suspend, resume, metadata writes, and volume attachment and
detachment. Nova checks the lock before the server state. Deleting a
missing metadata item or detaching a volume that is not attached returns
`404` before the lock check. Rename and reads are unaffected. See the
[Nova lock check], [Nova detach request order], and [Nova metadata delete
order].

Nova records whether the owner or an administrator set the lock. The
owner cannot unlock a lock that an administrator from another project set,
because that needs the admin-only `unlock_override` rule. See
[Locks](compute-policy.md#locks) and the [Nova lock policies].

Nova reports `locked` in server views from microversion 2.9 and
`locked_reason` from 2.73. At 2.9 or later SandStack reports `locked`,
which Gophercloud reads into `Server.Locked`; see [Lock
state](compute-microversion-changes.md#lock-state). Below 2.9 responses
omit it and Gophercloud leaves `Server.Locked` nil, so check the lock
through a guarded action that returns `409`. From 2.73 the views also
carry `locked_reason`. See the [Nova lock representation].
Reset unlocks the server.

## Administrator server actions

`POST /servers/{server_id}/action` accepts two admin-only actions at every
microversion. Gophercloud sends them with `servers.ResetState` and
`servers.InjectNetworkInfo`. Both return `202` with an empty body. See the
[Nova admin actions], [Nova admin action schemas], and [Nova admin action
policies].

`{"os-resetState":{"state":"active"}}`, or `"error"`, needs
`os_compute_api:os-admin-actions:reset_state`. It sets the state from any
state, ignores a lock, records a `resetState` instance action, and clears
the task state and a pending resize, so `confirmResize` no longer applies.
A held snapshot is abandoned and its queued image is deleted at once; Nova
deletes it when the compute service notices the reset. `active` removes the
server fault. A server reset to `error` shows a `fault` only if it already
had one, whereas Nova also shows a fault recorded before an earlier reset.
The reset keeps the power state, as Nova does until the compute service
synchronizes it, so a stopped server reset to `active` reports
`OS-EXT-STS:power_state` `4`. See the [Nova state reset]. A held build
outlives the reset, and `complete-create` or `fail-create` still finishes it,
because the compute service [starts a
build](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2508-L2520)
whose task state is `scheduling` or none. A held action does not, because Nova
finishes one only while its own task state is set.

`{"injectNetworkInfo":null}` needs
`os_compute_api:os-admin-actions:inject_network_info`. It changes nothing
that the API shows and records no instance action. A locked server returns
`409` to a caller without the `admin` role, and a server without a host
returns `500` `computeFault`, as in Nova. See the [Nova host lookup].

`{"resetNetwork":...}` was removed from Nova and returns `410`
`computeFault` for any value, without reading the server.

[Nova admin actions]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/admin_actions.py
[Nova admin action schemas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/admin_actions.py
[Nova admin action policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/admin_actions.py
[Nova host lookup]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/rpcapi.py#L61-L77

## Passwords and diagnostics

`{"changePassword":{"adminPass":"..."}}` on the action route uses
`os_compute_api:os-admin-password`. It returns `202`, records a
`changePassword` action, and stores no password. The server must be
`ACTIVE` without a task, or the request returns `409`. A lock also returns
`409`, with Nova's `Instance {server_id} is in an invalid state for
'changePassword'`. A server reset to `active` that never launched returns
the same message, and one without a host returns `500` and keeps the
`updating_password` task, as in Nova. A server that never launched also
refuses `resize`, `rebuild`, `rescue`, `shelve`, `createImage`,
`trigger_crash_dump`, start, stop, reboot, pause, unpause, suspend, resume,
metadata writes, and interface and volume attach and detach with that message
and the action's name. A state that does not allow the action is reported
first, as `Cannot '{action}' instance {server_id} while it is in vm_state
{state}`. See the [Nova password action] and
[Nova password checks].

This differs from Nova with libvirt on KVM or QEMU, which returns `409` `QEMU
guest agent is not enabled` unless the image sets `hw_qemu_guest_agent`. See
the [libvirt password check](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L3437-L3443).
SandStack accepts the action for every image, so that clients can exercise
the common password change without preparing an image for it.

`GET /servers/{server_id}/os-server-password` returns `{"password":""}`
and `DELETE` returns `204`. SandStack has no metadata service through which
a guest posts an encrypted password, so `changePassword` does not set one.
See the [Nova server password].

`GET /servers/{server_id}/diagnostics` is admin only. It returns the fixed
values of Nova's fake driver: a flat counter map below 2.48 and the
standardized shape from 2.48. A server without a host returns `409`
`Instance {server_id} is not ready`, and a server whose power state is not
running, or whose guest a [refused
volume](compute-shelve.md#volumes-that-cinder-refuses) destroyed, returns
`409`. That refusal also becomes the server's latest fault, which shows once
the server is in `ERROR`. See the [Nova diagnostics] and [Nova fake driver].

[Nova password action]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/admin_password.py
[Nova password checks]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5109-L5126
[Nova server password]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_password.py
[Nova diagnostics]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_diagnostics.py
[Nova fake driver]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/fake.py#L409-L450

## Back up a server

`createBackup` on the action route takes `name`, `backup_type`, `rotation`,
and optional `metadata` under `os_compute_api:os-create-backup`. It accepts
an `ACTIVE`, `SHUTOFF`, `PAUSED`, or `SUSPENDED` server without a task,
ignores a lock, records a `createBackup` action, and creates a
[snapshot image](compute-snapshots.md) whose `image_type` is `backup`. The
task state is `image_backup` while an upload is held. A volume-backed server
returns `400`. Below 2.45 the `202` has no body and carries a `Location` under the
Compute endpoint, `/compute/v2.1/images/{image_id}`, unless `rotation` is `0`;
from 2.45 the body is `{"image_id":"..."}`.

Rotation keeps the newest `rotation` backups of the same server and
`backup_type`, including the new one, so `0` removes it at once. It runs after
the upload, so a held backup rotates when `complete-image` finishes it and not
after `fail-image`. Deleting the server while the backup is held also rotates
the older backups, unless the compute service is down. A protected image counts but is skipped. A held backup
already shows the boot image's `disk_format` and `container_format`. See the [Nova backup action], [Nova backup checks], and
[Nova backup rotation].

## Force delete and restore

`forceDelete` deletes a server as `DELETE` does, under
`os_compute_api:os-deferred-delete:force`, and returns `202`. A locked server
returns `409`.

`restore` needs a `SOFT_DELETED` server, which exists only with [soft
deletion](compute-servers.md#soft-deletion) enabled. It returns `202`, records a
`restore` action, and makes the server `ACTIVE` with its power state unchanged.
Any other existing server returns `409` and a deleted one `404`. Restoring past
the instance, core or RAM quota of the server's project and user returns `403`.
See the [Nova deferred delete actions] and [Nova restore].

[Nova backup action]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/create_backup.py
[Nova backup checks]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3538-L3581
[Nova backup rotation]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4745-L4791
[Nova deferred delete actions]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/deferred_delete.py
[Nova restore]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2822-L2859
[Nova attachment request schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/volume_attachments.py#L44-L104

## Attach and detach a Cinder volume

Use Gophercloud's `volumeattach.Create` with the fixture server ID and an
`available` volume from the [Block Storage sandbox](volume.md).
`POST /servers/{server_id}/os-volume_attachments` returns `200` with the
attachment below microversion 2.101; see
[Accepted volume attachments](compute-microversion-changes.md#accepted-volume-attachments).
Use `volumeattach.List` and `volumeattach.Get` to read the
collection and a particular attachment. At Nova v2.1 the attachment `id`
and the last segment of the item URL are the volume ID. The list accepts
`offset` and `limit` as non-negative integers; `limit` `0` or above 1000
returns up to 1000 attachments, Nova's default `max_limit`. See the [Nova
attachment list] and [Nova list slicing].

Create, list, show, and delete decode their server and volume ID URL
segments once. Send a canonical volume UUID in the JSON `volumeId` field.
See [Nova attachment identifier handling]. A body outside the [Nova
attachment request schema] of the microversion returns `400` with the schema's
message, such as `'volumeAttachment' is a required property` or `Invalid input
for field/attribute volumeId. Value: x. 'x' is not a 'uuid'`.
Create and delete ignore query parameters at every microversion, as
[Nova attachment writes] declare no query schema.

The fixture server must be `ACTIVE`, `PAUSED`, `SHUTOFF`, `VERIFY_RESIZE`, or
`SOFT_DELETED` to attach. See the [Nova attachment state checks]. A
volume that is not [multiattach](#attach-a-multiattach-volume) can have one
attachment. The requested `device` only has to match the request schema's
pattern, such as `/dev/vda`, `/dev/sdb`, or `/dev/xvdc1`; any other string
returns `400`. It is then ignored and the volume takes the first free device on
the server, as [Nova's libvirt driver
does](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/libvirt/driver.py#L13569-L13589).
A server reporting `ERROR` returns `409`. A volume that
is not `available`, such as one in `creating` or `extending`, returns `400`
`Invalid input received: Invalid volume: Volume {volume_id} status must be
available or downloading to reserve, but the current status is {status}.
(HTTP 400)`, as Nova relays [Cinder's reservation
refusal](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2416-L2469).
A multiattach volume also allows `in-use`, and the message names it. For a
status with `error` in it, Cinder says instead that attachments [can not be
created](https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2476-L2500). From
2.101 the request is accepted and the volume is left unchanged. A
`downloading` volume, which Cinder can reserve, returns `409` here.

`volumeattach.Delete` requires the volume to be `in-use`. Otherwise it
returns `400` `Invalid volume: Invalid input received: Invalid volume: Unable
to detach volume. Volume status must be 'in-use' and attach_status must be
'attached' to detach. (HTTP 400)`, as [Cinder's begin
detaching](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L799-L816)
does. Deleting a server releases its volumes in any status, and they become
`available`. A volume that a server already attached returns `400` `Invalid
volume: volume {volume_id} is already attached to instances: {server_id}`,
because Nova finds its block device mapping before it asks Cinder, also when
Cinder lost the attachment. A `SHELVED_OFFLOADED` server releases a volume in
any status, as [Nova only deletes the
attachment](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5408-L5436).
See the
[Nova duplicate attachment check]. Server and volume IDs are scoped to the
authenticated project, except for administrators.

Nova calls Cinder with the caller's token, and Cinder shows an administrator
every project's volumes and snapshots. An administrator can therefore attach
another project's volume, or their own, to any server, and boot from another
project's volume or snapshot, including one named in an image's block device
mappings. An attached volume keeps its owner. A volume built from a snapshot
belongs to the project that creates the server, and `createImage` snapshots of
a volume-backed server belong to the caller's project. Deleting the server as
an administrator also deletes another project's volume marked
`delete_on_termination`. A member sees such a volume among their server's
attachments but cannot detach it: the request returns `404` `Volume {volume_id}
could not be found.`, attached or not. See [Cinder
volume access] and [Cinder snapshot create].

### Attach a multiattach volume

A [multiattach volume](volume-attachments.md#multiattach-volumes) can be
attached to several servers, once each; attaching it to the same server
again returns `400` `Invalid volume: volume {volume_id} already attached`.
From microversion 2.60 the volume may be attached, or named in a new
server's block device mappings, while `available` or `in-use`. Below 2.60
both return `400` `Multiattach volumes are only supported starting with
compute API version 2.60.`, and a `SHELVED_OFFLOADED` server returns `400`
`Attaching multiattach volumes is not supported for shelved-offloaded
instances.` See the [Nova attachment checks](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5260-L5394).

Detaching or deleting one server leaves the other attachments, and the
volume stays `in-use`. A volume marked `delete_on_termination` is kept while
another server still has it. A swap of a volume with more than one
read/write attachment returns `400` `Swapping multi-attach volumes with more
than one read/write attachment is not supported.` See the [Nova swap
checks](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5438-L5540).

The fixture completes attachment immediately in either supported state and
shows the corresponding `in-use` state in Cinder. A stopped server stays
`SHUTOFF` after attachment. `volumeattach.Delete` returns `202` and removes
the attachment immediately, making the volume `available` again. Existing
attachments remain readable and detachable while the server reports `ERROR`.
Detaching from a `SUSPENDED`, `RESCUE`, or locked server returns `409`.
Attachment operations leave server detail faults pending. Reset clears the
attachments. See the [Nova volume attachment reference].

Server detail and detailed-list responses both include
`os-extended-volumes:volumes_attached`. At Nova v2.1 each item contains only
`id`, the Cinder volume ID. A server without attachments returns an empty
array. Gophercloud reads the field as `Server.AttachedVolumes`. See the
[Nova attachment representation].

## Boot and delete a server

See [Boot and delete servers in the Compute sandbox](compute-servers.md).

## Snapshot a server

See [Snapshot servers in the Compute sandbox](compute-snapshots.md).

## Rebuild a server

See [Rebuild a server](compute-servers.md#rebuild-a-server).

## Change a server's security groups

See [Change a server's security groups](compute-servers.md#change-a-servers-security-groups).

## Attach and detach interfaces

See [Attach and detach interfaces](compute-servers.md#attach-and-detach-interfaces).

## Resize a server

See [Resize servers in the Compute sandbox](compute-resize.md).

## Shelve a server

See [Shelve servers in the Compute sandbox](compute-shelve.md).

## Rescue a server

See [Rescue servers in the Compute sandbox](compute-rescue.md).

## Report external events

See [Server external events in the Compute sandbox](compute-external-events.md).

## Manage compute services

See [Compute services in the Compute sandbox](compute-services.md).

## Manage flavors

See [Flavor management in the Compute sandbox](compute-flavors.md).

## Manage key pairs

See [Key pairs in the Compute sandbox](compute-keypairs.md).

## Tag servers

From microversion 2.26, `/servers/{id}/tags` lists, replaces, adds,
checks, and removes server tags, and server lists filter by them. See
[Server tags](compute-microversion-changes.md#server-tags).

## Manage server groups

See [Server groups in the Compute sandbox](compute-server-groups.md).

## Attach shares

See [Server shares](compute-server-shares.md).

## Manage host aggregates

See [Host aggregates in the Compute sandbox](compute-aggregates.md).

## Read limits and usage

See [Limits in the Compute sandbox](compute-limits.md).

## Read server usage

See [Server usage in the Compute sandbox](compute-usage.md).

## List availability zones

See [Availability zones in the Compute sandbox](compute-availability-zones.md).

## Read hypervisors

See [Hypervisors in the Compute sandbox](compute-hypervisors.md).

## Read migrations

See [Migrations in the Compute sandbox](compute-migrations.md).

## Find a server action by request ID

See [Server action history in the Compute sandbox](compute-actions.md).

## Read console output

See [Console output in the Compute sandbox](compute-console.md).

## Use the Networking proxies

See [Networking proxies in the Compute sandbox](compute-network-proxies.md).

## Manage hosts

See [Hosts in the Compute sandbox](compute-hosts.md).

## Read extensions and version documents

See [Compute discovery](compute-discovery.md).

## Use the security group proxy

See [Compute security group proxy](compute-security-group-proxy.md).

## Use the volume proxies

See [Compute volume proxies](compute-volume-proxy.md).

## Use the image proxy

See [Compute image proxy](compute-image-proxy.md).

## Call a removed resource

See [Removed Compute resources](compute-removed.md).

## Read the instance usage audit log

See [Instance usage audit log in the Compute sandbox](compute-usage-audit.md).

## Inject and clear an instance fault

See [Inject and clear an instance fault](compute-faults.md#inject-and-clear-an-instance-fault).

## Make a detail read stale

See [Make a detail read stale](compute-faults.md#make-a-detail-read-stale).

## Fail the next detail read

See [Fail the next detail read](compute-faults.md#fail-the-next-detail-read).

## Verification

Run `go test ./...` to check catalog discovery and fixture operations
through Gophercloud. The version tests read both version documents over
HTTP and through Gophercloud discovery, and check negotiation, the `406`
and `400` faults, and the version headers on every Compute route. The attachment tests verify the same volume in
Nova and Cinder and check the HTTP response fields.
The stopped-server attachment scenario checks that Cinder reports
`in-use` while the Nova server stays `SHUTOFF`.
The power cycle tests exercise stop and start through Gophercloud and
check the stopped server state, unchanged attachments, and wrong-state
conflicts. The [Nova stop reference] and [Nova start reference] describe
the request bodies and response status codes.
The reboot tests use the SDK to check state conflicts and hard reboot
recovery and HTTP to check accepted requests and empty responses.
The pause tests use the SDK to check the paused state through detail and
the `PAUSED` filter, conflicts with other power actions, attachment while
paused, and hard reboot recovery. Raw HTTP checks the action schema,
`202` empty responses, `409` conflicts, and the extended state fields
against the pinned Nova source.
The suspend tests use the SDK to check the suspended state through detail
and the `SUSPENDED` filter, conflicts with power and detach actions, and
hard reboot recovery. Raw HTTP also checks the attachment conflict and the
`404` for detaching a volume that is not attached.
The lock tests use the SDK to check conflicts for power, metadata, and
detach requests, rename while locked, the missing `locked` field, unlock,
and reset. Raw HTTP checks the action schema, `202` empty responses, `409`
faults for guarded actions, and `404` ordering against the pinned Nova
source.
The rename tests compare the Nova v2.1 update response with SDK detail and
list reads and check that a pending detail outage still fires.
The name filter test uses Gophercloud to find the renamed fixture and
checks the intersection with the status filter.
The flavor test follows the SDK server's flavor ID and checks the v2.1
swap and link fields over HTTP. The flavor list tests check both fixture
flavors against each minimum through the SDK and HTTP. Basic list checks
assert the exact summary fields and links over HTTP, then use Gophercloud's
service client to select a flavor, read it, and create a server. Unscoped
checks cover public flavor lists and the project boundary for detail and
server writes.
These checks run against SandStack; no reference OpenStack deployment was
observed for this discovery flow.
Extra-spec tests use Gophercloud to read both fixtures, check missing-key
errors, and create a server after discovering an empty extra-spec map.
Raw HTTP checks cover exact wrappers, scope and error ordering, path
decoding, and ignored query parameters.
Encoded-path regressions compare server and flavor details and canonical
links through Gophercloud and raw HTTP. They also cover project validation,
double-encoded IDs, authentication, and consumption of a pending server
detail failure through an equivalent encoded ID.
Attachment path regressions exercise the full SDK lifecycle and the four
HTTP operations with encoded server and volume IDs, check Cinder state
and the distinct attachment ID, and preserve request-body validation and
detail-failure independence. These checks follow Nova
`1163791aba29c321054c0e08f053d2e0fb6d763b`, verified as the latest upstream
commit when added, and the URI rules linked above.

Rename/delete path regressions use SDK and HTTP requests with encoded IDs,
check empty updates and literal names, and verify locked rename, rejected
locked deletion, volume release, and pending detail failures. This scenario
follows Nova `d215fcbb9b1b4912938db7f1fac96b21c3876f66`, verified as the
latest upstream commit when added. Tests run against SandStack; no reference
OpenStack deployment was observed for this flow.

Power-action path regressions exercise all nine actions through
Gophercloud and both URL layouts over HTTP. They check canonical server
state, attachments, lock and state conflicts, double encoding, and
pending detail failures. These checks follow Nova
`d215fcbb9b1b4912938db7f1fac96b21c3876f66`, verified as the latest upstream
commit when added. They run against SandStack without a reference
OpenStack deployment.

The project tests boot a server with an additional fixture through
Gophercloud, check its port, attachment, and snapshot ownership, and check
that the primary project gets `404` for it through the SDK and over HTTP.
The raw HTTP checks follow the [Compute list reference] and
[Compute detail reference] for the OpenStack response shapes.

[Compute list reference]: https://docs.openstack.org/api-ref/compute/#list-servers-detailed
[Nova server summary schema]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/schemas/servers.py#L768-L788
[Gophercloud basic list]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/testing/requests_test.go#L45-L60
[Gophercloud list options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L42-L55
[Compute detail reference]: https://docs.openstack.org/api-ref/compute/#show-server-details
[Nova flavor reference]: https://docs.openstack.org/api-ref/compute/#show-flavor-details
[Nova flavor response]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/views/flavors.py#L43-L75
[Nova flavor samples]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/doc/api_samples/flavors/flavors-detail-resp.json#L1-L46
[DevStack flavors]: https://github.com/openstack/devstack/blob/42fbe37595cf9f2a2f8d16b4ec02cd44e54c1f61/lib/nova
[Nova flavor list sort]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/compute/flavors.py#L215-L216
[Nova instance lookup]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/common.py#L463-L471
[Nova instance query]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/db/main/api.py#L1405-L1442
[Nova available networks]: https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/network/neutron.py#L424-L461
[Gophercloud flavor lookup]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/flavors/requests.go#L191-L197
[Nova detailed flavor list]: https://docs.openstack.org/api-ref/compute/#list-flavors-with-details
[Gophercloud flavor list options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/flavors/requests.go#L43-L94
[Nova basic flavor view]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/views/flavors.py#L24-L41
[Nova flavor read controller]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/flavors.py#L140-L254
[Nova user authentication]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/auth.py#L96-L101
[Nova flavor database context]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/objects/flavor.py#L315-L326
[Nova project context requirement]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/context.py#L342-L358
[Nova extra-spec reads]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/flavors_extraspecs.py#L57-L127
[Nova extra-spec policy]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/policies/flavor_extra_specs.py#L74-L104
[Nova extra-spec query schema]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/schemas/flavors_extraspecs.py#L42-L58
[URI unreserved characters]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Nova URL project check]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/wsgi.py#L564-L572
[Nova stop reference]: https://docs.openstack.org/api-ref/compute/#stop-server-os-stop-action
[Nova start reference]: https://docs.openstack.org/api-ref/compute/#start-server-os-start-action
[Nova update reference]: https://docs.openstack.org/api-ref/compute/#update-server
[Nova update schema]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/schemas/servers.py#L368-L383
[Nova name validation]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/validation/parameter_types.py#L79-L174
[Gophercloud update options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L639-L681
[Nova update response]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L978-L1076
[Nova reboot reference]: https://docs.openstack.org/api-ref/compute/#reboot-server-reboot-action
[Nova reboot schema]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/schemas/servers.py#L526-L565
[Nova reboot state checks]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L3655-L3693
[Nova stale attachments]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4369-L4426
[Gophercloud reboot options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L699-L750
[Nova pause reference]: https://docs.openstack.org/api-ref/compute/#pause-server-pause-action
[Nova pause schema]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/schemas/pause_server.py#L14-L33
[Nova pause state checks]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L4851-L4867
[Nova status mapping]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/common.py#L83-L89
[Nova power states]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/objects/fields.py#L1112-L1131
[Gophercloud pause operations]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L1235-L1247
[Nova suspend reference]: https://docs.openstack.org/api-ref/compute/#suspend-server-suspend-action
[Nova resume reference]: https://docs.openstack.org/api-ref/compute/#resume-suspended-server-resume-action
[Nova suspend schema]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/schemas/suspend_server.py#L14-L33
[Nova suspend state checks]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L4885-L4906
[Nova suspend completion]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/manager.py#L7138-L7162
[libvirt suspend]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/virt/libvirt/driver.py#L4505-L4517
[libvirt power states]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/virt/libvirt/guest.py#L67-L83
[Nova detach state checks]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L5328-L5333
[Nova detach request order]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/volume_attachments.py#L394-L440
[Gophercloud suspend operations]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L1393-L1405
[Gophercloud server actions]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L1379-L1391
[Nova lock reference]: https://docs.openstack.org/api-ref/compute/#lock-server-lock-action
[Nova unlock reference]: https://docs.openstack.org/api-ref/compute/#unlock-server-unlock-action
[Nova action dispatch]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L347-L368
[Nova server action schemas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L507-L633
[Nova console output schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/console_output.py
[Nova security group action schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/security_groups.py
[Nova rescue schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/rescue.py#L17-L30
[Nova lock schema]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/schemas/lock_server.py#L13-L49
[Nova lock operations]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L5046-L5098
[Nova lock check]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/compute/api.py#L247-L253
[Nova metadata delete order]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/api/openstack/compute/server_metadata.py#L147-L169
[Nova lock policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/lock_server.py#L57-L67
[Nova lock representation]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L410-L452
[Gophercloud lock operations]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L1174-L1186
[Nova volume attachment reference]: https://docs.openstack.org/api-ref/compute/#attach-a-volume-to-an-instance
[Nova attachment identifier handling]: https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/volume_attachments.py#L146-L216
[Nova attachment state checks]: https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L5225-L5230
[Cinder volume access]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L598-L619
[Cinder snapshot create]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L983-L1070
[Nova attachment representation]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/views/servers.py#L767-L785
[Nova power action handlers]: https://github.com/openstack/nova/blob/d215fcbb9b1b4912938db7f1fac96b21c3876f66/nova/api/openstack/compute/servers.py#L1536-L1575
[Nova duplicate attachment check]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5129-L5175
[Nova version negotiation]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L149-L174
[Nova negotiation faults]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L492-L503
[Nova fault headers]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/wsgi.py#L901-L935
[Nova version limits]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/api_version_request.py#L299-L321
[microversion-parse header parsing]: https://github.com/openstack/microversion-parse/blob/1.0.1/microversion_parse/__init__.py#L50-L113
[Nova version routes]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/etc/nova/api-paste.ini#L18-L37
[Nova versions controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/versions.py#L33-L129
[Nova version view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/versions.py#L50-L95
[Gophercloud compute version URLs]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/apiversions/urls.go#L10-L20
[Gophercloud version discovery]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/utils/discovery.go#L164-L283
[Nova attachment writes]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L156-L201
[Nova attachment list]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L106-L144
[Nova list slicing]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L215-L231
[Nova state reset]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/admin_actions.py#L77-L101
[Nova error state]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L768-L778
