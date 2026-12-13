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

Microversions 2.4, 2.6, 2.8, 2.11, 2.12, and 2.14 change fixed IPs,
remote consoles, services, virtual interfaces, and evacuation, which
SandStack does not serve. 2.18 makes the project ID in the URL optional;
SandStack serves both URL forms at every microversion.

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

## Verification

Raw HTTP checks cover each change below and at its microversion: key pair
types, status codes, x509 import, and the `user_id` policy refusals; the
extended attributes, `delete_on_termination`, `locked`, `host_status`,
and `description` in show and detailed list for member and administrator
tokens; description validation in rename and rebuild; server group fields
and soft policies; the crash dump action and its conflicts; the `ip6`
filter; and the attachment to a `SHELVED_OFFLOADED` server. Gophercloud
tests at `2.19` and `latest` list the versions, create a server with a
description, read `description` and `locked`, and create and list a typed
key pair. An application test checks the hostname sanitization.

These checks follow Nova `441df858f0e2ac98f571143797c17c40e5bf21a4`. They
run against SandStack without a reference OpenStack deployment.

[Nova microversion history]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/rest_api_version_history.rst#L25-L186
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
