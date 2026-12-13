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
| 2.19 | Server `description` | [Server description](#server-description) |
| 2.20 | Volume attach on `SHELVED_OFFLOADED` servers | [Attach a volume to a shelved server](#attach-a-volume-to-a-shelved-server) |
| 2.21 | Instance actions of deleted servers | [Actions of deleted servers](#actions-of-deleted-servers) |
| 2.26 | Server tags API, `tags` in server views, tag list filters | [Server tags](#server-tags) |
| 2.32 | Device `tag` on create networks and block devices | [Device tags and network allocation](#device-tags-and-network-allocation) |
| 2.33 | Block device `tag` refused again | [Device tags and network allocation](#device-tags-and-network-allocation) |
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

Microversions 2.4, 2.6, 2.8, 2.11, 2.12, and 2.14 change fixed IPs,
remote consoles, services, virtual interfaces, and evacuation, which
SandStack does not serve. 2.18 makes the project ID in the URL optional;
SandStack serves both URL forms at every microversion. 2.27 adds the
`OpenStack-API-Version` header, which SandStack accepts at every
microversion.

The remaining microversions up to 2.50 change routes SandStack does not
serve, so they change nothing here: server migrations (2.22 to 2.24),
live migration (2.25, 2.30, 2.34), hypervisors (2.28, 2.33), evacuation
(2.29), console authentication tokens (2.31), simple tenant usage
(2.40), aggregates (2.41), `os-hosts` (2.43), and server diagnostics
(2.48). The proxy routes that return `404` from 2.36, such as `/images`,
`/os-networks`, `/os-security-groups`, `/os-volumes`, and
`/os-snapshots`, the image metadata proxy that returns `404` from 2.39,
and the `addFixedIp`, `removeFixedIp`, `addFloatingIp`, and
`removeFloatingIp` actions and `os-virtual-interfaces` route that return
`404` from 2.44 are not served at any microversion. 2.46 only signals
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
lowercase hex pairs, and a value that is not a PEM certificate returns
`400`. Nova generates an `x509` certificate and a PKCS #12 private key
when `public_key` is absent; SandStack does not generate them and returns
`400`. See [Nova x509 fingerprint].

In Gophercloud, set `keypairs.CreateOpts.Type`. `keypairs.KeyPair.Type`
holds the returned type.

## Extended server attributes

From 2.3, `GET /servers/{id}` and `GET /servers/detail` add these fields
for a token that passes `os_compute_api:os-extended-server-attributes`,
next to `OS-EXT-SRV-ATTR:host`:

| Field | Value |
| --- | --- |
| `OS-EXT-SRV-ATTR:hostname` | The name sanitized as Nova does at creation: Latin-1 only, at most 63 characters, spaces, `_`, and `.` become `-`, other non-word characters removed, lowercase, and `.` and `-` trimmed. An empty result becomes `Server-{id}`. A server created through the API keeps it when renamed. |
| `OS-EXT-SRV-ATTR:reservation_id` | `r-` and eight characters from `0-9` and `a-z`, stable per server |
| `OS-EXT-SRV-ATTR:launch_index` | `0` |
| `OS-EXT-SRV-ATTR:kernel_id`, `OS-EXT-SRV-ATTR:ramdisk_id` | `""` |
| `OS-EXT-SRV-ATTR:root_device_name` | `/dev/vda` once the server has launched, otherwise `null` |
| `OS-EXT-SRV-ATTR:user_data` | The `user_data` sent at creation, or `null` |

Rename and rebuild responses do not add them. From 2.3, every
`os-extended-volumes:volumes_attached` item also carries
`delete_on_termination`: the boot volume's flag for the root volume and
`false` for volumes attached later. See the [Nova server view] and [Nova
attached volumes view].

## IPv6 list filter

From 2.5, `GET /servers` and `GET /servers/detail` accept `ip6`. Nova
sends it to Neutron as an address substring when the
`ip-substring-filtering` extension is present, so it behaves like the
[IP filter](compute-ip-filter.md), and a server matching either `ip` or
`ip6` is selected. Below 2.5, `ip6` returns `400`. See the [Nova search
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
`context_is_admin`. The value is `UP` while the server is placed on the
SandStack host and `""` otherwise, as Nova reports a server without a
host. SandStack never reports `UNKNOWN`, so the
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
Another value than `null` returns `400`, and below 2.17 the action is
unknown and returns `400`. See the [Nova crash dump action], [Nova crash
dump checks], and [Nova crash dump states].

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
SandStack assigns the device name as for a
running server, where Nova returns the requested device or `null`.
Below 2.20 the attachment returns `409`. Detachment from a
`SHELVED_OFFLOADED` server is accepted at every microversion; Nova refuses
it below 2.20. See the [Nova attachment version check], [Nova attachment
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
filters return `400`. See the [Nova server view tags], [Nova tag
filters], and [Nova tag filter query].

In Gophercloud v2.15.0, the `tags` package sends `List`, `Check`,
`ReplaceAll`, `Add`, `Delete`, and `DeleteAll`. `servers.Server.Tags`
holds the view field, and `servers.ListOpts` sets `Tags`, `TagsAny`,
`NotTags`, and `NotTagsAny`.

## Device tags and network allocation

At 2.32 only, a `block_device_mapping_v2` item accepts `tag`; from 2.33
it returns `400` again. From 2.32 through 2.36, a `networks` item accepts
`tag`, and from 2.37 it returns `400`. From 2.42 both accept `tag` again.
A tag follows the server tag rules above. Nova exposes device tags only through the metadata service and
config drive, which SandStack does not serve, so an accepted tag has no
visible effect. See the [Nova create schemas].

From 2.37, `POST /servers` requires `networks`, and an omitted value
returns `400` `'networks' is a required property.` `networks` is either
a list of items or the string `auto` or `none`, and an item's `uuid`
must be UUID-like; another string, `null`, or a malformed `uuid` returns
`400` `Invalid input for field 'networks'.` `none` creates the server
without ports and skips `os_compute_api:servers:create:attach_network`.
`auto` checks that rule and uses the project's only available network,
as an omitted `networks` does below 2.37, and more than one returns
`409`. SandStack's Network sandbox has no auto-allocated topology, so
`auto` without an available network returns `400` `Unable to
automatically allocate a network for project {project_id}`. See [Nova
network requests], [Nova network policy], and [Nova network
auto-allocation].

In Gophercloud, set `servers.CreateOpts.Networks` to `"auto"`, `"none"`,
or a `[]servers.Network`.

## Key pair paging

From 2.35, `GET /os-keypairs` reads `limit` and `marker`. Key pairs are
sorted by name, and the page starts after the key pair named by
`marker`. A missing limit selects 1,000, and larger limits cap to 1,000.
When the page holds exactly `limit` key pairs, the response adds
`keypairs_links` with a `next` link that repeats the query with the last
name as `marker`. A `limit` that is not digits returns `400` with the
schema message, and an unknown marker, including an empty one, returns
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
quota with `403`. See the [Nova limits controller], [Nova limits view],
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
`400`. The response does not echo the tag, as Nova adds it only from
2.70. A tagged volume attachment to a `SHELVED_OFFLOADED` server returns
`400` `Tagged volume attachment is not supported for shelved-offloaded
instances.` As for create, an accepted tag has no visible effect. In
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
volume and interface attachment; and the quota class keys.
Gophercloud tests at `2.19` and `latest` list the versions, create a
server with a description, read `description` and `locked`, and create
and list a typed key pair. Gophercloud tests also manage and filter
server tags at 2.26, create servers with `auto` and `none` at 2.37,
including `auto` without a network, and page key pairs at 2.35. A
Gophercloud test reads the embedded flavor at 2.47, extracts the image ID
at 2.45, and attaches a tagged volume at 2.49. An
application test checks the hostname sanitization.

These checks follow Nova `441df858f0e2ac98f571143797c17c40e5bf21a4`. They
run against SandStack without a reference OpenStack deployment.

[Nova microversion history]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/rest_api_version_history.rst#L25-L646
[Nova key pair controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/keypairs.py#L35-L224
[Nova key pair schemas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/keypairs.py#L44-L86
[Nova key pair views]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/keypairs.py#L19-L74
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
[Nova attachment version check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L79-L89
[Nova attachment create]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L204-L222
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
