# Transfer a volume

[Block Storage sandbox](volume.md)

Use the project token and endpoint from the [Block Storage
sandbox](volume.md). Transfers live under `/os-volume-transfer` on the
same `block-storage` endpoint, which is the path Gophercloud v2.15.0's
`transfers` package calls. `/volume-transfers` is Cinder's newer resource
over the same transfers, with the same show, list, accept, and cancel
behavior; it differs only in creation, and its responses still link to
`/os-volume-transfer`. See the [Cinder transfer controller] and [Gophercloud transfer URLs].

Transfer detail, cancellation, and acceptance decode the transfer ID in
the URL once. Equivalent encoded UUIDs address the same transfer;
double-encoded IDs retain their literal percent sequence and return
`404`. Names and acceptance keys in JSON stay literal. Percent-encoding
part of an acceptance key does not produce the original key. See
[URI equivalence] and [URI decoding].

A transfer hands a volume from the project that created the transfer to
the project whose token accepts it. Create an [additional
fixture](identity.md#additional-identities) to accept with another project.
The accepting project becomes the owner of the volume and its snapshots.
Cinder does not reject a transfer accepted by the project that created
it, and SandStack accepts it too, leaving the owner unchanged. See the
[Cinder transfer acceptance] and [Block Storage projects](volume.md#projects).

## Create a transfer

Use `transfers.Create` with `transfers.CreateOpts{VolumeID: volumeID}`.
It sends `POST /os-volume-transfer` with a `transfer` object. The object
needs `volume_id` and accepts an optional `name`. The name may be `null`
or a string that has 1 to 255 characters once surrounding whitespace is
trimmed. SandStack stores the trimmed name. Any other field returns `400`,
including `no_snapshots` on `/os-volume-transfer` at every version and on
`/volume-transfers` below 3.55. See the [Cinder transfer schema] and
[Cinder name format]. From 3.55, `no_snapshots` on `/volume-transfers`
leaves the volume's snapshots behind, and the create response and
details add fields at 3.55 and 3.57. See [transfers without
snapshots](volume-microversion-changes.md#transfers-without-snapshots)
and [transfer history
fields](volume-microversion-changes.md#transfer-history-fields).

The response is `202` with a `transfer` object that contains `id`,
`created_at`, `name`, `volume_id`, `auth_key`, and `self` and `bookmark`
links. The `auth_key` is 16 lowercase hexadecimal characters. Only the
create response contains it. The volume moves to `awaiting-transfer` and
its `updated_at` changes. See the [Cinder transfer views] and [Cinder
transfer creation].

| Request | Result |
| --- | --- |
| `available` volume whose snapshots are all `available` | `202` |
| Volume in any other status, including a volume already in a transfer | `400` with `Invalid volume: status must be available` |
| Volume with a snapshot that is not `available` | `400` with `Invalid snapshot: snapshot: <snapshot_id> status must be available` |
| Unknown volume | `404` with `Volume <volume_id> could not be found.` |

While a volume is `awaiting-transfer`, it cannot be deleted, attached,
extended, retyped, cloned, snapshotted, backed up, or used as a restore
target. Cinder delete returns `400`. Nova attach returns `409`, as it
does for other volume states that cannot be attached. The volume fault
control also returns `409`. Name, description, metadata, and bootable
updates still apply, as Cinder blocks them only in maintenance. See the
[Cinder volume delete conditions].

## Read and list transfers

Use `transfers.Get` for `GET /os-volume-transfer/{transfer_id}`. The
detail contains `id`, `created_at`, `name`, `volume_id`, and `links`,
without `auth_key`. Use `transfers.List` for
`GET /os-volume-transfer/detail` to list the same details. `GET
/os-volume-transfer` lists summaries with `id`, `volume_id`, `name`, and
`links`. Both lists contain the token's project's transfers. Below
microversion 3.59, and on `/os-volume-transfer` at every version, they
are in ascending `created_at` order, then by ID. An unknown transfer
returns `404` with `Transfer <transfer_id> could not be found.` Cinder
reads a transfer only through the project that owns its volume, so the
accepting project also receives `404` before it accepts. See the [Cinder
transfer reads] and the [Cinder transfer lookup].
An administrator lists every project's transfers with `all_tenants` set to a
true value, and `project_id` then filters by the volume's project. Other
callers' `all_tenants` is ignored. An administrator also reads and cancels
other projects' transfers. See the [Cinder transfer
service](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/transfer/api.py#L85-L104).

The `/os-volume-transfer` lists at every version, and the
`/volume-transfers` lists below 3.59, include `transfers_links` only
when they hold at least 1000 transfers. Cinder passes every query
parameter except `all_tenants` to the database as an exact filter, with
`name` matching the transfer name, and without `all_tenants` replaces
`project_id` with the token's project. `id`, `volume_id`, `name`, and
`source_project_id` select matching transfers. `destination_project_id`, `expires_at`, `updated_at`, and `deleted_at`
return an empty list, because they are unset on a pending transfer.
SandStack ignores filters on the other transfer columns, such as
`accepted`. A key that is not a transfer column, including `limit`,
`offset`, `marker`, and `sort`, returns an empty list. `limit` and
`offset` are still validated afterwards: a non-integer `limit` returns
`400` `limit param must be an integer`, and an invalid `offset` returns
the same messages as the volume list. Pass `nil` or empty
`transfers.ListOpts` in Gophercloud to list every transfer. From 3.59
the `/volume-transfers` lists take sort and paging parameters; see
[transfer list
paging](volume-microversion-changes.md#transfer-list-paging). Show,
delete, and accept ignore query parameters. See the [Cinder transfer
list](https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_transfer.py#L33-L67)
and the [Cinder transfer
filters](https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L6796-L6810).

## Accept a transfer

Use `transfers.Accept` with `transfers.AcceptOpts{AuthKey: authKey}`. It
sends `POST /os-volume-transfer/{transfer_id}/accept` with an `accept`
object. The object needs `auth_key` and accepts no other field. A JSON
integer is compared by its decimal text, as Cinder does. See the [Cinder
transfer schema].

| Request | Result |
| --- | --- |
| Matching `auth_key` | `202` with the transfer summary |
| Missing, `null`, or non-string, non-integer `auth_key`, or an extra field | `400` |
| The volume's type is private and hidden from the accepting member | `404` with `Volume type <type_id> could not be found.` |
| Wrong `auth_key` | `400` with `Invalid auth key: Attempt to transfer <transfer_id> with invalid auth key.` |
| A snapshot of the volume is not `available` | `400` with `Invalid snapshot: Transfer <transfer_id>: Snapshot <snapshot_id> is not in the expected available state.` |
| An admin [reset](volume-administration.md) the volume to `maintenance` | `400` with `Invalid volume: The volume cannot accept transfer in maintenance mode.` |
| An admin reset the volume to another status | `400` with `Invalid volume: Transfer <transfer_id>: Volume id <volume_id> expected in awaiting-transfer state.` |
| Unknown, cancelled, or accepted transfer | `404` with `Transfer <transfer_id> could not be found.` |

Any project that has the transfer ID and `auth_key` can accept. The `202`
response contains a `transfer` object with `id`, `volume_id`, `name`, and
`links`, linked under the accepting project. The volume returns to
`available`, its `updated_at` changes, and its project and `user_id`
become the accepting token's project and user. Each snapshot of the volume
moves to the accepting project and its `updated_at` changes. Backups stay
with the project that created them, as Cinder's acceptance does not
change them. Afterwards the accepting project can read and manage the
volume and snapshots, and the previous owner receives `404` for them. The
transfer is removed from reads and lists. See the [Cinder transfer
acceptance] and [Cinder transfer record acceptance].

A volume can gain a snapshot that is not `available` while it waits, for
example when a backup of an existing snapshot starts. Cinder then rolls
the acceptance back. SandStack checks the snapshots before it changes
anything, reports the snapshot with the lowest ID, and keeps the volume in
`awaiting-transfer` with a new `updated_at`. A rejected accept leaves the
volume in `awaiting-transfer` and the transfer in place. See the [Cinder
transfer rollback].

The volume status is checked after the acceptance key and quota. See the
[Cinder maintenance check] and [Cinder acceptance condition].

Acceptance reserves quota for the volume's type as the accepting project,
so a member without access to a private type cannot accept
([quota type options](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/quota.py#L816-L842)).
The volume stays in `awaiting-transfer`.

## Cancel a transfer

Use `transfers.Delete` for `DELETE /os-volume-transfer/{transfer_id}`.
The request body must be empty. The response is `202` with an empty body.
The volume returns to `available` and the transfer can no longer be read
or accepted. An unknown transfer returns `404`. See the [Cinder transfer
reads] and [Cinder transfer record deletion].

[Reset the sandbox](reset.md) to discard all transfers and restore the
fixture volume.

## Encrypted volumes

`/os-volume-transfer` at every version, and `/volume-transfers` below 3.70,
return `400` `Invalid volume: transferring encrypted volume is not
supported` for an [encrypted
volume](volume-administration.md#encrypted-volumes). From 3.70,
`/volume-transfers` transfers it with its snapshots, and returns `400`
`Invalid volume: transferring an encrypted volume without its snapshots is
not supported` with `no_snapshots`. See the [Cinder transfer resource] and
[Cinder encrypted transfer].

A volume in a [consistency group](volume-groups.md#consistency-groups) can be
transferred. Cinder's check reads the volume's `consistencygroup_id` column,
which its groups leave unset. See the [Cinder consistency group check].

[Cinder consistency group check]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/transfer/api.py#L251-L254

## Verification

The application tests cover the volume and snapshot state rules, the
`awaiting-transfer` interactions with other volume operations, auth key
checks, acceptance by the same and another project, the snapshot and
backup ownership after acceptance, cancellation, and reset. The tests
inject the auth key generator. One Gophercloud test creates, reads,
lists, accepts, and cancels transfers with separate sessions of the
primary project. Another accepts a transfer with an additional fixture
project and checks that the volume and snapshot move. Raw HTTP tests
check request validation, the create, detail, and summary fields, links,
the exact error messages, the `202` responses, the cross-project `404`
responses before and after acceptance, and reset.

Encoded-path regressions use real donor and receiver projects through
Gophercloud and raw HTTP. They check cancellation, acceptance and volume
ownership, canonical links, literal names and acceptance keys,
authorization, double encoding, and detail-control behavior when ownership
changes. These checks follow Cinder
`e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified as the latest upstream
commit when added. They run against SandStack without a reference
OpenStack deployment.

[Cinder transfer controller]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/contrib/volume_transfer.py#L148-L164
[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Cinder transfer reads]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/volume_transfer.py#L42-L145
[Cinder transfer schema]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/schemas/volume_transfer.py#L23-L58
[Cinder name format]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/validation/validators.py#L150-L163
[Cinder transfer views]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/views/transfers.py#L39-L98
[Cinder transfer creation]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/transfer/api.py#L131-L197
[Cinder transfer acceptance]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/transfer/api.py#L235-L351
[Cinder transfer record acceptance]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L6997-L7061
[Cinder transfer lookup]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L6768-L6787
[Cinder transfer rollback]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/db/api.py#L6960-L7048
[Cinder transfer record deletion]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/db/api.py#L6929-L6957
[Cinder volume delete conditions]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/volume/api.py#L476-L518
[Gophercloud transfer URLs]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/transfers/urls.go#L1-L23
[Cinder maintenance check]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L936-L954
[Cinder acceptance condition]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L7002-L7019
[Cinder transfer resource]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volume_transfer.py#L81-L113
[Cinder encrypted transfer]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/transfer/api.py#L128-L150
