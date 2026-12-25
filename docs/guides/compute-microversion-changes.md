# Compute changes by microversion

[Compute sandbox](compute.md)

These behaviors apply when a request selects their
[microversion](compute.md#microversions). Set
`ServiceClient.Microversion` in Gophercloud v2.15.0, or send
`OpenStack-API-Version: compute X.Y` or `X-OpenStack-Nova-API-Version: X.Y`
in a raw request. Lower microversions keep the 2.1 behavior described in
the [Compute guide](compute.md). Each change follows the [Nova
microversion history] and applies to the routes SandStack implements.

| Microversion | Change | Section |
| --- | --- | --- |
| 2.2 | Key pair `type`, `201` create, `204` delete | [Key pair types](#key-pair-types) |
| 2.3 | More admin-only server attributes, `delete_on_termination` | [Extended server attributes](#extended-server-attributes) |
| 2.5 | `ip6` server list filter | [IPv6 list filter](#ipv6-list-filter) |
| 2.7 | Flavor access refused on public flavors | [Flavor management](compute-flavors.md#grant-access-to-a-private-flavor) |
| 2.9 | `locked` in server views | [Lock state](#lock-state) |
| 2.10 | Key pairs of other users for administrators | [Key pairs of other users](#key-pairs-of-other-users) |
| 2.13 | Server group `project_id` and `user_id` | [Server group fields and policies](#server-group-fields-and-policies) |
| 2.15 | `soft-affinity` and `soft-anti-affinity` | [Server group fields and policies](#server-group-fields-and-policies) |
| 2.16 | `host_status` for administrators | [Host status](#host-status) |
| 2.17 | `trigger_crash_dump` server action | [Trigger a crash dump](#trigger-a-crash-dump) |
| 2.11 | `forced_down` in the service list | [Compute services](compute-services.md#microversions) |
| 2.19 | Server `description` | [Server description](#server-description) |
| 2.20 | Volume attach on `SHELVED_OFFLOADED` servers | [Attach a volume to a shelved server](#attach-a-volume-to-a-shelved-server) |
| 2.21 | Instance actions of deleted servers | [Actions of deleted servers](#actions-of-deleted-servers) |
| 2.23 | `migration_type` in migration lists, server migration list and show | [Migrations](compute-migrations.md#list-migrations) |
| 2.26 | Server tags API, `tags` in server views, tag list filters | [Server tags](#server-tags) |
| 2.28 | Hypervisor `cpu_info` as an object | [Hypervisors](#hypervisors) |
| 2.32 | Device `tag` on create networks and block devices | [Device tags and network allocation](#device-tags-and-network-allocation) |
| 2.33 | Block device `tag` refused again, hypervisor paging | [Device tags and network allocation](#device-tags-and-network-allocation), [Hypervisors](#hypervisors) |
| 2.35 | Key pair `limit` and `marker` | [Key pair paging](#key-pair-paging) |
| 2.36 | Network limits and quota set keys removed | [Limits and image metadata](#limits-and-image-metadata) |
| 2.37 | `networks` required, `auto` and `none`, network `tag` refused | [Device tags and network allocation](#device-tags-and-network-allocation) |
| 2.38 | `400` for an unknown `status` filter | [Status filter](#status-filter) |
| 2.39 | `maxImageMeta` removed, no snapshot metadata quota | [Limits and image metadata](#limits-and-image-metadata) |
| 2.42 | Device `tag` on create networks and block devices restored | [Device tags and network allocation](#device-tags-and-network-allocation) |
| 2.45 | `createImage` returns `image_id` in the body | [CreateImage response](#createimage-response) |
| 2.47 | Embedded flavor in server views | [Embedded flavor](#embedded-flavor) |
| 2.49 | Device `tag` on volume and interface attachment | [Tagged attachments](#tagged-attachments) |
| 2.50 | Quota class `server_groups` keys added, network keys removed | [Quota class keys](#quota-class-keys) |
| 2.52 | `tags` on server create | [Tags on create](#tags-on-create) |
| 2.53 | Hypervisor UUIDs, pattern and `with_servers` parameters; service UUIDs as `id` | [Hypervisors](#hypervisors), [Compute services](compute-services.md#microversions) |
| 2.54 | `key_name` on rebuild | [Rebuild key pair and user data](#rebuild-key-pair-and-user-data) |
| 2.55 | Flavor `description` | [Flavor management](compute-flavors.md#microversions) |
| 2.57 | `personality` removed, `user_data` on rebuild, personality limits and quotas removed | [Personality removal](#personality-removal) |
| 2.58 | Instance action paging, `changes-since`, and `updated_at` | [Action paging and `updated_at`](#action-paging-and-updated_at) |
| 2.59 | Migration `uuid`, paging, and `changes-since` | [Migrations](compute-migrations.md#list-migrations) |
| 2.61 | `extra_specs` in flavor views | [Flavor extra specs](#flavor-extra-specs) |
| 2.63 | `trusted_image_certificates` on create, rebuild, and server views | [Trusted image certificates](#trusted-image-certificates) |
| 2.64 | Server group `policy` and `rules`, `policies` and `metadata` removed | [Server group policy and rules](#server-group-policy-and-rules) |
| 2.66 | `changes-before` server list, instance action, and migration filter | [Changes-before filter](#changes-before-filter), [Migrations](compute-migrations.md#list-migrations) |
| 2.67 | Block device `volume_type` on create | [Block device volume type](#block-device-volume-type) |
| 2.70 | Device `tag` in volume and interface attachment views | [Device tags in attachment views](#device-tags-in-attachment-views) |
| 2.71 | `server_groups` in show, update, and rebuild | [Server groups of a server](#server-groups-of-a-server) |
| 2.73 | `locked_reason`, `locked` list filter and sort key | [Lock reason](#lock-reason) |
| 2.74 | `host` and `hypervisor_hostname` on create | [Requested destination](#requested-destination) |
| 2.75 | `400` for unknown query parameters, full update and rebuild views, numeric `swap`, hypervisor `servers` | [API cleanups](#api-cleanups), [Hypervisors](#hypervisors) |
| 2.77 | `availability_zone` on unshelve | [Unshelve to an availability zone](#unshelve-to-an-availability-zone) |
| 2.78 | `GET /servers/{id}/topology` | [Server topology](#server-topology) |
| 2.79 | `delete_on_termination` on volume attach and in attachment views | [Delete attached volumes with the server](#delete-attached-volumes-with-the-server) |
| 2.80 | Migration `user_id` and `project_id` fields and filters | [Migrations](compute-migrations.md#list-migrations) |
| 2.83 | Instance attribute list filters for project users | [Instance attribute filters](#instance-attribute-filters) |
| 2.85 | `delete_on_termination` on attachment update | [Update a volume attachment](#update-a-volume-attachment) |
| 2.86 | Flavor extra spec validation on create and update | [Extra spec validation](compute-flavors.md#extra-spec-validation) |
| 2.87 | Rescue of volume-backed servers | [Rescue a volume-backed server](compute-rescue.md#rescue-a-volume-backed-server) |
| 2.88 | Hypervisor usage fields, statistics, and uptime route removed; `uptime` in detail | [Hypervisors](compute-hypervisors.md#list-and-show-hypervisors) |
| 2.89 | `attachment_id` and `bdm_uuid` in attachment views, `id` removed | [Attachment identifiers](#attachment-identifiers) |
| 2.90 | `hostname` on create, update, and rebuild; hostname visible to all | [Hostname](#hostname) |
| 2.91 | `host` on unshelve and availability zone unpinning | [Unshelve to an availability zone](#unshelve-to-an-availability-zone) |
| 2.92 | Key pair import only, `@` and `.` in names | [Key pair types](#key-pair-types) |
| 2.93 | Rebuild of a volume-backed server with a new image | [Rebuild a volume-backed server](#rebuild-a-volume-backed-server) |
| 2.94 | A fully qualified domain name as `hostname` | [Hostname](#hostname) |
| 2.95 | An evacuated server is stopped on the destination | [Move a server](compute-migrations.md#move-a-server) |
| 2.96 | `pinned_availability_zone` in show, list, update, and rebuild views | [Pinned availability zone](#pinned-availability-zone) |
| 2.97 | Share attachments under `/servers/{server_id}/shares` | [Server shares](compute-server-shares.md) |
| 2.98 | Image `properties` in show, list, update, and rebuild views | [Image properties](#image-properties) |
| 2.99 | `spice-direct` console type, no query parameters on console token reads | [Open a remote console](compute-console.md#open-a-remote-console), [Show a console token](compute-console.md#show-a-console-token) |
| 2.100 | `scheduler_hints` in show, list, update, and rebuild views | [Scheduler hints](#scheduler-hints) |
| 2.101 | Volume attach returns `202` without a body | [Accepted volume attachments](#accepted-volume-attachments) |
| 2.102 | Flavor `name` filter, no `rxtx_factor` or `OS-FLV-DISABLED:disabled` in flavors, unknown query parameters refused | [Flavor fields and name filter](#flavor-fields-and-name-filter), [Unknown query parameters](#unknown-query-parameters) |
| 2.103 | `/os-volumes_boot` returns `404` | [Volume boot path](compute-volume-proxy.md#volume-boot-path) |
| 2.104 | `pinned_availability_zone` in `PUT /servers/{id}` | [Pin a server to its zone](#pin-a-server-to-its-zone) |

Microversions 2.4 and 2.12 change `os-fixed-ips` and
`os-virtual-interfaces`, which are [removed APIs](compute-removed.md), and
2.14 changes [`evacuate`](compute-migrations.md#move-a-server).
2.6 and 2.8 add and extend
[remote consoles](compute-console.md#open-a-remote-console). 2.18 makes the project ID in the URL optional;
SandStack serves both URL forms at every microversion. 2.27 adds the
`OpenStack-API-Version` header, which SandStack accepts at every
microversion.

Other changes up to 2.84 are described with their resources:
[migrations and evacuation](compute-migrations.md#move-a-server) (2.22, 2.24,
2.25, 2.29, 2.30, 2.34, 2.56, 2.65, 2.68),
[tenant usage](compute-usage.md) (2.40),
[aggregates](compute-aggregates.md) (2.41, 2.81),
[hosts](compute-hosts.md) (2.43),
[server diagnostics](compute.md#passwords-and-diagnostics) (2.48), and
[action events](compute-actions.md#action-events) (2.51, 2.62, 2.84). 2.69
returns partial server views from unavailable cells, and SandStack has a
single cell that is always available. 2.72 allows creating servers with
Neutron ports that carry a resource request, such as a QoS minimum
bandwidth rule, and SandStack computes no port resource requests. 2.51 adds the
`volume-extended` external event and 2.76 the `power-update` event; see
[Server external events](compute-external-events.md). 2.60 allows attaching a
[`multiattach` volume](compute.md#attach-a-multiattach-volume) to more than
one server. 2.82 adds the `accelerator-request-bound`
external event, which Cyborg sends; SandStack answers it as Nova's API
does but models no accelerator requests. 2.55 adds no flavor `description` to the
server views, so the [embedded flavor](#embedded-flavor) is unchanged. The
[image proxy](compute-image-proxy.md) returns `404` from 2.36 and its metadata
routes from 2.39,
as do the [security group proxy](compute-security-group-proxy.md) and the
[volume and snapshot proxies](compute-volume-proxy.md) from 2.36. The
[fixed IP actions](compute-network-proxies.md#fixed-ip-actions) return `404`
from 2.44, and `os-virtual-interfaces` returns `410` at every microversion.
The [Networking proxies](compute-network-proxies.md) for networks and floating
IPs are served below their limits. 2.46 only signals
that responses carry `X-OpenStack-Request-ID` next to
`X-Compute-Request-ID`, which SandStack sends at every microversion.

## Key pair types

From 2.2, `POST /os-keypairs` accepts `type` with `ssh` or `x509` and
returns `201`. Create, list, and show responses carry `type`, and
`DELETE /os-keypairs/{name}` returns `204`. Below 2.2, a `type` field
returns `400`, create returns `200`, delete returns `202`, and the
responses omit `type`. An omitted `type` selects `ssh`. See the [Nova key
pair controller], [Nova key pair schemas], and [Nova key pair views].

An `x509` key pair needs a PEM certificate in `public_key`. Its
`fingerprint` is the SHA-1 digest of the certificate in colon-separated
lowercase hex pairs. A value without a readable certificate returns `400`
`Keypair data is invalid: failed to generate X509 fingerprint. Error
message:` and the text of the `cryptography` library Nova runs with.
SandStack sends that library's text for input without a PEM block and for
PEM blocks of another kind. For a block it cannot decode, the text stops at
`for more details.`, and for one that is not a certificate it is
`error parsing asn1 value`. See [Nova x509 fingerprint].

Without `public_key`, SandStack generates a self-signed client certificate for
passwordless WinRM, as Nova does: a 2048-bit RSA key, the user ID as common
name, `{user_id}@localhost` as user principal name, and 3650 days of validity.
`public_key` holds the PEM certificate and `private_key`, only in the create
response, a base64 PKCS #12 bundle of both with an empty password. To read it,
run `base64 -d | openssl pkcs12 -nodes -passin pass:`. See [Nova x509
generation].

In Gophercloud, set `keypairs.CreateOpts.Type`. `keypairs.KeyPair.Type`
holds the returned type.

From 2.92, `public_key` is required, so SandStack and Nova only import key
pairs; a create without it returns `400`. Names may also contain `@` and `.`.
See the [Nova key pair 2.92 schema] and [Nova key pair 2.92 name].

## Extended server attributes

From 2.3, `GET /servers/{id}` and `GET /servers/detail` add these fields
for a token that passes `os_compute_api:os-extended-server-attributes`,
next to the fields that token gets in every microversion:
`OS-EXT-SRV-ATTR:host` and `OS-EXT-SRV-ATTR:hypervisor_hostname`
(`sandstack`, or `null` while the server has no host) and
`OS-EXT-SRV-ATTR:instance_name` (`instance-` and an eight-digit hexadecimal
sequence number, `instance-00000001` for the fixture server):

| Field | Value |
| --- | --- |
| `OS-EXT-SRV-ATTR:hostname` | The name sanitized as Nova does at creation: Latin-1 only, at most 63 characters, spaces, `_`, and `.` become `-`, other non-word characters removed, lowercase, and `.` and `-` trimmed. An empty result becomes `Server-{id}`. A server created through the API keeps it when renamed. |
| `OS-EXT-SRV-ATTR:reservation_id` | `r-` and eight characters from `0-9` and `a-z`, stable per server |
| `OS-EXT-SRV-ATTR:launch_index` | `0` |
| `OS-EXT-SRV-ATTR:kernel_id`, `OS-EXT-SRV-ATTR:ramdisk_id` | The `kernel_id` and `ramdisk_id` properties of the image the server was created or last rebuilt from, or `""` without them |
| `OS-EXT-SRV-ATTR:root_device_name` | `/dev/vda` once the server has launched, otherwise `null` |
| `OS-EXT-SRV-ATTR:user_data` | The `user_data` sent at creation, or `null` |

Rename and rebuild responses do not add them. From 2.3, every
`os-extended-volumes:volumes_attached` item also carries
`delete_on_termination`: the boot volume's flag for the root volume and
the flag given on attach for volumes attached later, `false` unless set
from 2.79. See the [Nova server view] and [Nova
attached volumes view].

## IPv6 list filter

From 2.5, `GET /servers` and `GET /servers/detail` accept `ip6`. Nova
sends it to Neutron as an address substring when the
`ip-substring-filtering` extension is present, so it behaves like the
[IP filter](compute-ip-filter.md), and a server matching either `ip` or
`ip6` is selected. Below 2.5, `ip6` is ignored for tokens without all
filters. See the [Nova search
options] and [Nova IP filter through Neutron].

## Lock state

From 2.9, show, detailed list, rename, and rebuild responses carry
`locked`, which is `true` while anyone holds the lock. Gophercloud
fills `servers.Server.Locked`. See [Lock and unlock a
server](compute.md#lock-and-unlock-a-server) and the [Nova server view].

## Key pairs of other users

From 2.10, `POST /os-keypairs` accepts `user_id`, and list, show, and
delete read the first `user_id` query value. The key pair rules then
target that user, so only a token that passes `context_is_admin` can act
for another user; a project member receives the policy `403`. An empty
`user_id` selects the caller. Nova does not check that the user exists.
Below 2.10, a `user_id` field returns `400` and the query is ignored. See
the [Nova key pair controller] and [Key pairs](compute-keypairs.md).

## Server group fields and policies

From 2.13, server group create, list, and show responses carry
`project_id` and `user_id`. From 2.15, `policies` also accepts
`soft-affinity` and `soft-anti-affinity`. SandStack has one compute host,
so neither soft policy refuses a server; members of a `soft-anti-affinity`
group share the host. The `400` for an unknown policy lists the four
allowed values. See the [Nova server group view] and [Nova server group
schema].

## Host status

From 2.16, show and detailed list add `host_status` for a token that
passes `os_compute_api:servers:show:host_status`, which defaults to
`context_is_admin`. The value is `""` while the server has no host, `DOWN`
while the compute service is forced down, `MAINTENANCE` while it is
disabled, and `UP` otherwise. SandStack never reports `UNKNOWN`, so the
`os_compute_api:servers:show:host_status:unknown-only` rule adds nothing.
See the [Nova server view] and [Nova host status].

## Trigger a crash dump

From 2.17, `POST /servers/{id}/action` accepts
`{"trigger_crash_dump":null}` under
`os_compute_api:servers:trigger_crash_dump`. It returns `202` with an
empty body and records a `trigger_crash_dump` instance action; the server
state does not change. A locked server returns `409` `Instance {id} is
locked`, a server without a host returns `409` `Instance {id} is not
ready`, and a server outside `ACTIVE`, `PAUSED`, `RESCUE`,
`VERIFY_RESIZE`, and `ERROR` returns `409` with the `vm_state` message.
Another value than `null` returns `400`, and below 2.17 the action returns
`404`. The host cannot inject the interrupt into a guest that is [shut
down](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L4486-L4503),
which an `ERROR` server may be. The accepted action's event then fails and the
server's fault becomes `Instance {id} is not running.`. See the [Nova crash dump
action], [Nova crash dump checks], and [Nova crash dump states].

## Server description

From 2.19, server create, rename, and rebuild accept `description`: a
string of at most 255 printable characters, including spaces, or `null`.
Show, detailed list, rename, and rebuild responses carry it. A server
created below 2.19 takes its name as description, and the fixture server
has `null`. Below 2.19, `description` in a request returns `400`. See
[Nova server create], [Nova server update], [Nova server rebuild], and the
[Nova description schema].

Gophercloud v2.15.0 has no description field. Wrap `servers.CreateOpts` in
a `servers.CreateOptsBuilder` whose `ToServerCreateMap` adds
`description` to the `server` object, and read it with
`servers.GetResult.ExtractInto` into a struct with a `description` field.

## Attach a volume to a shelved server

From 2.20, `POST /servers/{id}/os-volume_attachments` also accepts a
`SHELVED_OFFLOADED` server and returns `200` with the attachment.
The server has no host to name the device, so the requested `device` is
ignored. This response reports `null`, and reads leave `device` out until
unshelve assigns the next free name. See the [Nova attachment view].
Below 2.20 both attachment and detachment of a `SHELVED_OFFLOADED` server
return `409` `Cannot '{action}' instance {server_id} while it is in vm_state
shelved_offloaded`, even when the server is locked or the volume does not
exist. See the [Nova attachment version check], [Nova attachment
create], and [Nova attach on a shelved server].

## Actions of deleted servers

From 2.21, `GET /servers/{id}/os-instance-actions` and
`/os-instance-actions/{request_id}` also read a deleted server of the
caller's project, or of any project for an administrator. The policy
target is the deleted server's project. Below 2.21 a deleted server
returns `404` `Instance {id} could not be found.` Deleting a server
records a `delete` action when the server has a host or is
`SHELVED_OFFLOADED` or `ERROR`; a server still building has none. See the
[Nova instance action lookup] and [Nova delete action].

## Server tags

From 2.26, these routes manage simple string tags of a server. Below
2.26 each returns `404` `The resource could not be found.`

| Route | Result |
| --- | --- |
| `GET /servers/{id}/tags` | `200` `{"tags":[...]}` |
| `PUT /servers/{id}/tags` with `{"tags":[...]}` | `200` with the stored tags; replaces all tags |
| `DELETE /servers/{id}/tags` | `204` |
| `GET /servers/{id}/tags/{tag}` | `204`, or `404` `Server {id} has no tag '{tag}'` |
| `PUT /servers/{id}/tags/{tag}` | `201` with a `Location` of the tag, or `204` if present |
| `DELETE /servers/{id}/tags/{tag}` | `204`, or `404` `Instance {id} has no tag '{tag}'` |

A tag is a nonempty string of at most 60 characters without `/` or `,`.
A server keeps at most 50 distinct tags. SandStack stores them in
ascending order and drops duplicates of a replacement. The replacement
body accepts only `tags`, an array of at most 50 tags, and a single tag
`PUT` accepts no body or `null`; other bodies return `400` with the schema
message. An invalid tag in the URL returns `400` `Tag '{tag}' is invalid.
It must be a non empty string without characters '/' and ','.
Validation error message: ...`, and adding a tag to a server with 50
tags returns `400` `The number of tags exceeded the per-server limit 50`,
also for a tag it already has.

The rules are `os_compute_api:os-server-tags:index`, `:show`,
`:update_all`, `:update`, `:delete_all`, and `:delete`. Nova checks them
against the project mapped to the server ID, so a non-admin token gets
the policy `403` for another project's server. An unknown ID returns `404`
`Instance {id} has no mapping to a cell.`, and a deleted server returns
`404` `Instance {id} could not be found.` The changes, but not the reads,
need the server in `ACTIVE`, `PAUSED`, `SUSPENDED`, or `SHUTOFF`, and
otherwise return `409` `Cannot '{operation}' instance {id} while it is in
vm_state {state}` with `update tag`, `update tags`, `delete tag`, or
`delete tags`. See the [Nova server tag controller], [Nova server tag
schema], [Nova tag parameter], and [Nova tag storage].

From 2.26, show, detailed list, rename, and rebuild responses carry
`tags`, and `GET /servers` and `/servers/detail` accept `tags`,
`tags-any`, `not-tags`, and `not-tags-any`. Each takes comma-separated
tags and must be a valid regular expression. `tags` selects servers with
every tag, `tags-any` with at least one, `not-tags` without all of them,
and `not-tags-any` without any of them; filters combine. Below 2.26 the
filters are ignored. See the [Nova server view tags], [Nova tag
filters], and [Nova tag filter query].

In Gophercloud v2.15.0, the `tags` package sends `List`, `Check`,
`ReplaceAll`, `Add`, `Delete`, and `DeleteAll`. `servers.Server.Tags`
holds the view field, and `servers.ListOpts` sets `Tags`, `TagsAny`,
`NotTags`, and `NotTagsAny`.

## Device tags and network allocation

At 2.32 only, a `block_device_mapping_v2` item accepts `tag`; from 2.33
it returns `400` again. From 2.32 through 2.36, a `networks` item accepts
`tag`, and from 2.37 it returns `400`. From 2.42 both accept `tag` again.
A tag follows the server tag rules above. The server keeps the tag of
each network item on the port it binds or creates, and the boot volume
keeps the block device tag; from 2.70 the attachment views report them,
see [Device tags in attachment views](#device-tags-in-attachment-views).
Nova also exposes device tags through the metadata service and config
drive, which SandStack does not serve. See the [Nova create schemas].

From 2.37, `POST /servers` requires `networks`, and an omitted value
returns `400` `'networks' is a required property.` `networks` is either
a list of items or the string `auto` or `none`, and an item's `uuid`
must be UUID-like; another string, `null`, or a malformed `uuid` returns
`400` `Invalid input for field 'networks'.` `none` creates the server
without ports and skips `os_compute_api:servers:create:attach_network`.
`auto` checks that rule and uses the project's only available network,
as an omitted `networks` does below 2.37, and more than one returns
`409`. Without one, `auto` builds the project's
[auto-allocated topology](network-auto-allocated-topology.md#boot-with-automatic-networking),
and returns `400` `Unable to automatically allocate a network for project
{project_id}` when its defaults are missing. See [Nova
network requests], [Nova network policy], and [Nova network
auto-allocation].

In Gophercloud, set `servers.CreateOpts.Networks` to `"auto"`, `"none"`,
or a `[]servers.Network`.

## Key pair paging

From 2.35, `GET /os-keypairs` reads `limit` and `marker`. Key pairs are
sorted by name, and the page starts after the key pair named by
`marker`. A missing limit selects 1,000, and larger limits cap to 1,000.
When the page holds exactly `limit` key pairs, the response adds
`keypairs_links` with a `next` link that repeats `limit` and `user_id` with
the last name as `marker`; other parameters are dropped. A `limit` that is
not digits returns `400` with the schema message, and an unknown marker, including an empty one, returns
`400` `Marker {marker} could not be found.` Below 2.35 both are ignored.
See the [Nova key pair list], [Nova key pair query], and [Nova collection
links].

Gophercloud v2.15.0 reads one page and has no paging options; pass a
`keypairs.ListOptsBuilder` whose query sets `limit` and `marker`.

## Limits and image metadata

From 2.36, `GET /limits` omits `maxTotalFloatingIps`,
`maxSecurityGroups`, `maxSecurityGroupRules`, `totalFloatingIpsUsed`,
and `totalSecurityGroupsUsed`. From 2.36, quota set responses also omit
`fixed_ips`, `floating_ips`, `security_group_rules`, and
`security_groups`, and quota set `PUT` refuses them with `400`. Quota
class responses keep them until 2.50; see [Quota class keys](#quota-class-keys)
and [Compute quotas](compute-quotas.md#resources-and-defaults).
From 2.39 `GET /limits` also omits `maxImageMeta`, and the `createImage`
action no longer refuses more metadata items than the `metadata_items`
quota with `403`. Glance then
[refuses more than 128 properties](compute-snapshots.md#images-that-glance-refuses).
See the [Nova limits controller], [Nova limits view],
and [Nova snapshot quota].

## Status filter

From 2.38, a `status` filter that names no Nova server status returns
`400` `Invalid status value` from `GET /servers` and `/servers/detail`.
Below 2.38 it returns an empty list. See [Nova status filter].

## CreateImage response

From 2.45, the `createImage` action returns `202` with
`{"image_id": "..."}` and no `Location` header. Below 2.45 it returns
`202` with an empty body and `Location`, as described in [Compute
snapshots](compute-snapshots.md). Gophercloud's
`servers.CreateImageResult.ExtractImageID` reads either form. See the
[Nova createImage handler].

## Embedded flavor

From 2.47, `flavor` in show, detailed list, rename, and rebuild responses
is the server's copy of its flavor instead of an `id` and `links`:

| Field | Value |
| --- | --- |
| `vcpus`, `ram`, `disk`, `ephemeral`, `swap` | The flavor's values |
| `original_name` | The flavor's name |
| `extra_specs` | The flavor's extra specs, for a token that passes `os_compute_api:servers:show:flavor-extra-specs` |

The copy is taken when the server is created or resized and restored on
revert, so later flavor changes, extra spec changes, or deletion leave
it unchanged. `os_compute_api:servers:show:flavor-extra-specs` defaults
to `project_reader_or_admin`. In Gophercloud, `servers.Server.Flavor`
holds the map. See the [Nova embedded flavor view] and [Nova flavor extra
specs policy].

## Tagged attachments

From 2.49, `POST /servers/{id}/os-volume_attachments` and
`POST /servers/{id}/os-interface` accept a `tag` that follows the server
tag rules; below 2.49, or with an invalid value, the request returns
`400`. Below 2.70 the response does not echo the tag. A tagged volume
attachment to a `SHELVED_OFFLOADED` server returns `400` `Tagged volume
attachment is not supported for shelved-offloaded instances.` The server
keeps the tag until the volume or port is detached. In
Gophercloud, set `volumeattach.CreateOpts.Tag`. See the [Nova volume
attachment schema], [Nova tagged attach on a shelved server], and [Nova
interface attachment schema].

## Quota class keys

From 2.50, `GET` and `PUT /os-quota-class-sets/{class}` return
`server_groups` and `server_group_members` and omit `fixed_ips`,
`floating_ips`, `security_groups`, and `security_group_rules`; `PUT`
refuses those four keys with `400`. Below 2.50 the responses carry the
network keys and omit the server group keys. See [Compute
quotas](compute-quotas.md) and the [Nova quota class controller].

## Tags on create

From 2.52, `POST /servers` accepts `tags`, an array of at most 50 tags
that follow the [server tag](#server-tags) rules. The server stores them
in ascending order without duplicates, and the create response does not
echo them. Another value, including `null`, returns `400` `Invalid input
for field 'tags'.`, and below 2.52 `tags` is an additional property. In
Gophercloud, set `servers.CreateOpts.Tags`. See the [Nova create tag
schema], [Nova create tags], and [Nova tag storage].

## Rebuild key pair and user data

From 2.54, the `rebuild` action accepts `key_name`: the name of a key pair
of the token's user, which replaces the server's key pair, or `null`,
which removes it. The name is a string of 1 to 255 characters; another
value returns `400` with Nova's validation message, and an unknown
key pair returns `400` `Invalid key_name provided.` after the lock and
state checks and before the image lookup. An omitted `key_name` keeps the
key pair. The rebuild response carries `key_name` from 2.54, and show and
detailed list reflect the change at every microversion.

From 2.57, `rebuild` also accepts `user_data`: base64 text of at most
65,535 characters, or `null` to remove it. An omitted value keeps it, and
the rebuild response carries `user_data`. The new value appears in
`OS-EXT-SRV-ATTR:user_data`. Below 2.54 `key_name`, and below 2.57
`user_data`, is an additional property.

Gophercloud v2.15.0 `servers.RebuildOpts` has neither field. Wrap it in a
`servers.RebuildOptsBuilder` whose `ToServerRebuildMap` adds them to the
`rebuild` object; `servers.Server.KeyName` holds the result. See the [Nova
rebuild schemas], [Nova rebuild handler], and [Nova rebuild key pair].

## Personality removal

From 2.57, `personality` in server create and rebuild returns `400`
with Nova's validation message, which names `personality` as an unexpected
property. Below 2.57 both accept [personality
files](compute-servers.md#personality-files). From 2.57, `GET /limits`
omits `maxPersonality` and `maxPersonalitySize`, and quota set and quota
class responses omit `injected_files`, `injected_file_content_bytes`, and
`injected_file_path_bytes`; quota set and quota class `PUT` refuse those
keys with the additional property error. See [Compute
quotas](compute-quotas.md#resources-and-defaults), the [Nova create tag
schema], the [Nova rebuild schemas], [Nova limit filters], [Nova quota set
filters], and [Nova quota class filters].

## Action paging and `updated_at`

From 2.58, `GET /servers/{id}/os-instance-actions` reads these query
parameters, each at most once:

| Parameter | Effect |
| --- | --- |
| `limit` | Digits only. At most this many actions, capped to 1,000, which is also the default. `0` returns an empty list. |
| `marker` | Starts after the newest action with this request ID. |
| `changes-since` | ISO 8601 time. Keeps actions updated at or after it. |

Actions stay newest first. When the page holds exactly `limit` actions,
the response adds `links` with a `next` link that repeats the query with
the last request ID as `marker`. Another query parameter returns `400`
`Additional properties are not allowed ('{name}' was unexpected)`, a
repeated parameter, a malformed `limit`, or a malformed `changes-since`
returns `400` with the schema message, and an unknown marker returns
`400` `Marker None could not be found.`, as Nova reports it. Below 2.58
the query is ignored.

From 2.58, list and show also carry `updated_at` in the `start_time`
layout. Nova moves it when an action event starts or finishes. SandStack
finishes actions at once, so it equals `start_time`, except for a [held
build](compute-servers.md#wait-for-the-server), image or [server
action](compute-actions.md#hold-server-actions), which moves it to the time
the work finishes. See [Nova action event finish].
Gophercloud `instanceactions.ListOpts` sets `Limit`, `Marker`, and
`ChangesSince`. See the [Nova instance action list], [Nova instance
action query schema], [Nova instance action links], and [Nova instance
action query].

## Flavor extra specs

From 2.61, `GET /flavors/detail`, `GET /flavors/{id}`, `POST /flavors`,
and `PUT /flavors/{id}` add `extra_specs`, the flavor's extra specs as an
object, when `os_compute_api:os-flavor-extra-specs:index` allows the
token with its own project as the target. Otherwise the field is
omitted, without an error. `POST /flavors` returns an empty object, and
`GET /flavors` never carries it. In Gophercloud, read
`flavors.Flavor.ExtraSpecs`. See the [Nova flavor controller] and [Nova
flavor view].

## Trusted image certificates

From 2.63, server create and the `rebuild` action accept
`trusted_image_certificates`: a list of 1 to 50 distinct, nonempty
certificate ID strings, or `null`. Another value returns `400` `Invalid
input for field 'trusted_image_certificates'.`, and below 2.63 the field
is an additional property. A nonempty list on create also checks
`os_compute_api:servers:create:trusted_certs` after the create rule, and
the field on rebuild checks `os_compute_api:servers:rebuild:trusted_certs`
after the rebuild rule. Both default to `project_member_or_admin`.

Create stores the IDs, and an omitted or `null` value stores none. On
rebuild, a list replaces the IDs, `null` removes them, and an omitted
field keeps them. A volume-backed server refuses IDs with `400`: create
returns `Image certificate validation is not supported when booting from
volume` after the flavor and availability zone checks, and rebuild returns
`Image certificate validation is not supported for volume-backed
servers.` after the image lookup. SandStack verifies no image signatures,
as Nova does with its default `verify_glance_signatures` setting.

From 2.63, show, detailed list, update, and rebuild responses carry
`trusted_image_certificates`, the stored list or `null`. Gophercloud
v2.15.0 has no field for it. See the [Nova trusted certificate
parameter], [Nova create trusted certificates], [Nova rebuild trusted
certificates], [Nova trusted certificates on volume boot], [Nova trusted
certificates on volume rebuild], and [Nova trusted certificate view].

## Server group policy and rules

From 2.64, `POST /os-server-groups` takes `policy`, one of
`anti-affinity`, `affinity`, `soft-anti-affinity`, and
`soft-affinity`, instead of `policies`, and an optional `rules` object.
`rules` accepts only `max_server_per_host`, a positive integer or a
string of digits. A missing `policy` returns `400` `'policy' is a
required property.`, an unknown one returns the enumeration message, and
`policies` is an additional property. After the quota check, `rules` with
`max_server_per_host` on another policy than `anti-affinity` returns
`400` `Only anti-affinity policy supports rules.` Below 2.64 `policy` and
`rules` are additional properties.

From 2.64, create, list, and show return `policy` and `rules` instead of
`policies` and `metadata`. `rules` is `{}` or holds
`max_server_per_host` as an integer. An `anti-affinity` group admits up to
`max_server_per_host` placed members on the one compute host, 1 by
default; the next member ends in `ERROR` with `No valid host was found.
There are not enough hosts available.` In Gophercloud, set
`servergroups.CreateOpts.Policy` and `Rules`. See the [Nova server group
schema], [Nova server group view], [Nova server group create], [Nova
server group rules], and [Nova anti-affinity filter].

## Changes-before filter

From 2.66, `GET /servers`, `GET /servers/detail`, and
`GET /servers/{id}/os-instance-actions` accept `changes-before`, a time in
the same form as `changes-since`. It keeps servers and actions updated at
or before it; a server without an update time never matches. A
malformed value returns `400` `Invalid input for query parameters
changes-before. Value: {value}. '{value}' is not a 'date-time'`. When
both filters are present and `changes-before` is earlier, the request
returns `400` `The value of changes-since must be less than or equal to
changes-before.` after the policy check. Below 2.66 the server list
ignores `changes-before` and the action list
refuses it as an additional property. Gophercloud
`instanceactions.ListOpts` sets `ChangesBefore`; `servers.ListOpts` has
no field for it. See the [Nova server list query schema], [Nova server
changes filters], [Nova changes time filter], [Nova instance action query
schema], and [Nova instance action list].

## Block device volume type

From 2.67, a `block_device_mapping_v2` item accepts `volume_type`: a
string of at most 255 characters, or `null`. Another value returns `400`
`Invalid input for field 'block_device_mapping_v2'.`, as the field does
below 2.67. A nonempty value with `source_type` `volume` returns `400`
`Block Device Mapping is Invalid: Specifying volume type to existing
volume is not supported.`, and with `destination_type` `local` returns
`400` `Block Device Mapping is Invalid: Specifying a volume_type with
destination_type=local is not supported.`

After the boot sequence check, the value is matched against the ID and
name of each Block Storage volume type the token's project can list.
Without a match the request returns `400` `Volume type {value} could not
be found.` The root volume created from the image then has that type; an
empty or `null` value leaves the default type. In Gophercloud, set
`servers.BlockDevice.VolumeType`. See the [Nova volume type parameter],
[Nova block device volume type checks], and [Nova requested volume type].

## Device tags in attachment views

From 2.70, every item of `GET /servers/{id}/os-volume_attachments`, the
show response, and the attach response carry `tag`. It is the tag given
on attach, the `block_device_mapping_v2` tag for the boot volume, or
`null`. Every item of `GET /servers/{id}/os-interface`, the show
response, and the attach response carry `tag` as well: the tag given on
attach or in the create `networks` item for that port, or `null` for a
port attached without one. In Gophercloud,
`volumeattach.VolumeAttachment.Tag` holds the volume tag. See the [Nova
attachment view], [Nova attachment create response], and [Nova interface
attachment view].

## Server groups of a server

From 2.71, `GET /servers/{id}`, `PUT /servers/{id}`, and the `rebuild`
response carry `server_groups`: the ID of the server group the server
joined at creation, or an empty list. The detailed list omits it. In
Gophercloud, `servers.Server.ServerGroups` holds the list. See the [Nova
server groups view] and [Nova server group lookup].

## Lock reason

From 2.73, the `lock` action accepts `null` or an object with an
optional `locked_reason` of 1 to 255 characters. Another value, an empty
or longer reason, or another field returns `400`. Below 2.73 any value
is accepted and ignored. The reason is kept while the server stays
locked: the owner's repeated lock changes nothing, and an administrator's
lock replaces it only when given one. Unlock clears it.

Show, detailed list, update, and rebuild responses carry `locked_reason`,
the reason or `null`. `GET /servers` and `GET /servers/detail` accept a
`locked` filter, parsed as `all_tenants` is; another value returns `400`
`Unrecognized value '{value}', acceptable values
are: '0', '1', 'f', 'false', 'n', 'no', 'off', 'on', 't', 'true', 'y',
'yes'`. From 2.73 `locked` is also a sort key; see [query
parameters](compute-pagination.md#query-parameters). Below 2.73 `locked` is
ignored. See the
[Nova lock controller], [Nova lock schema v2.73], [Nova lock reason
storage], [Nova locked sort key], and [Nova sort defaults].

## Requested destination

From 2.74, `POST /servers` accepts `host` and `hypervisor_hostname`,
each 1 to 255 characters of letters, digits, `-`, `.`, and `_`; another
value returns `400` `Invalid input for field '{field}'.`, and below 2.74
they are additional properties. Either one requires
`compute:servers:create:requested_destination`, which defaults to
`context_is_admin`. SandStack has one compute host, `sandstack`, whose
node has the same name. Before the instance quota check, another `host`
returns `400` `Compute host {host} could not be found.`, another
`hypervisor_hostname` with a `host` names the host, and one without a
`host` names the node. A [forced host or
node](compute-availability-zones.md#force-a-host-or-node) in
`availability_zone` cannot be combined with these fields. In Gophercloud,
set `servers.CreateOpts.HypervisorHostname`. See the [Nova requested
destination], [Nova requested destination policy], and [Nova host
validation].

## API cleanups

From 2.75, a query parameter outside Nova's query schema returns `400`
`Additional properties are not allowed ('{name}' was unexpected)`, or
`('{name}', '{name}' were unexpected)` for several, before policy checks.
This applies to the key pair list (`user_id`, `limit`, `marker`), show,
and delete (`user_id`); `GET /limits` (`tenant_id`); the quota set show,
detail, update, and delete (`user_id`); the server group list
(`all_projects`, `limit`, `offset`); the volume attachment list (`limit`,
`offset`); the service list (`host`, `binary`); and both flavor lists (`limit`, `marker`, `is_public`,
`minRam`, `minDisk`, `sort_key`, `sort_dir`). Below 2.75 these routes
ignore unknown parameters.

From 2.75, `PUT /servers/{id}` and the `rebuild` action return the same
view as `GET /servers/{id}`, including the availability zone,
`config_drive`, `key_name`, usage timestamps, `OS-EXT-STS` states,
security groups, attached volumes, and the extended addresses. The
extended attributes and `host_status` follow their show policies. The
rebuild view reports `REBUILD`, `progress` `0`, task state `rebuilding`,
`adminPass`, and `user_data`, and omits `OS-EXT-SRV-ATTR:user_data`.

From 2.75, flavor views report `swap` as `0` instead of an empty string
when the flavor has no swap. See the
[Nova 2.75 query schemas], [Nova update view], [Nova rebuild view], and
[Nova flavor swap view].

## Hypervisors

2.28 returns the hypervisor `cpu_info` as an object, 2.33 pages the
hypervisor lists, 2.53 switches hypervisor and service IDs to UUIDs,
moves the search and servers routes to the `hypervisor_hostname_pattern`
and `with_servers` query parameters, and refuses unknown query
parameters, and 2.75 returns `servers` as `[]` when `with_servers` finds
no server. See [Hypervisors in the Compute sandbox](compute-hypervisors.md).

## Unshelve to an availability zone

From 2.77, the `unshelve` action accepts `null` or an object with only
`availability_zone`, a name of 1 to 255 characters. `{}`, another field,
another type, or an invalid name returns `400` with Nova's validation
message, such as `Invalid input for field/attribute unshelve. Value: {}.
'availability_zone' is a required property`. Below 2.77 any value is
accepted and ignored. After the lock and state checks, a zone other than
`nova`, the only available zone, returns `400` `The requested
availability zone is not available`. The server unshelves into `nova`.
A zone for a `SHELVED` server, which a [refused
volume](compute-shelve.md#volumes-that-cinder-refuses) leaves behind, returns
`409`. In Gophercloud, set
`servers.UnshelveOpts.AvailabilityZone`. See the [Nova unshelve schema
v2.77], [Nova unshelve controller], and [Nova unshelve zone validation].

From 2.91, the object may carry `availability_zone`, `host`, both, or
neither. `availability_zone` is any string or `null`; `null` or an empty
string removes the zone the server was created in or last unshelved to,
without a zone check. `host` requires
`os_compute_api:os-shelve:unshelve_to_host`, `context_is_admin` by default,
checked after the zone. A host other than `sandstack` returns `400` `Compute
host {host} could not be found.`, and `409` `Host "sandstack" is not in the
availability zone "{zone}".` when the pinned zone is no longer the host's, or
when `availability_zone` is an empty string; send `null` to unpin the server
and name the host.
In Gophercloud v2.15.0, `servers.UnshelveOpts` has neither `host` nor a
`null` zone, so send those bodies directly. See the [Nova unshelve schema
v2.91] and [Nova unshelve destination checks].

## Server topology

From 2.78, `GET /servers/{id}/topology` returns `200` with the server's
NUMA topology. A server has one when its [flavor or image
settings](compute-servers.md#flavor-and-image-guest-settings) request NUMA
nodes, a page size, or dedicated CPUs. Any other server returns
`{"nodes":[],"pagesize_kb":null}`. Each node holds `vcpu_set`, `memory_mb`,
and `siblings`, which is empty because the sandbox host has one thread per
core. `pagesize_kb` is `null` without a requested page size, `4` for `small`,
`2048` for `large`, and otherwise the requested size. For `any` it is `2048`, or
`4` when the node's memory is not a multiple of 2 MiB.

`compute:server:topology:host:index`, which defaults to `context_is_admin`,
adds `host_node` and `cpu_pinning` to each node. SandStack models no host NUMA
capacity: node N of each server is on host node N, and dedicated CPU N is
pinned to host CPU N, so two servers can report the same host CPU.

A server that no host has accepted, such as one in `BUILD` or one that failed
with `No valid host was found.`, reports an empty `cpu_pinning`, and
`pagesize_kb` is `-1` for `small`, `-2` for `large`, and `-3` for `any`, the
[numbers Nova stores for a
request](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L42-L44).
When a build or an unshelve fails on the host, `cpu_pinning` is empty and
`host_node` is `-1`, because [Nova clears the
claim](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/resource_tracker.py#L631-L639).

An unknown server returns `404` `Instance {id} could not
be found.`, the query string is ignored below 2.102, and below 2.78 the route returns
`404` `The resource could not be found.`. The route requires
`compute:server:topology:index`, which defaults to
`project_reader_or_admin`. Gophercloud v2.15.0 has no topology call. See the
[Nova server topology controller] and [Nova server topology policies].

## Delete attached volumes with the server

From 2.79, `POST /servers/{id}/os-volume_attachments` accepts
`delete_on_termination` as a boolean or one of the v2.1 boolean strings,
`false` by default. Another value returns `400` with Nova's validation
message, `Invalid input for field/attribute delete_on_termination. Value:
{value}. '{value}' is not one of [...]`, and below 2.79 the field returns
`400` `Invalid input for field/attribute volumeAttachment. Value: {body}.
Additional properties are not allowed ('delete_on_termination' was
unexpected)`; `tag` follows the same rules with its own schema and from
2.49. The attach response, the list, and the show carry
`delete_on_termination`: the flag given on attach, or the boot volume's
flag for the root volume. Deleting the server detaches each volume and
then deletes those attached with the flag set, as it does for the root
volume; the others become `available`. A `createImage` snapshot of a
volume-backed server records each volume's flag in its
`block_device_mapping`. In Gophercloud, set
`volumeattach.CreateOpts.DeleteOnTermination` and read
`volumeattach.VolumeAttachment.DeleteOnTermination`. See the [Nova
attach delete_on_termination schema], [Nova attachment view], and [Nova
attachment create response].

## Instance attribute filters

`GET /servers` and `GET /servers/detail` accept `availability_zone`,
`config_drive`, `key_name`, `created_at`, `launched_at`,
`terminated_at`, `power_state`, `progress`, `user_id`, `vm_state`, and
`task_state`, and `hostname`, which other tokens apply only from 2.90. A token
that passes
`os_compute_api:servers:allow_all_filters`, `context_is_admin` by default,
applies them at every microversion. Other tokens apply them from 2.83;
below 2.83 they are validated and then ignored.

`user_id`, `vm_state`, and `task_state` match exactly, as in the server
view; a server without a task state matches no `task_state`. The others
are regular expressions searched in the instance column, and an empty or
invalid expression returns `400` `Invalid input for query parameters
{name}. Value: {value}. '{value}' is not a 'regex'`. Timestamps are
matched as `YYYY-MM-DD HH:MM:SS` in UTC, `power_state` as its number,
`config_drive` as an empty string, and `progress` as `0` for servers
whose view reports progress. A server without a key name, launch time,
availability zone, or progress, and every live server's `terminated_at`,
matches nothing. With `status`, `vm_state` is ignored, and so is
`task_state` when the status names a task, such as `REBOOT` or `RESIZE`.
See the [Nova search options], [Nova filter removal], [Nova exact
filters], and [Nova regex filters].

## Update a volume attachment

`PUT /servers/{id}/os-volume_attachments/{volume_id}` takes a
`volumeAttachment` with `volumeId`, a UUID. Below 2.85 it accepts no
other field and always asks for a volume swap. From 2.85 it also accepts
`device`, `tag`, `delete_on_termination`, `serverId`, and `id`, validated
as on attach, and a `volumeId` equal to the path updates the attachment.
Schema faults return `400` with Nova's validation message. An unknown
server returns `404` before the policy check.

An update requires `os_compute_api:os-volumes-attachments:update`,
`project_member_or_admin` by default. It returns `404` `No volume Block
Device Mapping with id {volume_id}.` when the volume is not attached,
`400` `The {field} property is not mutable` when `id`, `serverId`,
`device`, or `tag` differs from the attachment, and otherwise stores
`delete_on_termination`, for the root volume too, and returns `202` with
an empty body.

A swap, below 2.85 or with another `volumeId`, requires
`os_compute_api:os-volumes-attachments:swap`, `service_or_admin` by
default; from 2.85 the update fields apply first. An unknown volume
returns `404`, and a volume without a migration status returns `409`
`volume {volume_id} is not migrating; this API should only be called by
Cinder`. A missing new volume then returns `400` `Volume {id} could not be
found.`. Then the server must be unlocked, `ACTIVE`, `PAUSED`, or
`VERIFY_RESIZE`, and without a task, or the request returns `409` naming
`swap_volume`, and the old volume must be attached to it, or `400` `Invalid
volume: Old volume is attached to a different instance.`. The new volume
must not be `in-use` (`400` `Invalid volume: New volume must be detached in
order to swap.`) and must be at least as large as the old one (`400` `Invalid
volume: New volume must be the same size or larger.`). An old volume that is
not `in-use`, with a settled migration status, returns `400` from Cinder's
detaching check. A new volume that is otherwise not `available` returns
`500` naming `nova.exception.InvalidInput` and leaves the old volume
`detaching`.

A successful swap returns `202`. The new volume takes the old one's device,
tag, `delete_on_termination`, and `bdm_uuid`, the old volume becomes
`available` with its migration status unchanged, and the server records a
`swap_volume` action. Set `success` or `error` with the volume
`os-reset_status` action to drive a swap by hand. For a `migrating` volume
Nova hands completion back to Cinder, which needs a migration destination
volume that SandStack never creates, so SandStack refuses it with `409`
`Swapping a migrating volume is not supported.` See the [Nova volume swap]
and [Nova swap completion].

When either volume is encrypted with the `luks` provider, the swap returns
`202` and then fails, as with [Nova's libvirt driver](https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L2481-L2490).
The old volume stays attached and returns to `in-use`, the new one returns to
`available`, and the `swap_volume` action ends in `Error`. The server records a
fault with the message `NotImplementedError`.

Attaching and detaching also return `409` while the server has a task, such
as `image_snapshot_pending`: `Cannot '{action}' instance {server_id} while it
is in task_state {task_state}`. See the [Nova server state checks]. See the [Nova attachment update
schema], [Nova attachment update], and [Nova volume attachment policies].

## Attachment identifiers

From 2.89, the items of `GET /servers/{id}/os-volume_attachments` and the
show response drop `id`, which repeated `volumeId`, and add `attachment_id`,
the [Block Storage attachment](volume-attachments.md) ID, and `bdm_uuid`,
the ID of the server's block device mapping. `bdm_uuid` stays the same until
the volume is detached. The attach response keeps `id` and has neither new
field. In Gophercloud v2.15.0, `volumeattach.VolumeAttachment.ID` is
therefore empty at these versions; use `VolumeID`. See the [Nova attachment
identifier views].

## Hostname

From 2.90, server create, `PUT /servers/{id}`, and `rebuild` accept
`hostname`: 2 to 63 letters, digits, and `-`, neither starting nor ending with
`-`. Below 2.90 the field returns `400`. The value is stored as sent and
replaces the hostname derived from the name; renaming the server does not
change it.

From 2.94, `hostname` accepts a fully qualified domain name instead: 1 to 255
letters, digits, `-`, `.`, and `_`. Nova's schema does not check the labels,
so a value such as `-` is accepted. See the [Nova FQDN schema].

A create with `hostname` and `max_count` above `1` returns `400`
`Unable to allocate a single hostname to multiple instances`.

From 2.90, show, detailed list, update, and rebuild views carry
`OS-EXT-SRV-ATTR:hostname` for every token that can read the server. In
Gophercloud v2.15.0, `servers.CreateOpts` has no hostname field, so send it
in the request body directly. See the [Nova hostname schema], [Nova hostname
view], and [Nova server create].

## Pinned availability zone

From 2.96, show, detailed list, update, and rebuild views carry
`pinned_availability_zone` for every token that can read the server. It holds
the zone requested when the server was created or
[unshelved](#unshelve-to-an-availability-zone), and is `null` for a server
that is not pinned to a zone. Unlike `OS-EXT-AZ:availability_zone`, it stays
while the server is shelved offloaded. The create response does not carry it.
In Gophercloud v2.15.0, `servers.Server` has no field for it, so read the
response body. See the [Nova pinned zone view].

[Nova pinned zone view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L230-L245

## Image properties

From 2.98, `image` in show, detailed list, update, and rebuild views also
carries `properties`, the image properties the server copied when it was
booted or last rebuilt. Later changes to the image, and its deletion, leave
them unchanged. Only the names Nova's image metadata object defines, such as
`os_distro` or `hw_disk_bus` and their legacy spellings such as
`architecture`, are shown; other custom properties, `min_ram`, `min_disk`,
`disk_format`, and `container_format` are left out, and so are the block
device mapping properties. Each value is cut to 255 bytes. A server without
a listed property has `{}`, and a volume-backed server keeps `image` as `""`.
The create response does not carry it.

SandStack has no hypervisor driver, so it adds none of the device defaults
that Nova's libvirt driver records among these properties at boot.

In Gophercloud v2.15.0, read `properties` from `servers.Server.Image`. See
the [Nova embedded image view], [Nova image metadata names],
[Nova stored image properties], and [Nova property truncation].

[Nova embedded image view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L621-L650
[Nova image metadata names]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/image_meta.py#L163-L686
[Nova stored image properties]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/utils.py#L522-L546
[Nova property truncation]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/utils.py#L612-L629

## Scheduler hints

From 2.100, show, detailed list, update, and rebuild views carry
`scheduler_hints`, the hints given at creation, with each value as a list:
a server created in a server group has `{"group":["<group_id>"]}`, and one
created without hints has `{}`. Every server of a multiple create carries the
same hints. Deleting the group removes the `group` hint. The create response
does not carry it.

Other hints given at creation appear in the same way; see [server group
scheduler hints](compute-server-groups.md#scheduler-hints). In
Gophercloud v2.15.0, `servers.Server` has no field for it, so read the
response body. See the [Nova scheduler hint view], [Nova stored hints], and
[Nova deleted group hint].

[Nova scheduler hint view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L247-L261
[Nova stored hints]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/request_spec.py#L325-L331
[Nova deleted group hint]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/request_spec.py#L759-L775

## Accepted volume attachments

From 2.101, `POST /servers/{id}/os-volume_attachments` returns `202` with no
body. Watch the volume, the attachment, or the server actions for the result.
These refusals are still returned by the request: request validation, `404`
for the server or the volume, `403` from policy, `409` for a locked server or
its state, and `400` for a volume that a server already attached. Attaching
to a shelved-offloaded server stays synchronous, with every refusal it has
below 2.101.

For other servers Nova reserves the device and the volume after the response.
SandStack attaches before it returns, so an attachment is visible as soon as
the client reads it. A volume that is not `available`, or a server with no free
device, returns `202` and changes nothing: no attachment, no volume state
change, and no `attach_volume` action.

Gophercloud v2.15.0 `volumeattach.Create` accepts only `200`, so from 2.101
it returns an unexpected status error although the request was accepted. See
the [Nova accepted attach response], [Nova attach request checks], and [Nova
attach reservation].

[Nova accepted attach response]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L223-L261
[Nova attach request checks]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5349-L5409
[Nova attach reservation]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conductor/manager.py#L2287-L2425

## Flavor fields and name filter

From 2.102, show, detailed list, create, and update views of a flavor carry
neither `rxtx_factor` nor `OS-FLV-DISABLED:disabled`. Create returns `400` for
`rxtx_factor`, and both flavor lists return `400` for
`sort_key=rxtx_factor`. In Gophercloud v2.15.0, `flavors.Flavor.RxTxFactor`
is then zero.

Both lists accept `name`, a regular expression matched anywhere in the flavor
name. The last value of a repeated `name` applies, and a `next` link keeps it.
SandStack matches case-sensitively with Go regular expression syntax, and an
invalid expression matches nothing, as does one over the [size
limit](compute-pagination.md#query-parameters); Nova hands the expression to its
database. Gophercloud v2.15.0 `flavors.ListOpts` has no field for it. See the
[Nova 2.102 flavor view], [Nova 2.102 flavor schema], and [Nova flavor name
filter].

[Nova 2.102 flavor view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/flavors.py#L68-L75
[Nova 2.102 flavor schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/flavors.py
[Nova flavor name filter]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/flavor.py#L620-L628

## Unknown query parameters

From 2.102, these reads also return `400`
`Additional properties are not allowed ('{name}' was unexpected)` for any
query parameter, before the resource lookup and policy checks:

- `GET /servers/{id}` and its `ips`, `metadata`, `topology`,
  `os-interface`, `os-security-groups`, `os-server-password`, `diagnostics`,
  and `migrations` reads, and one instance action
- `GET /flavors/{id}`, its extra specs, and its access list
- the aggregate, availability zone, extension, and instance usage audit log
  reads
- `GET /os-server-groups/{id}` and `GET /os-quota-class-sets/{class}`

The server tag reads, the single volume attachment, and the quota set
defaults keep their earlier behavior: Nova 441df858 defines closed schemas
for them but does not apply them. They accept any query parameter at every
microversion. Writes and deletes are unchanged. See the [Nova query schema decorator].

[Nova query schema decorator]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/__init__.py#L383-L452

## Pin a server to its zone

From 2.104, `PUT /servers/{id}` accepts `pinned_availability_zone`, a string of
1 to 255 characters or `null`. `null` unpins the server, so a later move may
pick any zone. The server's current `OS-EXT-AZ:availability_zone` pins it, and
sending the zone it is already pinned to changes nothing. Both conflicts return
`409` and leave the whole update unapplied:

| Request | Message |
| --- | --- |
| Another zone while pinned | `Cannot change pinned availability zone directly. Unpin first by setting pinned_availability_zone to null.` |
| A zone other than the current one while unpinned | `Server can only be pinned to its current availability zone '{current}', but '{requested}' was requested.` |

`{current}` is `None` for a server without a zone. The update needs only the
server update policy and does not depend on server state or lock. Changing
only the pin keeps `updated`. Gophercloud v2.15.0 `servers.UpdateOpts` has no
field for it. See the [Nova zone pin update] and [Nova 2.104 update schema].

[Nova zone pin update]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1000-L1034
[Nova 2.104 update schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L404-L406

## Rebuild a volume-backed server

Below 2.93, `rebuild` of a volume-backed server accepts only the image
already in its root volume and leaves the volume as it is, which is
[Nova bug 1482040]. From 2.93 it accepts another image and writes it
to the root volume, also when the image is unchanged. The volume keeps its
ID, and the `image` of the server stays empty. SandStack does this before the
response, without the separate
[re-image completion](volume-attach-actions.md).

When Cinder would refuse the image, for one larger than the volume, the
request still returns `202`. The server goes to `ERROR` with the fault `Build
of instance {id} aborted: Failed to rebuild volume backed instance.`, its
`rebuild` action has the message `Error`, and its volumes stay `reserved`.
An image without data fails the same way although Cinder applies it, because
Nova [waits][Nova re-image wait] in proportion to the image's size. The image
that `createImage` makes of a volume-backed server is one. This is [Nova bug 2062127].
Cinder also refuses to re-image a `multiattach` root volume that another server
uses, with the same fault. A root volume that it does not reserve fails the
rebuild [earlier](compute-servers.md#rebuilds-that-fail-after-acceptance).

At every microversion, an accepted rebuild gives each of the server's volumes
a new attachment ID, as the [Nova rebuild attachments] do. The device and the
`bdm_uuid` do not change.

At every microversion, a rebuild of a server with a volume that is not
`in-use` returns `400` `Invalid volume: volume '{volume_id}' status must be
'in-use'. Currently in '{status}' status`. See the [Nova rebuild checks] and
[Nova volume rebuild].

## Verification

Raw HTTP checks cover each change below and at its microversion: key pair
types, status codes, x509 import, and the `user_id` policy refusals; the
extended attributes, `delete_on_termination`, `locked`, `host_status`,
and `description` in show and detailed list for member and administrator
tokens; description validation in rename and rebuild; server group fields
and soft policies; the crash dump action and its conflicts; the `ip6`
filter; the attachment to a `SHELVED_OFFLOADED` server; actions of a
deleted server; the server tag routes, their validation, policy, state,
and lookup failures, views, and list filters; device tags, `networks`
requirements, and `auto` and `none`; key pair paging and its faults; the
limit keys; the status filter; the snapshot metadata quota; the
`createImage` body; the embedded flavor and its extra spec copy; tagged
volume and interface attachment; the quota class keys; tags on create;
the rebuild `key_name` and `user_data` and their faults; the
`personality` refusals, limits, and quota keys at 2.57; and instance
action paging, its faults, links, and `updated_at`; flavor `extra_specs`
for project and domain tokens; trusted certificate validation, storage,
and volume-backed refusals; server group `policy` and `rules`; and the
`changes-before` filters and their faults; and block device
`volume_type` validation, lookup by name and ID, and the root volume
type; volume and interface device tags from create and attach in the
attachment views; `server_groups` in show and update but not the
detailed list; `locked_reason` validation, storage, and views, and the
`locked` filter and sort key with their faults; and `host` and
`hypervisor_hostname` validation, policy, and lookup; and the 2.75
unknown query parameter refusals, the full update and rebuild views for
member and administrator tokens, and the numeric `swap`; and the
unshelve `availability_zone` validation, its unknown zone refusal, and
the value ignored at 2.76; and the server topology without NUMA nodes for
member, reader, and administrator tokens and with them for member and
administrator tokens, its unknown server, and the route below
2.78; and `delete_on_termination` on attach, its faults, its attachment
and server views, and the deletion of flagged volumes with the server;
and each instance attribute filter for member tokens at 2.83, its
removal below 2.83, administrator use at 2.1, its interaction with
`status`, and its regex fault; and the attachment update fields, faults,
policies, swap refusal, and the stored flag on server delete; and the
extra spec validation faults at 2.86, their order before the flavor
lookup and URI mismatch check, and unchecked specs below 2.86.
Gophercloud tests at `2.19` and `latest` list the versions, create a
server with a description, read `description` and `locked`, and create
and list a typed key pair. Gophercloud tests also manage and filter
server tags at 2.26, create servers with `auto` and `none` at 2.37,
including `auto` without a network, and page key pairs at 2.35. A
Gophercloud test reads the embedded flavor at 2.47, extracts the image ID
at 2.45, and attaches a tagged volume at 2.49. Another creates a tagged
server at 2.52, rebuilds it with a key pair at 2.54, and pages its
actions with `changes-since` at 2.58. Another reads flavor extra specs at
2.61, schedules an `anti-affinity` group with `max_server_per_host` at
2.64, filters actions with `changes-before` at 2.66, and boots from an
image volume of a chosen type at 2.67. Another reads attachment tags at
2.70 and `server_groups` at 2.71, and creates a server on the requested
hypervisor at 2.74. Another updates a server and reads its availability
zone and VM state, and reads a flavor's `swap`, at 2.75, and another
unshelves a server into `nova` at 2.77. Another attaches a volume and
reads its `delete_on_termination` at 2.79, and another writes valid and
invalid flavor extra specs at 2.85 and 2.86. Application tests check the extra spec registry, the hostname sanitization
and how lock reasons are kept and replaced.

These checks follow Nova `441df858f0e2ac98f571143797c17c40e5bf21a4`. They
run against SandStack without a reference OpenStack deployment.

[Nova microversion history]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/rest_api_version_history.rst#L25-L1230
[Nova key pair controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/keypairs.py#L35-L224
[Nova key pair schemas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/keypairs.py#L44-L86
[Nova key pair views]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/keypairs.py#L19-L74
[Nova x509 generation]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/crypto.py#L126-L168
[Nova x509 fingerprint]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/crypto.py#L84-L97
[Nova server view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L355-L434
[Nova attached volumes view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L767-L781
[Nova search options]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1497-L1526
[Nova IP filter through Neutron]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3456-L3476
[Nova server group view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_groups.py#L98-L131
[Nova server group schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/server_groups.py#L22-L59
[Nova host status]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6277-L6294
[Nova crash dump action]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1564-L1584
[Nova crash dump checks]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2901-L2911
[Nova crash dump states]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/vm_states.py#L76
[Nova server create]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L716-L726
[Nova server update]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L977-L1075
[Nova server rebuild]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1263-L1429
[Nova description schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L336-L341
[Nova server state checks]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5349-L5523
[Nova attachment view]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/volume_attachments.py#L36-L76
[Nova attachment version check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L79-L89
[Nova attachment create]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L204-L222
[Nova volume swap]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5507-L5581
[Nova swap completion]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L8088-L8212
[Nova attach on a shelved server]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5349-L5400
[Nova instance action lookup]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_actions.py#L75-L80
[Nova delete action]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2480-L2652
[Nova server tag controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_tags.py#L35-L232
[Nova server tag schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/server_tags.py#L18-L35
[Nova tag parameter]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L514-L519
[Nova tag storage]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L4730-L4810
[Nova server view tags]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L436-L437
[Nova tag filters]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1768-L1806
[Nova tag filter query]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L286-L290
[Nova create schemas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L250-L326
[Nova network requests]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L416-L474
[Nova network policy]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L577-L590
[Nova network auto-allocation]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L2516-L2552
[Nova key pair list]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/keypairs.py#L177-L224
[Nova key pair query]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/keypair.py#L37-L58
[Nova collection links]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L388-L445
[Nova limits controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/limits.py#L30-L61
[Nova limits view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/limits.py#L38-L93
[Nova snapshot quota]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1440-L1445
[Nova createImage handler]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1423-L1488
[Nova embedded flavor view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L652-L673
[Nova flavor extra specs policy]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/servers.py#L109-L138
[Nova volume attachment schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/volume_attachments.py#L44-L67
[Nova tagged attach on a shelved server]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5376-L5385
[Nova interface attachment schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/attach_interfaces.py#L19-L50
[Nova quota class controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_classes.py#L30-L152
[Nova status filter]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L213-L225
[Nova create tag schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L325-L337
[Nova create tags]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L767-L768
[Nova rebuild schemas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L440-L453
[Nova rebuild handler]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1291-L1419
[Nova rebuild key pair]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3833-L3849
[Nova limit filters]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/limits.py#L30-L61
[Nova quota set filters]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L37-L46
[Nova quota class filters]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_classes.py#L39-L45
[Nova action event finish]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L3993-L4034
[Nova instance action list]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_actions.py#L82-L139
[Nova instance action query schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/instance_actions.py#L26-L44
[Nova instance action links]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/instance_actions.py#L20-L23
[Nova instance action query]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L3896-L3928
[Nova flavor controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors.py#L68-L195
[Nova flavor view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/flavors.py#L43-L75
[Nova trusted certificate parameter]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L528-L537
[Nova create trusted certificates]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L779-L785
[Nova rebuild trusted certificates]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1303-L1316
[Nova trusted certificates on volume boot]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1743-L1752
[Nova trusted certificates on volume rebuild]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3880-L3893
[Nova trusted certificate view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L439-L443
[Nova server group schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/server_groups.py#L60-L77
[Nova server group create]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_groups.py#L216-L258
[Nova server group rules]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/instance_group.py#L151-L160
[Nova anti-affinity filter]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/filters/affinity_filter.py#L82-L128
[Nova server list query schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L713-L718
[Nova server changes filters]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L245-L257
[Nova changes time filter]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1608-L1631
[Nova volume type parameter]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L402-L406
[Nova block device volume type checks]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L210-L220
[Nova requested volume type]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1964-L2030
[Nova attachment identifier views]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L112-L201
[Nova FQDN schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L268-L279
[Nova hostname schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L261-L266
[Nova hostname view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L454-L460
[Nova unshelve schema v2.91]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/shelve.py#L93-L111
[Nova unshelve destination checks]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4697-L4776
[Nova key pair 2.92 schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/keypairs.py#L87-L90
[Nova key pair 2.92 name]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L310-L320
[Nova rebuild checks]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3823-L4037
[Nova rebuild attachments]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L4266-L4303
[Nova volume rebuild]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L3733-L3803
[Nova re-image wait]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3776-L3803
[Nova bug 1482040]: https://bugs.launchpad.net/nova/+bug/1482040
[Nova bug 2062127]: https://bugs.launchpad.net/nova/+bug/2062127
[Nova attachment view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L36-L76
[Nova attachment create response]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L264-L274
[Nova interface attachment view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/attach_interfaces.py#L34-L110
[Nova server groups view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L445-L448
[Nova server group lookup]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L816-L823
[Nova lock controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/lock_server.py#L30-L50
[Nova lock schema v2.73]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/lock_server.py#L22-L37
[Nova lock reason storage]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5170-L5216
[Nova locked sort key]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L596-L619
[Nova sort defaults]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/utils.py#L41-L110
[Nova requested destination]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L671-L697
[Nova requested destination policy]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/servers.py#L236-L253
[Nova host validation]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1267-L1307
[Nova 2.75 query schemas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/keypairs.py#L107-L118
[Nova update view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1044-L1075
[Nova rebuild view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1376-L1419
[Nova unshelve schema v2.77]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/shelve.py#L49-L66
[Nova unshelve controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/shelve.py#L92-L153
[Nova unshelve zone validation]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4778-L4799
[Nova server topology controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_topology.py#L29-L82
[Nova server topology policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/server_topology.py#L21-L46
[Nova attach delete_on_termination schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/volume_attachments.py#L69-L71
[Nova filter removal]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1587-L1603
[Nova exact filters]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1826-L1838
[Nova regex filters]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1963-L1993
[Nova attachment update schema]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/volume_attachments.py#L73-L104
[Nova attachment update]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L280-L388
[Nova volume attachment policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/volumes_attachments.py#L58-L86
[Nova flavor swap view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/flavors.py#L68-L69
