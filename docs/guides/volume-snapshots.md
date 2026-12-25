# Snapshots in the Block Storage sandbox

[Block Storage sandbox](volume.md)

[Create and provision an available volume](volume.md#create-and-provision-a-volume)
before creating a snapshot.

## Create and provision a volume snapshot

Use `snapshots.Create` for `POST /snapshots` on the project endpoint. Supply
the source volume ID as `volume_id`. The request can also include a name
and description. For an `available` volume, omit `force` or set it to
`false`. A `202` response contains a snapshot in `creating` status with
the source volume ID and size.
Use `snapshots.Get` for `GET /snapshots/{snapshot_id}` and
`snapshots.ListDetail` for `GET /snapshots/detail` to observe the outcome.
Both reads include the owning project ID and build progress. Progress is
`100%` after successful completion and `0%` while pending or after a
fixture failure.

Detail, name/description update, and deletion decode the snapshot ID in
the URL once. An equivalent encoded UUID targets the same snapshot;
double-encoded text retains its literal percent sequence and returns
`404`. JSON names and descriptions stay literal. See [URI equivalence]
and [URI decoding].

Use `snapshots.CreateOpts.Metadata` in Gophercloud v2.15.0 to set initial
metadata for either normal or forced snapshot creation. Each key has 1 to
255 characters from ASCII letters, digits, spaces, hyphens, underscores,
periods, colons, and slashes. Each value is a string of up to 255
characters and may be empty. Omit `metadata` or set that field to `{}`
or `null` in a raw request to start with an empty map. The snapshot keeps
its initial metadata through provisioning. See the [Cinder snapshot create schema],
[Cinder create metadata parameter type], and [Gophercloud snapshot create
options].

Take the snapshot ID from the create response and send `PUT` to one of the
SandStack controls with the dedicated admin token.

```sh
snapshot_url="http://127.0.0.1:8080/_sandstack/volume/snapshots/${snapshot_id}"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$snapshot_url/complete-create"
```

`complete-create` moves the snapshot to `available`. Use `fail-create`
instead to move it to `error`. The first call and repeats of the same
outcome return `204`. Requesting the other outcome after provisioning
finishes returns `409`. A [status
reset](volume-administration.md#volume-status-reset) does not finish it.
`complete-create` also returns `409` when a [managed
snapshot](volume-admin-refusals.md) cannot take its backend object, and
leaves the snapshot in `error`. The control URL decodes the snapshot ID once,
so escaping an unreserved character selects the same snapshot. A
double-escaped or unknown ID returns `404`. Missing, incorrect, or
repeated admin token headers receive `401`. Rejected controls preserve
the snapshot and its source volume.

With `SANDSTACK_COMPLETE_VOLUME_OPERATIONS=true`, a snapshot
[finishes without a control](../../README.md#held-states): the create response
says `creating` and the next read says `available`.

Use `snapshots.Delete` for `DELETE /snapshots/{snapshot_id}` once the
snapshot reaches `available` or `error`. The response is `202` and the
snapshot disappears from both reads. Deleting a snapshot in `creating`
status or a source volume with any dependent snapshot returns `400`.
[Reset the sandbox](reset.md) to discard the snapshots and restore the
seeded volume.

This scenario models the snapshot lifecycle in metadata. Use an available
snapshot to [create a new volume](volume-sources.md#create-a-volume-from-a-snapshot).

### Snapshot a volume in use

For a volume attached to a Nova server, set `Force: true` in Gophercloud
v2.15.0 `snapshots.CreateOpts`, or send the JSON boolean `force: true` in
the raw `snapshot` object. SandStack uses the Cinder v3.0 behavior. An
`in-use` source with `force` omitted or set to `false` returns `400`
`Invalid volume: Volume <volume_id> status must be available, but current
status is: in-use.` With `force: true`, a source in another state returns
the same message with `available, in-use`. A source that was never scheduled,
is in `maintenance`, is migrating, is in `error`, or is a replica is refused
before that, with its own message, such as `Invalid volume: The snapshot cannot
be created when the volume is in maintenance mode.` See the [Cinder snapshot
state check](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1112-L1144).
From microversion 3.66, an `in-use` source needs no flag; see [snapshots
of in-use volumes](volume-microversion-changes.md#snapshots-of-in-use-volumes).
See the [create snapshot reference], [Cinder snapshot force
handling], and [Cinder snapshot microversion].

The request returns `202` with a new snapshot in `creating`. Use the same
completion or failure controls as for an available source. These controls
apply to the snapshot. The source volume remains `in-use` and its Nova
attachment stays in place throughout the operation. See the [Gophercloud
snapshot create options].

## Discover snapshots with the default SDK list

Use `snapshots.List` in Gophercloud v2.15.0 for `GET /snapshots` on the
project endpoint. The basic list returns a `snapshots` array with each
snapshot's `id`, `created_at`, `updated_at`, `name`, `description`,
`volume_id`, `status`, `size`, and `metadata`. It omits the project and
progress extension fields returned by `ListDetail`. See
[Cinder snapshot summary view] and [Cinder snapshot detail extensions].

```go
pages, err := snapshots.List(client, snapshots.ListOpts{
    Status: "available",
    Limit: 1,
    Sort: "id:asc",
}).AllPages(ctx)
available, err := snapshots.ExtractSnapshots(pages)
created, err := volumes.Create(ctx, client, volumes.CreateOpts{
    SnapshotID: available[0].ID,
    Name: "from-discovered-snapshot",
}, nil).Extract()
```

Provision the new volume with the usual
[volume completion control](volume.md#create-and-provision-a-volume).
The source snapshot determines the inherited capacity and volume type, as
described in [volume sources](volume-sources.md#create-a-volume-from-a-snapshot).

Basic and detailed lists share the filter and pagination subset below.
Basic `snapshots_links` stay on `/snapshots` through every page. Each
project sees only its own snapshots, and a project with no matches receives
`{"snapshots":[]}`. An invalid token returns `401`; a valid unscoped token
returns `403`, or `400` under a project-qualified URL. This discovery flow follows Cinder
`60299d2ecc26cf864bb13a51f10cf3944fd549a0`, verified as the latest upstream
commit when added, at the implemented microversion `3.0`.

## Filter and page through the detailed snapshot list

`GET /snapshots/detail` lists snapshots in the token's project. Filter by
`name`, `status`, `volume_id`, or their combination. See
[source-volume selection](volume-snapshot-source-filter.md) to page
through snapshots from one volume before creating a derived volume.
The supplied fields must match the current
snapshot values exactly, so renames and provisioning outcomes affect the
next request. A raw `name=` matches a stored empty name. A list with no
matches returns `{"snapshots":[]}`. See the [snapshot list reference],
[Cinder snapshot list controller], [Cinder snapshot list query], and
[Cinder snapshot exact filters].

Both snapshot list forms default to creation time descending, with ID
descending for equal-time ties. Set `sort=created_at:desc` to request this
tuple explicitly, `sort=id:asc` for ascending ID order, or
[`sort=created_at:asc`](volume-snapshot-oldest.md) to choose the oldest
snapshot before creating a volume from it. Use `limit` and
`marker` to page forward. The marker
can identify any snapshot the request can read (any project's for an
administrator), including one outside the current filters. Pages start strictly after that snapshot in
the selected tuple order. An unknown or inaccessible marker returns
`404`. The default and maximum page size are 1,000. A raw `limit=0` returns
an empty page. See the [Cinder pagination parameters].

A nonempty page that fills its limit contains a `next` link in
`snapshots_links`, even if the page holds the final matching snapshot.
The link uses the last snapshot ID as the marker and preserves the page
size, filters, and sort. An omitted sort stays omitted in the link and
uses the same newest-first default on the next request. An empty follow-up
has no `next` link. In
Gophercloud v2.15.0, pass `Name`, `Status`, `Limit`, `Marker`, and `Sort` in
`snapshots.ListOpts` to `snapshots.List` or `snapshots.ListDetail`. Their
`AllPages` follows the links for the corresponding list mode. Other sort
keys, `offset`, and more filters are described in
[microversioned list filters](volume-list-filters.md). Repeated `volume_id` uses the
last value and survives page links unchanged; other keys follow
[repeated parameters](volume-list-filters.md#repeated-parameters).
Malformed values return `400`. Unknown filter keys follow
[microversioned list filters](volume-list-filters.md). See the [Cinder collection links] and
[Gophercloud snapshot list options].

This ordering is supported at API 3.0; see [Cinder snapshot sort parsing].
Name sorting from API 3.30 and offsets are described in
[microversioned list filters](volume-list-filters.md). Other and multiple keys follow the
[sort keys](volume-list-filters.md#sorting-and-offsets) rules. The creation-time default and ID tie follow
[Cinder snapshot default ordering] and [Cinder snapshot unique sort keys]
at `e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified as the latest
default-branch commit for this scenario. The summary and detailed views
retain their existing fields and project visibility rules.

## Fail the next snapshot detail read

Send `PUT` to
`/_sandstack/volume/snapshots/{snapshot_id}/unavailable-detail` with
`X-SandStack-Admin-Token`. The control returns `204` and schedules one
failure for that snapshot. Repeating `PUT` keeps one failure scheduled.
The next authorized `snapshots.Get` returns `503` with the Cinder
`serviceUnavailable` fault, code `503`, and message
`Snapshot details are temporarily unavailable.`. See [Cinder WSGI fault].

Retry with the same Gophercloud client to read the current snapshot.
For a poller scenario, arm the failure while the snapshot is `creating`,
complete its creation, then observe one `503` followed by `available`
and `100%` progress. Arming and consuming the failure do not change
snapshot fields or timestamps.

Basic and detailed lists, dedicated metadata reads, updates, completion
controls, and snapshot-backed volume creation leave the failure pending.
An invalid token returns `401`, an unscoped token is refused as on any read, and a
different project's token receives `404` before consuming the failure.
Volume detail failures and snapshot detail failures are independent.

Send `DELETE` to the control URL to cancel the pending failure with `204`.
Both control methods return `404` for a missing snapshot and `401` for
missing or invalid administrator credentials. Successful snapshot deletion
and [sandbox reset](reset.md) clear pending failures. Deleting a snapshot that
is not `available` or `error`, or that belongs to a group snapshot, returns
`400` `Invalid snapshot: Snapshot status must be available or error and must
not be part of a group.` A successful volume
transfer keeps failures on its transferred snapshots: the former owner gets
`404`, and the new owner's first authorized detail read consumes the failure.

This is a SandStack response control. Its normal detail fields and generic
Cinder fault envelope follow Cinder
`60299d2ecc26cf864bb13a51f10cf3944fd549a0`, verified as the latest upstream
commit when this scenario was added, at microversion `3.0`. See
[Cinder snapshot show controller] and [Cinder snapshot project lookup].

## Update a snapshot name or description

Send `PUT /snapshots/{snapshot_id}` on the project endpoint with a
`snapshot` object containing `name`, `description`, or both. Omitting a
field preserves its value. An empty object returns `400`. Each string
must be at most 255 characters before SandStack trims surrounding
whitespace. An explicit empty string writes `""`, while JSON `null`
clears the field to `null`. `description` and `display_description` accept
printable characters and one trailing newline; a control character or a
character outside the Basic Multilingual Plane returns `400`. See the
[update snapshot reference],
[Cinder snapshot update schema], and [Cinder snapshot update controller].

In Gophercloud v2.15.0, pass `snapshots.UpdateOpts` to `snapshots.Update`.
Use a nil field pointer to omit the field or a pointer to an empty string
to write `""`. Use a raw request to send JSON `null`. This update works
for snapshots in `creating`, `available`, or `error` and preserves their
status, source volume ID, and size. See the [Gophercloud snapshot update options].

The `200` response shows the new name or description with the previous
`updated_at` value. Read the snapshot again to observe the persisted
timestamp, as Cinder returns the saved snapshot without reloading it.
See the [Cinder snapshot save implementation].

## Read and replace snapshot metadata

Use `GET /snapshots/{snapshot_id}/metadata` on the project endpoint to
read the metadata map. `PUT` to the same path replaces the entire map.
Both return `200` with a `metadata` object. Send `{"metadata":{}}` in a
raw `PUT` to clear all entries. A snapshot absent from the token's
project returns `404`. See the [read snapshot metadata reference],
[replace snapshot metadata reference], and [Cinder snapshot metadata controller].

GET, PUT, and POST decode the snapshot ID in the URL once. Equivalent
encoded UUIDs address the same map; double-encoded IDs retain their
literal percent sequence and return `404`. JSON keys and values stay
literal. The request may carry top-level keys other than `metadata`.
See the URI rules below.

Keys accept 1 to 255 characters from ASCII letters, digits, spaces,
hyphens, underscores, periods, and colons. Values must be strings of at
most 255 characters and may be empty. A malformed payload or JSON `null`
returns `400`.
See the [Cinder snapshot metadata schema].

In Gophercloud v2.15.0, pass a nonempty `Metadata` map in
`snapshots.UpdateMetadataOpts` to `snapshots.UpdateMetadata`. The SDK
omits an empty map, so use a raw request to clear it. Use
`ServiceClient.Get` to read the metadata collection. Snapshot detail and
detailed list responses also include the updated metadata. Replacing the
metadata preserves snapshot status and `updated_at` in the fixture.
See the [Gophercloud snapshot
metadata options].

### Merge snapshot metadata

Send `POST /snapshots/{snapshot_id}/metadata` with a `metadata` object to
add or overwrite the supplied keys. The `200` response contains the
complete metadata map. Omitted keys keep their values, including keys
with slashes set when the snapshot was created. Incoming keys and values
follow the same validation as `PUT`. An empty object in `metadata` is a
no-op. The fixture preserves snapshot status and `updated_at`. See the
[merge snapshot metadata reference], [Cinder snapshot metadata controller],
and [Cinder snapshot metadata service].

In Gophercloud v2.15.0, use `ServiceClient.Post` with `200` in `OkCodes`.
The SDK's `snapshots.UpdateMetadata` sends `PUT` for full replacement.

```go
body := map[string]map[string]string{
    "metadata": {"environment": "test"},
}
var result struct {
    Metadata map[string]string `json:"metadata"`
}
_, err := client.Post(ctx, client.ServiceURL("snapshots", snapshotID, "metadata"),
    body, &result, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
```

### Manage a single snapshot metadata key

Use `GET /snapshots/{snapshot_id}/metadata/{key}` to read one key. The
`200` response is `{"meta":{"<key>":"<value>"}}`. `PUT` to the same path
with `{"meta":{"<key>":"<value>"}}` adds the key or changes its value and
echoes the request's `meta` object. Other keys keep their values,
including keys with slashes set when the snapshot was created. `DELETE`
removes the key and returns `200` with an empty body. See the [show
snapshot metadata key reference], [update snapshot metadata key
reference], [delete snapshot metadata key reference], and [Cinder
snapshot metadata key controller].

The `meta` object must contain exactly one key that follows the snapshot
metadata key and value rules above. Other top-level fields are ignored,
as in Cinder's schema. An empty or multi-key `meta`, a missing `meta`,
and invalid keys or values return `400`. A body key that differs from the
URL key returns `400` with `Request body and URI mismatch`. See the
[Cinder snapshot metadata key schema].

A missing key returns `404` with `Snapshot {snapshot_id} has no metadata
with key {key}.` for `GET` and `DELETE`. A snapshot absent from the
token's project returns `404` with `Snapshot {snapshot_id} could not be
found.` See the [Cinder snapshot metadata not-found errors]. The URL key
is decoded once and cannot contain `/`. These operations preserve
snapshot status and `updated_at` in the fixture.

Gophercloud v2.15.0 has no helper for single metadata keys. Use
`ServiceClient.Get`, `ServiceClient.Put`, and `ServiceClient.Delete` with
`ServiceURL("snapshots", snapshotID, "metadata", key)` and `200` in
`OkCodes` for `PUT` and `DELETE`.

## Snapshot fields by microversion

Requests at Block Storage microversion 3.14 or later receive
`group_snapshot_id` in the snapshot detail view. It names the [group
snapshot](volume-groups.md#group-snapshots-314) a snapshot belongs to, or
is `null`. At 3.41 or later the detail
view also contains `user_id`, the ID of the user whose token created the
snapshot. Snapshots that Nova creates for a
[volume-backed server image](compute-snapshots.md#volume-backed-servers) record the user who requested
the image. Accepting a [volume transfer](volume-transfers.md) moves the
volume's snapshots to the accepting user as well as the new project.
See the [Cinder snapshot v3 view], [Cinder snapshot creation fields],
and [Cinder transfer snapshot ownership].

The detail view is used by the create (`202`), show, update, and
detailed list responses. The basic `GET /snapshots` list keeps the
summary fields at every microversion. Below 3.14, responses contain
neither field, and below 3.41 they omit `user_id`. These fields appear
only when the request selects their [microversion](volume.md#microversions).

In Gophercloud v2.15.0, set `ServiceClient.Microversion` and read
`snapshots.Snapshot.UserID` from `snapshots.Create`, `snapshots.Get`,
`snapshots.Update`, or `snapshots.ListDetail`. The SDK decodes a `null`
`group_snapshot_id` and an omitted one both as an empty
`GroupSnapshotID`; use a raw request to tell them apart. See the
[Gophercloud snapshot result].

## Verification

Default-order SDK tests compare summary and detailed pages with reverse
known creation order, explicit creation sort, and explicit ID sort. They
retain each view's field set and leave a pending snapshot detail failure
for one failed GET followed by an unchanged retry. Raw HTTP checks verify
omitted-sort links and excluded-filter tuple markers for both list forms.
Application tests inject equal timestamps and nonmonotonic IDs to verify
ties, strict markers, project bounds and metadata snapshot isolation.
These are source-backed checks against SandStack; no reference Cinder
deployment was run for the default-order scenario.

Encoded completion-control tests drive both outcomes through SandStack
and observe the entire snapshot and source volume through Gophercloud.
They check same-outcome retries, opposite-outcome conflicts, admin guards,
and double-escaped IDs. Completion leaves a pending detail outage intact:
the next SDK detail read fails once, then exposes the completed state.
These checks exercise SandStack's own controls without a reference
OpenStack deployment.

Run `go test ./...` to exercise snapshot operations through Gophercloud.
The snapshot tests exercise both provisioning outcomes and verify that
deleting a dependent snapshot releases its source volume for deletion.
The snapshot update tests check partial changes, preserved source state,
and the timestamp returned by later reads. The HTTP tests use the
[create snapshot reference], [snapshot details reference],
[snapshot list reference], and [delete snapshot reference].
The basic discovery tests follow paginated `snapshots.List` results through
Gophercloud into snapshot-backed volume creation. Raw HTTP checks assert
the base fields, extension omission, basic pagination links, filters,
empty arrays, authentication, and project isolation. These tests run against
SandStack; no reference OpenStack deployment was observed for this flow.
Snapshot outage tests use Gophercloud to observe creation progress across
one failed detail read and verify that lists, metadata, and restored volume
creation leave it pending. HTTP checks cover the fault body, authorization,
control operations, and reset. Application tests cover concurrent consumption,
deletion, and ownership transfer.

Encoded-path regressions exercise snapshot detail, update, provisioning,
and deletion through Gophercloud and raw HTTP. They check literal names
and descriptions, preserved source state, creating-state deletion
rejection, update validation, authorization, double encoding, and pending
detail failures. These checks follow Cinder
`e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified as the latest upstream
commit when added. They run against SandStack without a reference
OpenStack deployment. See the [Cinder snapshot delete controller] and
[Cinder snapshot delete checks].

Metadata path regressions use `snapshots.UpdateMetadata` and real
Gophercloud `ServiceClient` requests for encoded IDs. They check merge
and replacement, retained initial keys, literal values, validation,
authorization, double encoding, stable snapshot state and timestamps,
and detail-failure independence. These checks follow Cinder
`e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified as the latest upstream
commit when added. They run against SandStack without a reference
OpenStack deployment.

Single-key metadata tests read, add, change, and delete keys through
Gophercloud's `ServiceClient` and compare the collection and the full
`snapshots.Get` result with a baseline. Raw HTTP checks cover the `meta`
response shape, empty `DELETE` bodies, URI mismatch, ignored extra
envelope fields, key and value validation, and missing keys and
snapshots. Application tests check that deletion leaves other keys,
state, and earlier list results unchanged. These checks follow Cinder
`e44a02bac805e89eacaf0cf0c0837396c1d94f75`, verified as the latest
upstream commit when added. They run against SandStack without a
reference OpenStack deployment.

Microversion field tests create, show, update, and list snapshots
through Gophercloud at 3.0, 3.40, 3.41, and `latest` and compare the
decoded `UserID` with the token's user. A Gophercloud test reads the
snapshot behind a volume-backed Nova server image at 3.41. Raw HTTP
checks compare the create, show, update, detailed list, and basic list
bodies at 3.0, 3.13, 3.14, 3.40, 3.41, and `latest`, checking that each
field is present only at its microversion and that `group_snapshot_id`
is `null` outside a group snapshot. Application tests cover the stored user for direct and
Nova-created snapshots and after transfer acceptance. These checks
follow Cinder `e44a02bac805e89eacaf0cf0c0837396c1d94f75`, verified as
the latest upstream commit when added. They run against SandStack
without a reference OpenStack deployment.

[Cinder snapshot v3 view]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/snapshots.py#L23-L37
[Cinder snapshot creation fields]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L1030-L1044
[Cinder transfer snapshot ownership]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L7018-L7034
[Gophercloud snapshot result]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/snapshots/results.go#L12-L54
[Cinder pagination parameters]: https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/api/common.py#L63-L116
[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Cinder snapshot delete controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/snapshots.py#L67-L77
[Cinder snapshot delete checks]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/volume/api.py#L1228-L1260
[Cinder collection links]: https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/api/common.py#L297-L340
[create snapshot reference]: https://docs.openstack.org/api-ref/block-storage/v3/#create-a-snapshot
[Cinder snapshot create schema]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/schemas/snapshots.py#L22-L42
[Cinder create metadata parameter type]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/validation/parameter_types.py#L150-L202
[Cinder snapshot force handling]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/snapshots.py#L194-L220
[Cinder snapshot microversion]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/microversions.py#L172
[Gophercloud snapshot create options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/snapshots/requests.go#L12-L37
[update snapshot reference]: https://docs.openstack.org/api-ref/block-storage/v3/#update-a-snapshot
[Cinder snapshot update schema]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/schemas/snapshots.py#L45-L68
[Cinder snapshot update controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/snapshots.py#L235-L260
[Cinder snapshot save implementation]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/objects/snapshot.py#L191-L221
[read snapshot metadata reference]: https://docs.openstack.org/api-ref/block-storage/v3/#show-a-snapshot-s-metadata
[replace snapshot metadata reference]: https://docs.openstack.org/api-ref/block-storage/v3/#update-a-snapshot-s-metadata
[merge snapshot metadata reference]: https://docs.openstack.org/api-ref/block-storage/v3/#create-a-snapshot-s-metadata
[Cinder snapshot metadata controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/snapshot_metadata.py#L35-L101
[Cinder snapshot metadata schema]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/schemas/snapshot_metadata.py#L15-L53
[Cinder snapshot metadata service]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/volume/api.py#L1394-L1423
[Gophercloud snapshot metadata options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/snapshots/requests.go#L177-L208
[Gophercloud snapshot update options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/snapshots/requests.go#L149-L170
[snapshot details reference]: https://docs.openstack.org/api-ref/block-storage/v3/#show-a-snapshot-s-details
[snapshot list reference]: https://docs.openstack.org/api-ref/block-storage/v3/#list-snapshots-and-details
[Cinder snapshot list controller]: https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/api/v3/snapshots.py#L122-L181
[Cinder snapshot summary view]: https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/api/views/snapshots.py#L28-L62
[Cinder snapshot detail extensions]: https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/api/contrib/extended_snapshot_attributes.py#L22-L43
[Cinder snapshot list query]: https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/db/api.py#L4023-L4082
[Cinder snapshot exact filters]: https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/db/api.py#L3917-L3929
[Cinder snapshot show controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/snapshots.py#L57-L65
[Cinder snapshot project lookup]: https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/db/api.py#L3782-L3801
[Cinder WSGI fault]: https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/api/openstack/wsgi.py#L1310-L1340
[Gophercloud snapshot list options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/snapshots/requests.go#L72-L130
[delete snapshot reference]: https://docs.openstack.org/api-ref/block-storage/v3/#delete-a-snapshot
[Cinder snapshot default ordering]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L4025-L4075
[Cinder snapshot unique sort keys]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3158-L3229
[Cinder snapshot sort parsing]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/snapshots.py#L122-L159
[show snapshot metadata key reference]: https://docs.openstack.org/api-ref/block-storage/v3/#show-a-snapshot-s-metadata-for-a-specific-key
[update snapshot metadata key reference]: https://docs.openstack.org/api-ref/block-storage/v3/#update-a-snapshot-s-metadata-for-a-specific-key
[delete snapshot metadata key reference]: https://docs.openstack.org/api-ref/block-storage/v3/#delete-a-snapshot-s-metadata
[Cinder snapshot metadata key controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/snapshot_metadata.py#L61-L136
[Cinder snapshot metadata key schema]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/snapshot_metadata.py#L15-L51
[Cinder snapshot metadata not-found errors]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L361-L363
