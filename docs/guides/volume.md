# Block Storage sandbox

Use the Block Storage sandbox to test a client that discovers a volume and
handles a storage error. Authenticate with the [Identity fixture](identity.md).
Gophercloud's `NewBlockStorageV3` selects the public `block-storage` endpoint
in `RegionOne`. The catalog endpoint is `/volume/v3`.

Use `volumes.List` for `GET /volumes/detail` and `volumes.Get` for
`GET /volumes/{volume_id}` on that endpoint. Use the project's `X-Auth-Token`.
`GET /volumes` lists the same volumes with only `id`, `name`, and
`links`, and accepts the detailed list's filters, sorting, and
pagination. Its `next` link points at `/volumes`. See the [Cinder volume
summary view](https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/volumes.py#L29-L49).

Only list requests read query parameters. Show, update, delete, action,
and metadata requests ignore unknown query parameters, as Cinder does.
The sandbox starts with an unattached `fixture-volume` of 1 GiB and uses
baseline Cinder v3 metadata.

See [Cinder response request IDs](volume-request-ids.md) to distinguish a
detail read, an injected failure, and an explicit retry.

Volume detail, name/description update, and deletion decode the volume ID
in the URL once. An equivalent encoded UUID targets the same volume;
double-encoded text keeps its literal percent sequence and returns `404`.
Names and descriptions in JSON remain literal. Detail links use the
canonical volume ID. See [URI equivalence] and [URI decoding].

Volume actions also decode their volume ID URL segment once. This applies
to extension, bootable and read-only flags, retyping, image upload, and
image metadata reads. Equivalent encoded IDs use the same status and
attachment checks; double-encoded IDs return `404`. JSON type references
and image names stay literal. See the [Cinder volume action controllers]
and [Cinder image metadata action].

## First steps

With the [`openstack` CLI set up](../../README.md#use-the-openstack-cli),
create a volume. It stays `creating` until a control finishes it, unless
SandStack runs with
[`SANDSTACK_COMPLETE_VOLUME_OPERATIONS=true`](../../README.md#held-states):

```sh
VOLUME=$(openstack volume create --size 1 demo -f value -c id)
CONTROL=http://127.0.0.1:8080/_sandstack/volume
curl --fail -X PUT -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$CONTROL/volumes/$VOLUME/complete-create"
openstack volume show demo -c status
```

Fail a [snapshot](volume-snapshots.md) of it:

```sh
SNAPSHOT=$(openstack volume snapshot create --volume demo demo-snapshot -f value -c id)
curl --fail -X PUT -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" "$CONTROL/snapshots/$SNAPSHOT/fail-create"
openstack volume snapshot show demo-snapshot -c status
```

Delete the snapshot before the volume:

```sh
openstack volume snapshot delete demo-snapshot
openstack volume delete demo
```

## Projects

The project ID in a project-qualified URL is decoded once before it is
compared with the token's project. An equivalent encoded project ID
addresses the same project. A different or double-encoded project ID
returns `400`. SandStack runs authentication, project scope, and version
checks before that comparison. Every route is also served without the
project ID segment, as described in [paths without a project
ID](volume-microversion-changes.md#paths-without-a-project-id).
See the [Cinder URL project check] and the URI rules above.

Every volume, snapshot, backup, and transfer belongs to the project that
created it, and a volume records the creating user as `user_id`. The
fixture volume belongs to the primary [Identity fixture](identity.md)
project. An [additional fixture](identity.md#additional-identities) project
can create and manage its own Block Storage resources with its own token
and endpoint. Volume types and the `nova` availability zone are shared by
all projects, as Cinder's volume types are public by default. See the
[Cinder volume type visibility].

Cinder looks up volumes, snapshots, and backups with a project filter for
a non-admin token, so another project's resource is not found. SandStack
returns the same `404` for reads, updates, actions, and deletes of another
project's volume, snapshot, or backup, and for creates that name it as a
source. Lists cover the token's project; see [marker
scope](volume-list-filters.md#filters-that-name-no-column). See
the [Cinder project filter], [Cinder volume lookup], [Cinder snapshot
lookup], [Cinder backup lookup], and [Cinder volume list scope].

Each route also checks Cinder's default policy rule against the token's
roles. A reader can read but not change resources. See [Block Storage
policy](volume-policy.md).

An admin token in its own project reaches other projects' volumes, snapshots,
backups, attachments, and transfers by ID, including as sources of creates,
backups, and restores. New volumes, snapshots, backups, and the images a
volume is uploaded to belong to the caller's project. Attachments and
transfers belong to the volume's project. See the [Cinder query scope].

[Cinder query scope]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L338-L371

A [transfer](volume-transfers.md) moves a volume and its snapshots to
another project. Any project creates volumes from the Glance images it
can see, including images other projects share with it, and uploads its
volumes to images it owns. See [Image visibility across
projects](image.md#image-visibility-across-projects). Each project
boots servers from and attaches its own volumes. See [Compute
projects](compute.md#projects). Each project [reads its own limits and
usage](volume-limits.md) and its [quota set](volume-limits.md#quota-sets).
Creates beyond a quota limit return `413`, and an admin token can
[change a quota set](volume-limits.md#change-a-quota-set). An admin token
also [manages volume types and lists every project](volume-administration.md).
From microversion 3.12, [summarize the project's volumes](volume-summary.md).
An admin token [reads the backend's pools, capabilities, hosts,
and services](volume-backend.md).

## Microversions

SandStack advertises Block Storage API microversions **3.0** to **3.71**
and negotiates them as Cinder does. Gophercloud sends the version from
`ServiceClient.Microversion` in `OpenStack-API-Version: volume X.Y`. A
request without that header is served at 3.0, and `volume latest` selects
3.71. Cinder reads the first comma-separated entry that contains
`volume` and ignores the legacy `X-OpenStack-Volume-API-Version` header.

| Request header | Status | Fault message |
| --- | --- | --- |
| Absent, `volume 3.0` to `volume 3.71`, or `volume latest` | Normal | None |
| `volume X.Y` outside 3.0 to 3.71 | `406` `computeFault` | `Version X.Y is not supported by the API. Minimum is 3.0 and maximum is 3.71.` |
| `volume` with a value that is not `MajorNum.MinorNum` | `400` `badRequest` | `API Version String ... is of invalid format. Must be of format MajorNum.MinorNum.` |
| Present without a `volume` entry | `400` `badRequest` | WebOb's generic bad-request explanation |
| A `volume` entry without exactly one version | `500` `computeFault` | WebOb's generic server-error explanation |

Successful responses and later faults carry `OpenStack-API-Version` with
the negotiated version and `Vary: OpenStack-API-Version`. A `406` echoes
the requested version in the same headers unless it contains `1.0` or
`2.0`; the `400` and `500` negotiation faults carry neither header.
Authentication and project scope are checked first, and the URL project
comparison follows negotiation. A mismatch returns `400` `badRequest` with
`Malformed request url`. As in Cinder, a missing controller method, an
unknown action name, and a malformed JSON body are reported before it.

These rules follow Cinder `e44a02bac805e89eacaf0cf0c0837396c1d94f75`,
verified as the latest upstream commit when added. See the [Cinder
microversion header parsing], [Cinder version format], [Cinder version
faults], [Cinder negotiation faults], [Cinder version response headers],
[Cinder fault version headers], and [Cinder fault wrapper]. The generic
messages come from [WebOb 1.8.11 exceptions] and [WebOb 1.8.11 server
errors]. WebOb joins the words of each default explanation with single
spaces when its [exception module] loads, so these messages have no line
breaks.

### Discover the microversion range

`GET /volume/` lists the Block Storage API versions without
authentication and returns `300`. `GET /volume/v3/` returns `200` with
the same body for any valid token, including an unscoped one, and `401`
without one. Both paths also answer without the trailing slash and
negotiate `OpenStack-API-Version` like the other operations. The body
has one `versions` entry:

| Field | Value |
| --- | --- |
| `id` | `v3.0` |
| `status` | `CURRENT` |
| `version` | `3.71`, the advertised maximum |
| `min_version` | `3.0` |
| `updated` | `2023-08-31T00:00:00Z`, Cinder's constant at the baseline |
| `links` | A `describedby` link to `https://docs.openstack.org/` and a `self` link to the `/volume/v3/` endpoint |
| `media-types` | `application/json` with type `application/vnd.openstack.volume+json;version=3` |

The `self` link uses the configured public URL, or the request host
otherwise, as the catalog does. The catalog endpoint
serves this document, so Gophercloud v2.15.0's
`utils.GetSupportedMicroversions` and `utils.RequireMicroversion` accept
the Block Storage client. `/volume/v3/{project_id}` is not a version
document; pass `utils.BaseVersionedEndpoint(client.Endpoint)` as the
`Endpoint` of a copy of a client that uses it. `utils.GetServiceVersions` reads the unversioned `/volume/`
document. See the [Cinder version routes], [Cinder versions controller],
[Cinder version view], and [Gophercloud version discovery].

`apiversions.List` reads the same document. Cinder removed version 2, so
`openstack.NewBlockStorageV2` returns `gophercloud.ErrEndpointNotFound`, and
the Gophercloud `blockstorage/v2` packages have no endpoint of their own.
SandStack always checks Keystone tokens, so a client from the
`blockstorage/noauth` package gets `401`. See the [Cinder API pipelines].

### Changes by microversion

Each microversion from 3.1 to 3.71 is served as described in its guide.
Requests at a lower microversion keep the earlier behavior.

| Microversion | Change | Guide |
| --- | --- | --- |
| 3.1 | Image upload `visibility` and `protected` | [Upload a volume to an image](volume-upload-image.md#visibility-and-protection-at-microversion-31) |
| 3.2 | Strict `bootable` filter values | [Microversioned list filters](volume-list-filters.md#filter-values) |
| 3.3, 3.5 | User messages API and its list parameters | [User messages](volume-messages.md) |
| 3.7, 3.8 | Clusters and manageable resources, refused for members | [Admin-only Block Storage APIs](volume-admin-refusals.md) |
| 3.9 | Backup name and description update | [Backup updates](volume-backup-updates.md#update-a-backup) |
| 3.10 | `group_id` volume list filter | [Microversioned list filters](volume-list-filters.md#filters-before-api-331) |
| 3.11 | Group types and group specs | [Generic volume groups](volume-groups.md#group-types-311) |
| 3.12 | Volume summary | [Summarize project volumes](volume-summary.md) |
| 3.13 | Groups and `group_id` in volume details | [Generic volume groups](volume-groups.md#groups-313), [Volume changes by microversion](volume-microversion-changes.md#group-field-in-volume-details) |
| 3.14 | Group snapshots and `group_snapshot_id` in snapshot details | [Generic volume groups](volume-groups.md#group-snapshots-314), [Snapshot fields by microversion](volume-snapshots.md#snapshot-fields-by-microversion) |
| 3.15 | Volume metadata ETags | [Volume changes by microversion](volume-microversion-changes.md#volume-metadata-etags) |
| 3.16 | Volume migration to a cluster | [Volume administration](volume-administration.md#migration) |
| 3.19, 3.20 | Group snapshot and group status reset | [Generic volume groups](volume-groups.md) |
| 3.22 | Snapshot `metadata` list filter | [Microversioned list filters](volume-list-filters.md#filters-before-api-331) |
| 3.23 | Volume deletion with `force` | [Volume changes by microversion](volume-microversion-changes.md#forced-volume-deletion) |
| 3.24 | Worker cleanup, refused for members | [Admin-only Block Storage APIs](volume-admin-refusals.md) |
| 3.25 | Group views with `list_volume` | [Generic volume groups](volume-groups.md#volumes-in-a-group) |
| 3.27 | Attachments API | [Volume attachments](volume-attachments.md) |
| 3.29 | Group snapshot list filters, sorting, and paging | [Generic volume groups](volume-groups.md#list-queries) |
| 3.30, 3.37 | Snapshot and backup sorting by name | [Microversioned list filters](volume-list-filters.md#sorting-and-offsets) |
| 3.31 | Generic list filters | [Microversioned list filters](volume-list-filters.md#filters-from-api-331) |
| 3.32 | Service log levels, refused for members | [Admin-only Block Storage APIs](volume-admin-refusals.md) |
| 3.33 | Resource filter listing | [Microversioned list filters](volume-list-filters.md#list-the-configured-filters) |
| 3.36 | Metadata in the volume summary | [Summarize project volumes](volume-summary.md) |
| 3.38 | Group replication actions | [Generic volume groups](volume-groups.md) |
| 3.39 | Limits `project_id`, ignored for members | [Block Storage limits](volume-limits.md) |
| 3.40 | Revert a volume to its latest snapshot | [Revert a volume](volume-revert.md) |
| 3.41 | `user_id` in snapshot details | [Snapshot fields by microversion](volume-snapshots.md#snapshot-fields-by-microversion) |
| 3.42 | Extension of an in-use volume | [Extend an in-use volume](#extend-an-in-use-volume) |
| 3.43 | Backup metadata | [Backup updates](volume-backup-updates.md#create-a-backup-with-metadata) |
| 3.44 | Attachment completion | [Volume attachments](volume-attachments.md#complete-an-attachment) |
| 3.45 | `count` in volume, snapshot, and backup lists | [Volume changes by microversion](volume-microversion-changes.md#list-counts) |
| 3.46 | Volume creation from a Compute snapshot image | [Volume changes by microversion](volume-microversion-changes.md#volumes-from-compute-snapshot-images) |
| 3.47 | Volume creation from a backup | [Volume changes by microversion](volume-microversion-changes.md#volumes-from-backups) |
| 3.48 | `shared_targets` and `service_uuid` in volume details | [Volume changes by microversion](volume-microversion-changes.md#volume-service-fields) |
| 3.51 | Backup `availability_zone` | [Volume changes by microversion](volume-microversion-changes.md#backup-availability-zones) |
| 3.52 | Volume type list filters for members | [Volume changes by microversion](volume-microversion-changes.md#volume-type-list-filters) |
| 3.53 | Strict volume create and update schemas | [Volume changes by microversion](volume-microversion-changes.md#strict-volume-create-and-update-schemas) |
| 3.54 | Attachment `mode` | [Volume changes by microversion](volume-microversion-changes.md#attachment-mode) |
| 3.55 | Transfers without snapshots | [Volume changes by microversion](volume-microversion-changes.md#transfers-without-snapshots) |
| 3.56 | `user_id` in backup details for administrators | [Volume changes by microversion](volume-microversion-changes.md#backup-user-ids) |
| 3.57 | Transfer history fields | [Volume changes by microversion](volume-microversion-changes.md#transfer-history-fields) |
| 3.59 | Transfer list sorting and paging | [Volume changes by microversion](volume-microversion-changes.md#transfer-list-paging) |
| 3.61 | `cluster_name` in volume details for administrators | [Volume changes by microversion](volume-microversion-changes.md#cluster-names-for-administrators) |
| 3.62 | Project default volume types | [Volume changes by microversion](volume-microversion-changes.md#project-default-volume-types) |
| 3.63 | `volume_type_id` in volume details | [Volume changes by microversion](volume-microversion-changes.md#volume-type-ids-in-volume-details) |
| 3.65 | `consumes_quota` in volume and snapshot details | [Volume changes by microversion](volume-microversion-changes.md#quota-consumption-fields) |
| 3.66 | Snapshots of in-use volumes without `force` | [Volume changes by microversion](volume-microversion-changes.md#snapshots-of-in-use-volumes) |
| 3.67 | API paths without a project ID | [Volume changes by microversion](volume-microversion-changes.md#paths-without-a-project-id) |
| 3.68 | Volume re-imaging | [Volume changes by microversion](volume-microversion-changes.md#volume-re-imaging) |
| 3.69 | `shared_targets` may be `null`; SandStack always reports `false` | [Volume changes by microversion](volume-microversion-changes.md#volume-service-fields) |
| 3.71 | Extension completion action, refused as Cinder refuses it | [Volume changes by microversion](volume-microversion-changes.md#extension-completion) |

Microversions 3.4, 3.6, 3.17, 3.18, 3.21, 3.26, 3.28, 3.34, 3.35, 3.49,
3.50, 3.58, 3.60, 3.64, and 3.70 change only APIs or fields that SandStack does
not serve, that a project member cannot reach, or that need configuration
a default deployment lacks, or they change no API behavior. A request at
those microversions behaves as at the previous one. 3.58 adds
`project_id` to group and group snapshot details, which only
administrators see. 3.60 announces the volume `created_at`
and `updated_at` time filters, which the [generic
filters](volume-list-filters.md#filter-values) already accept from 3.31.
3.64 adds `encryption_key_id` to volume and backup details only when the key
is not the fixed one, which SandStack's
[encrypted volumes](volume-administration.md#encrypted-volumes) always use.
3.70 allows the
[transfer of encrypted volumes](volume-transfers.md#encrypted-volumes) and
their snapshots on `/volume-transfers`. 3.71 is Cinder's
maximum at the pinned commit.
See the [Cinder microversion history].

## Discover the default volume type

See [Discover the default volume type](volume-discovery.md#discover-the-default-volume-type).

### List visible volume types

See [List visible volume types](volume-discovery.md#list-visible-volume-types).

## Discover the storage availability zone

See [Discover the storage availability zone](volume-discovery.md#discover-the-storage-availability-zone).

## Filter the detailed volume list

`GET /volumes/detail` accepts `name` and `status` filters for the token's
project. Each field matches the current value exactly. When both filters
are supplied, both must match. Changes to a volume's name or status affect
subsequent list results. A list with no matches returns `{"volumes":[]}`.
See the [detailed volume list reference] and [Cinder volume list controller].

In Gophercloud v2.15.0, pass `Name` and `Status` in `volumes.ListOpts` to
`volumes.List`. Use a raw `?name=` query to match an explicit empty name.
An omitted filter leaves its field unrestricted. See
[repeated parameters](volume-list-filters.md#repeated-parameters) for
repeated names and statuses. See [microversioned list filters](volume-list-filters.md) for
the other Cinder filters, unknown keys, and the resource filter listing.

Use the [bootable filter](volume-bootable-filter.md) to discover volumes by
their current bootable flag. Its API 3.0 conversion and repeated-value
handling differ from the name and status filters above.

Use the [metadata filter](volume-metadata-filter.md) to select current
user or administrator metadata by key and value. It supports string
dictionaries with the conversion and client limitations described there.

## Page through the detailed volume list

Use `limit` and `marker` for forward pagination. By default, SandStack shows
volumes by creation time descending, with ID descending for equal-time ties.
Set `sort=id:asc` for ascending ID order, or `sort=created_at:desc` to
request the default tuple explicitly. Use [oldest-first ordering](volume-oldest.md)
with `sort=created_at:asc` for creation time and ID ascending. A volume
marker may name any project's volume, and a snapshot or backup marker must
be readable by the request (any project's for an administrator), even when
current filters exclude it. Some [invalid filters](volume-list-filters.md#filters-that-name-no-column)
skip the lookup.
The page starts strictly after that volume in the selected order.
An unknown or inaccessible marker returns `404` with Cinder's lookup text,
`Volume <marker> could not be found.`; snapshot and backup lists use
`Snapshot` and `Backup`. The default and maximum page size are 1,000. A raw
`limit=0` returns an empty page. A non-integer limit returns `400`
`limit param must be an integer`, a negative limit returns
`limit param must be positive`, and a sort key that is not a Cinder column
returns `Invalid input received: Invalid sort key`.
See the [detailed volume list reference] and [Cinder pagination parameters].
The omitted-sort default follows [Cinder default sorting].

A nonempty page that fills the effective limit contains a `next` link in
`volumes_links`, even if it holds the last matching volume. The link
uses the last ID as its marker and carries any name, status, and sort
parameters. An omitted sort stays omitted in the link and uses the same
default on the next request. If a follow-up page is empty, it has no `next` link. See the
[Cinder collection links].

In Gophercloud v2.15.0, set `Limit`, `Marker`, or `Sort: "id:asc"` in
`volumes.ListOpts`. The pager from `volumes.List` follows `next` links
when you call `AllPages`. See the [Gophercloud volume list options].
Use [name ordering](volume-name-sort.md) to select available volumes by
ordinary names, with creation-time and ID ties in the same direction.

See [Offset queries](volume-offset.md) to skip matching records before a
page. Offset is retained in next links and applies again on every page.

Use [`sort=created_at:desc`](volume-newest.md) to select newer volumes first,
with descending ID order to break creation-time ties. Use
[`sort=created_at:asc`](volume-oldest.md) to select older volumes first,
with ascending ID order for ties.

## Fail the next volume list request

See [Project-scoped volume list failures](volume-list-fault.md) to inject
one `503` and verify a fresh client retry with unchanged list results.

## Request media types

A request body must be `application/json` or
`application/vnd.openstack.volume+json`. Another media type returns `415`
`badMediaType` with `Unsupported Content-Type`, and so does an empty
`Content-Type` header. A request without a body is not checked. See
[Cinder's content type check].

An empty body, or a body sent without a `Content-Type` header, counts as no
body. The answer depends on the route:

| Route | Response without a body |
| --- | --- |
| `POST .../action` | `400` `There is no such action: None. Verify the request body and Content-Type header and try again.` |
| Every other route that takes a body | `500` `computeFault` with the generic server error |

The `500` follows Cinder, whose schema check reads the body before the
controller runs. It comes before any resource lookup or policy check, except
that `PUT /os-hosts/{host}` first requires an administrator and a known
host. A route called below its first version returns its `404` instead;
`POST /manageable_volumes` and `POST /manageable_snapshots` check the body
first. See the [Cinder body reader], [Cinder method lookup], and [Cinder
schema decorator]. Raw HTTP tests send every such route no body, an empty
JSON body, and a body without `Content-Type`.

Cinder also takes a `.json` suffix on its [resource paths], as in
`/volumes.json`. SandStack answers such a path with `404`.

[resource paths]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/router.py#L174-L178
[Cinder's content type check]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L256-L270
[Cinder body reader]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L722-L734
[Cinder method lookup]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L852-L1010
[Cinder schema decorator]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/validation/__init__.py#L42-L60

## Create and provision a volume

Use `volumes.Create` for `POST /volumes` on the project endpoint. The
`volume` object accepts a name and description. For a blank volume, supply
a positive integer size in GiB. The default type is `standard` and the
availability zone is `nova`. The request returns `202` with a volume in
status `creating`. Both reads show that status until the test drives an
outcome. Set `volumes.CreateOpts.Metadata` to include user metadata in
the create response, volume detail, and detailed list. A raw request may
omit `metadata` or set it to `null` for an empty map. It follows the
[volume metadata key and value rules](#read-and-replace-volume-metadata).
See the [Cinder volume create schema] and [Gophercloud volume create options].
The optional `volume_type` accepts the type name or UUID for each
creation path. Without it, a volume created from a snapshot or source
volume inherits that source's type. See the [Cinder volume type
resolution].

`size` follows Cinder's `volume_size` schema: an integer or a string of
digits from 1 to 2147483647. A violation returns `400` with Cinder's
validation message, for example `Invalid input for field/attribute size.
Value: 0. 0 is less than the minimum of 1`. An unknown `volume_type`
returns `404` `Volume type with name <name> could not be found.`, or
`Volume type <id> could not be found.` for a UUID-like value. An unknown
`snapshot_id` or `source_volid` returns `404` `Snapshot <id> could not be
found.` or `Volume <id> could not be found.`. See the [Cinder volume size
type] and [Cinder volume type resolution].

### Volume types the backend cannot host

A type whose extra specs the [backend's pool](volume-backend.md#pools)
does not satisfy, such as another `volume_backend_name`, is still
accepted with `202` and status `creating`. Later reads show status
`error` with a `null` `os-vol-host-attr:host` and `service_uuid`, and the
project receives a [user message](volume-messages.md). The volume counts
against quotas but uses no pool capacity. Creation from a backup leaves
the backup unchanged. See the [Cinder schedule failure].

An image source, also for `os-reimage`, must be one the caller can see; an administrator sees every
project's images.

Request bodies are checked against Cinder's JSON schemas before any
lookup, and a violation returns `400` with the schema validator's message,
such as `'volume' is a required property` or `Invalid input for
field/attribute name. Value: 5. 5 is not of type 'string', 'null'`. This
applies to volume create and update, volume and snapshot metadata,
snapshot create and update, transfer create and accept, and the
`os-set_bootable`, `os-retype`, and `os-volume_upload_image` actions.
Volume create accepts the legacy `display_name` and
`display_description` fields and the top-level
`OS-SCH-HNT:scheduler_hints` object. In it `local_to_instance` takes a UUID
or `null`, `different_host` and `same_host` take a volume UUID or an array of
distinct ones, and `query` takes a string or an object; another value returns
`400`. Other hints pass unchecked. No hint affects placement, because
Cinder's default scheduler filters read none. See the [Cinder scheduler hints
schema] and [Cinder default scheduler filters]. Below 3.53 it also accepts unknown
`volume` fields; from 3.53 they return `400`, and an update must name a
field. See [strict volume create and update
schemas](volume-microversion-changes.md#strict-volume-create-and-update-schemas). Snapshot
metadata requests may carry other top-level keys. Semantic checks follow
Cinder's controller: a name or description longer than 255 characters after
trimming returns `Invalid input received: name has <n> characters, more
than 255.`, a blank volume without `size` returns `The server could not
comply with the request since it is either malformed or otherwise
incorrect.`, an `imageRef` that names no [visible
image](volume-sources.md#create-a-volume-from-a-glance-image) returns `Invalid image
identifier or unable to access requested image.`, `multiattach: true`
returns Cinder's removal message, and another availability zone returns
`Availability zone '<zone>' is invalid.`. A request that names more than
one of `snapshot_id`, `source_volid`, `imageRef`, and
`backup_id` first looks up each named source, so an unknown one returns its `404` or image `400`, and
then returns `400` `Invalid input received: May specify only one of
backup, imageRef, snapshot, source volume`. See the [Cinder exclusive
sources](https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/flows/api/create_volume.py#L448-L451). See the [Cinder request schemas]
and [Cinder validators].

Volume and snapshot creation store a name or description after trimming it
as Python's `str.strip` does, which also removes U+001C through U+001F.
An empty or whitespace string is kept as `""`, while `null` or an omitted
field stays `null`. `display_name` and `display_description` apply only when
the field they alias is absent. See the [Cinder create name handling].

[Cinder create name handling]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L378-L388

The create and update responses omit `os-vol-tenant-attr:tenant_id`.
Volume detail and the detailed list add it for project readers, because
Cinder's tenant attribute extension extends only those views. `replication_status` is
`null`, because Cinder's volume entry creation does not store the
replication status it computes. See the [Cinder tenant attribute
extension] and [Cinder volume entry creation].

To make the volume available, take the ID from the create response and
call the SandStack control with the admin token.

```sh
complete_url="http://127.0.0.1:8080/_sandstack/volume/volumes/${volume_id}/complete-create"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$complete_url"
```

The control returns `204` and moves the volume to `available`. Repeating
it for an available volume keeps its update timestamp. It returns `409` when
the outcome cannot be applied, such as a [managed volume](volume-admin-refusals.md)
that exceeds the gigabytes quota and ends in `error`. To exercise a
failed create, inject the volume fault instead to move it to `error`.

With `SANDSTACK_COMPLETE_VOLUME_OPERATIONS=true`, creation, extension,
migration and re-imaging [finish without a control](../../README.md#held-states):
the create response still says `creating` and the next read shows the outcome.

Creation completion and volume fault control URLs decode the volume ID
once. Escaped unreserved characters select the same volume; a
double-escaped or unknown ID returns `404`. Missing, incorrect, or
repeated admin headers receive `401`, leaving the volume unchanged.

Use `volumes.Delete` for `DELETE /volumes/{volume_id}`. Deleting a volume
in `creating` or `extending` returns `400`. An `available`, `error`,
`error_extending`, or `error_restoring` volume can be deleted once its
dependent snapshots are removed and it has no `attached` attachment. An
attachment that is only reserved does not keep a volume whose status an
administrator reset to one of these. The deletion removes it along with the
volume's transfers, as [Cinder's database does](https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L2108-L2148).
Backups do not block deletion.
Otherwise the request returns `400` with Cinder's single message `Invalid
volume: Volume status must be available or error or error_restoring or
error_extending or error_managing and must not be migrating, attached,
belong to a group, have snapshots, awaiting a transfer, or be
disassociated from snapshots after volume transfer.` With `cascade=true`, or
`force=true` as well, a volume that keeps a group snapshot's member after
leaving the group returns `400` `Invalid volume: Failed to update snapshot.`
and moves to `error_deleting`. The volume's snapshots created before that
member stay in `deleting`. A snapshot that is neither `available` nor
`error` refuses a cascade without `force`, group member or not, before
anything changes; see the [Cinder cascade checks]. An unknown volume
returns `404` `Volume <id> could not be found.`. The response is `202`
with an empty body and `Content-Type: text/html; charset=UTF-8`, and the
volume is absent from subsequent reads. Reset discards created volumes and restores the
initial fixture.

See the [Cinder volume delete controller] and [Cinder volume delete checks]
for the response and rejection rules.

## Update a volume name, description, or metadata

Send `PUT /volumes/{volume_id}` on the project endpoint with a `volume`
object. The sandbox accepts `name`, `description`, and `metadata` and
returns `200` with the updated volume. `metadata` follows the [volume
metadata key and value rules](#read-and-replace-volume-metadata) and
replaces all user metadata, as Cinder saves it with deletion of omitted
keys; it does not change `updated_at`. See the [Cinder volume metadata
save](https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/objects/volume.py#L420-L426). Each field accepts a string of up to 255
characters. SandStack trims surrounding whitespace. Omit a field to keep
its value. An empty `volume` object is a no-op. A raw request can set a
field to JSON `null` to clear it to `null`. See the [update volume
reference], [Cinder volume update schema], and [Cinder volume update
controller].

In Gophercloud v2.15.0, pass `volumes.UpdateOpts` to `volumes.Update`.
Leave `Name` or `Description` nil to omit it, or pass a pointer to an
empty string to write `""` explicitly. The update preserves volume status
and attachments, including when the volume is `in-use`. See the
[Gophercloud volume update options].

The `200` response shows the new values with the previous `updated_at`, as
Cinder returns the saved volume without reloading it. Read the volume again
to observe the persisted timestamp. See the [Cinder volume object save].

## Set the volume bootable flag

Use `volumes.SetBootable` with `volumes.BootableOpts{Bootable: true}` or
`false`. Gophercloud sends `os-set_bootable` to
`POST /volumes/{volume_id}/action`. An accepted update returns `200`
with an empty body. A volume in `maintenance` refuses this action and `PUT`
with `400` `Invalid volume: The volume cannot be updated during
maintenance.`. Use detail or the detailed list to read the string
`bootable` value. See the [Cinder bootable action], [Cinder bootable
schema], and [Gophercloud bootable options].

Both values preserve the volume's status, attachment, user metadata,
and published image metadata. Each accepted action refreshes the
update timestamp and leaves a scheduled
[detail failure](#fail-the-next-volume-detail-read) pending. Pending
provisioning from a Glance image or a bootable source volume applies
its captured bootable flag on successful completion.

## Set the volume read-only flag

Gophercloud v2.15.0 has no read-only call, so send the action with
`ServiceClient.Post` to `client.ServiceURL("volumes", volumeID, "action")`
with `{"os-update_readonly_flag": {"readonly": true}}` and `OkCodes`
`202`. An accepted update returns `202` with an empty body. See the
[Cinder read-only action] and [Cinder read-only update].

The `readonly` value follows the [Cinder boolean schema]: a JSON
boolean or one of its accepted strings, such as `"yes"` or `"off"`.
Cinder stores the flag as volume admin metadata with the string value
`"True"` or `"False"`. Volume detail, the detailed list, and the
update response add it to `metadata` as `readonly`, replacing a user
metadata key of the same name. `GET /volumes/{volume_id}/metadata`
returns only user metadata. See the [Cinder visible admin metadata].
The action leaves the status, attachment, user metadata, and update
timestamp unchanged.

The volume must be `available`. Otherwise the action returns `400` with
`Invalid volume: Volume {volume_id} status must be available to update
readonly flag, but current status is: {status}.` A missing, mistyped,
or unrecognized `readonly` value, or an extra field, returns `400` with
Cinder's JSON Schema message, for example `Invalid input for
field/attribute os-update_readonly_flag. Value: {}. 'readonly' is a
required property`. See the [Cinder read-only schema] and the [Cinder
schema error format]. An unknown volume or another project's volume
returns `404` with `Volume {volume_id} could not be found.`

A read-only volume accepts `os-attach` only with mode `ro`. See [Read-only
volumes](volume-attach-actions.md#read-only-volumes) and the [Cinder
read-only attach check]. [Nova
attaches](compute.md#attach-and-detach-a-cinder-volume) a read-only
volume as it does any other volume. See the [Cinder read-only attachment
mode].

## Read and replace volume metadata

Use `GET /volumes/{volume_id}/metadata` to read a volume's user metadata.
Send `PUT` to the same path with a body such as
`{"metadata":{"team/owner":"storage"}}` to replace the whole map. Send
`{"metadata":{}}` to clear it. Both operations return `200` with a
`metadata` object. They use the project token and preserve any volume
status, attachment, and update timestamp. See the [Cinder volume metadata
controller] and [Cinder volume metadata schema].

GET, PUT, and POST decode the volume ID in the metadata URL once.
Equivalent encoded UUIDs address the same map; double-encoded IDs retain
their literal percent sequence and return `404`. JSON metadata keys and
values remain literal. For example, `team/owner` is a valid key, while
`team%2Fowner` fails the key rules below. See the URI rules above.

Keys have 1 to 255 characters from ASCII letters, digits, spaces, and
`-_.:/`. Values are strings of up to 255 characters. An empty string is
valid. Invalid metadata returns `400` and leaves the previous map intact.

Use Gophercloud v2.15.0's `ServiceClient.Get` and `ServiceClient.Put`
with `ServiceURL("volumes", volumeID, "metadata")`. The updated map also
appears in `volumes.Get` and the detailed list. Metadata operations leave
a scheduled [detail failure](#fail-the-next-volume-detail-read) pending.

### Merge volume metadata

Send `POST /volumes/{volume_id}/metadata` with a `metadata` object to
add keys or change their values. Existing keys omitted from the request
retain their values. An empty object keeps the map intact. The response
is `200` with the full merged map. The same validation and state
preservation rules apply. Use Gophercloud v2.15.0's `ServiceClient.Post`
with an explicit `200` success code. See the [merge volume metadata
reference] and [Cinder volume metadata controller].

### Manage a single volume metadata key

Use `GET /volumes/{volume_id}/metadata/{key}` to read one user metadata
key. The `200` response is `{"meta":{"<key>":"<value>"}}`. Send `PUT` to
the same path with `{"meta":{"<key>":"<value>"}}` to add the key or
change its value; the response echoes the request's `meta` object, and
other keys keep their values. `DELETE` removes the key and returns `200`
with an empty body. See the [show volume metadata key reference],
[update volume metadata key reference], [delete volume metadata key
reference], and [Cinder volume metadata key controller].

The `PUT` body must contain only `meta`, with exactly one key that follows
the [volume metadata key and value rules](#read-and-replace-volume-metadata).
Other envelopes, an empty or multi-key `meta`, and invalid values return
`400` without changing the map. A body key that differs from the URL key
returns `400` with `Request body and URI mismatch`. See the [Cinder volume
metadata key schema].

A missing key returns `404` with `Volume {volume_id} has no metadata with
key {key}.` for `GET` and `DELETE`. A volume absent from the token's
project returns `404` with `Volume {volume_id} could not be found.` See
the [Cinder metadata not-found errors]. The URL key is decoded once and
cannot contain `/`, so a key such as `team/owner` is readable through the
collection but not through this path; `team%2Fowner` returns `404`.

A volume in `maintenance` or `uploading` refuses `PUT`, `POST`, and a single
key's `PUT` with `400` `Invalid volume: Updating volume metadata is not allowed
for volumes in <status> status.`, including an empty merge. Deleting a present
key returns the same with `Deleting`. Reads still work, and every other status
accepts the change, preserving the status, attachment, and update timestamp. A
scheduled [detail failure](#fail-the-next-volume-detail-read) stays pending. See
the [Cinder volume metadata status checks].

Gophercloud v2.15.0 has no helper for single metadata keys. Use
`ServiceClient.Get`, `ServiceClient.Put`, and `ServiceClient.Delete` with
`ServiceURL("volumes", volumeID, "metadata", key)` and `200` in
`OkCodes` for `PUT` and `DELETE`.

```go
var result struct {
    Meta map[string]string `json:"meta"`
}
body := map[string]map[string]string{"meta": {"stage": "ready"}}
_, err := client.Put(ctx, client.ServiceURL("volumes", volumeID, "metadata", "stage"),
    body, &result, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
```

## Create a volume from a Glance image

See [Create a volume from a Glance image](volume-sources.md#create-a-volume-from-a-glance-image).

## Create a volume from a snapshot

See [Create a volume from a snapshot](volume-sources.md#create-a-volume-from-a-snapshot).

## Clone an existing volume

See [Clone an existing volume](volume-sources.md#clone-an-existing-volume).

## Create and provision a volume snapshot

See [Create and provision a volume snapshot](volume-snapshots.md#create-and-provision-a-volume-snapshot).

### Snapshot a volume in use

See [Snapshot a volume in use](volume-snapshots.md#snapshot-a-volume-in-use).

## Filter and page through the detailed snapshot list

See [Filter and page through the detailed snapshot list](volume-snapshots.md#filter-and-page-through-the-detailed-snapshot-list).

## Update a snapshot name or description

See [Update a snapshot name or description](volume-snapshots.md#update-a-snapshot-name-or-description).

## Read and replace snapshot metadata

See [Read and replace snapshot metadata](volume-snapshots.md#read-and-replace-snapshot-metadata).

### Merge snapshot metadata

See [Merge snapshot metadata](volume-snapshots.md#merge-snapshot-metadata).

### Manage a single snapshot metadata key

See [Manage a single snapshot metadata key](volume-snapshots.md#manage-a-single-snapshot-metadata-key).

## Back up and restore a volume

See [Back up and restore a volume](volume-backups.md).

## Transfer a volume

See [Transfer a volume](volume-transfers.md).

## Volume and backup view fields

An administrator's volume view adds `migration_status` and, from
microversion 3.21, `provider_id`, which is `null`. An attachment's
`host_name` is `null` unless the token is an administrator's or has the
`service` role. For a volume that Compute connected to a server it is the
[compute host](volume-attachments.md#nova-and-os-attach-attachments).
`consistencygroup_id` names the volume's [consistency
group](volume-groups.md#consistency-groups), or is `null`. From 3.64, volumes and backups add
`encryption_key_id` when the key is not the fixed all-zero key; SandStack's
encrypted volume types use the fixed key, so only an imported backup record
can carry another one. See the [Cinder volume view] and the [Cinder backup
view].

## Upload a volume to an image

See [Upload a volume to an image](volume-upload-image.md).

## Read limits and usage

See [Read Block Storage limits](volume-limits.md).

## Read the attachment state

After [Nova attaches a volume](compute.md#attach-and-detach-a-cinder-volume),
Cinder lists it as `in-use`. Its `attachments` array contains the server ID,
volume ID, assigned device, and attachment timestamp. The `id` is the volume
ID and `attachment_id` identifies this particular attachment. An `in-use`
volume returns `400` on Cinder delete and `409` when the volume fault control
tries to set it to `error`. The fault control also returns `409` for a
volume in `attaching`, `detaching`, `backing-up`, `restoring-backup`, or
`awaiting-transfer`. After detach, the volume becomes `available` with an
empty `attachments` array. See the [volume details reference].

## Reserve, attach, and detach a volume

See [Reserve, attach, and detach volumes](volume-attach-actions.md) for
Cinder's `os-reserve`, `os-unreserve`, `os-attach`, `os-begin_detaching`,
`os-roll_detaching`, and `os-detach` actions and how they interact with
Nova attachments.

## Type size limits

A volume type's `provisioning:min_vol_size` and `provisioning:max_vol_size`
extra specs limit the size at create, extend, and retype. A size outside them
returns `400` `Invalid input received: Specified volume size of '<size>' is
less than the minimum required size of '<limit>' for volume type '<name>'.`,
or `is greater than the maximum allowable size of`. A limit that is not an
integer returns `500`. See the [Cinder size limits].

At create, the limits are those of the requested type, or of the default type
when the request names none, even when a source volume or snapshot gives the
new volume another type. A backup restored into a new volume takes the default
type's limits. A group copy takes the limits of each source's type.

## Extend an available volume

Use `volumes.ExtendSize` with `volumes.ExtendSizeOpts{NewSize: sizeGiB}`.
The client sends `POST /volumes/{volume_id}/action` with the `os-extend`
action. Start with an `available` volume and request an integer size in GiB
larger than its current size. The request returns `202` with an empty body
and `Content-Type: application/json`. `new_size` follows the same
`volume_size` schema as creation. A size that is not larger returns `400`
`Invalid input received: New size for extend must be greater than current
size. (current: <size>, extended: <new_size>).`, checked before the
state. A volume that is not `available` returns `400` `Invalid volume:
Volume <id> status must be '{'status': 'available'}' to extend, currently
<status>.`. See the [Cinder extend checks].
Volume detail and detailed list show `extending` with the original size
until the test drives an outcome.

The [Cinder extend scheduler] also places the added size on the pool. When
the increase exceeds the free capacity, or the volume type's extra specs no
longer match the backend, the request still returns `202`, the volume keeps
its status and size, the quota increase is released, and a [user
message](volume-messages.md) `VOLUME_VOLUME_007_003` with `extend
volume:Could not find any available weighted backend.` is recorded. No
extension is pending. An extra spec that Cinder fails to evaluate leaves the
volume `extending` with no pending extension. No Cinder service moves it on,
so neither control nor `SANDSTACK_COMPLETE_VOLUME_OPERATIONS` does; an
administrator resets its status.

Send `PUT` to a SandStack control with the dedicated admin token.

```sh
volume_url="http://127.0.0.1:8080/_sandstack/volume/volumes/${volume_id}"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$volume_url/complete-extend"
```

`complete-extend` makes the requested size visible and returns the volume
to `available`. Use `fail-extend` to enter `error_extending` and keep the
original size. Both controls return `204` for a pending extension and `409`
when there is no pending extension. To retry after a failure, clear it with
`DELETE` on the [volume fault control](#inject-and-clear-a-volume-fault),
or [reset the sandbox](reset.md).

The extension outcome control URLs decode the volume ID once. Escaped
unreserved characters select the same volume; double-escaped or unknown
IDs return `404`. Missing, incorrect, or repeated admin headers receive
`401` and preserve the pending extension, including its original size.

The fixture covers offline extension and its metadata transitions. See the
[extend volume reference] and [Cinder extension completion].

### Extend an in-use volume

Below microversion 3.42, extending an `in-use` volume returns `400` with
`Invalid volume: Volume <id> status must be '{'status': 'available'}' to
extend, currently in-use.`. From 3.42 Cinder
extends an `in-use` volume through the `volume:extend_attached_volume`
policy, which allows project members. Set `ServiceClient.Microversion` to
`3.42` or later before `volumes.ExtendSize`. The size checks and the `202`
response are unchanged, and other volume states still require
`available`.

The volume shows `extending` with its original size and keeps its
attachment. Nova detach requests return `400` until the extension
finishes. Deleting the server releases the volume, and the extension stays pending.
`complete-extend` applies the new size and returns the volume to `in-use`, or to
`available` without an attachment, as Cinder decides [at the
end](https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L3036-L3061).
`fail-extend` enters `error_extending` and keeps the original size. An
attached `error_extending` volume cannot be deleted, and clearing it
through the [volume fault control](#inject-and-clear-a-volume-fault)
restores `in-use`.

When the extension succeeds, Cinder sends Nova a
[`volume-extended` event](compute-external-events.md#effects) for each
attachment that names a server, and Nova records an `extend_volume` action.
SandStack records the same [server action](compute-actions.md) under a
request ID of its own. A failed extension, an unattached volume, and a server
without a compute host record nothing. Cinder calls Nova with the account in
its `[nova]` configuration. SandStack has no service account, so the action
carries the administrator fixture's project and user. See the [Cinder extended
volume notification] and [Cinder extended event].

Select 3.42 or later as described in [Microversions](#microversions). This
behavior follows Cinder `e44a02bac805e89eacaf0cf0c0837396c1d94f75`. See
the [Cinder 3.42 extend action], [Cinder attached extension], and
[Cinder extension completion].

## Change the volume type

See [Change a volume type](volume-retype.md).
See [Revert a volume to its latest snapshot](volume-revert.md) at microversion 3.40.

## Inject and clear a volume fault

Use the volume ID from the detailed list, or the seeded ID in this example.

```sh
volume_id=7b37635e-be9b-4bfb-bc2e-d163b75921e6
fault_url="http://127.0.0.1:8080/_sandstack/volume/volumes/${volume_id}/fault"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$fault_url"
```

The volume moves from `available` to `error`. Both reads still return
`200`, preserve its ID and size, and show the updated status. Send `DELETE`
to the control URL to restore `available`, or `in-use` for an attached
volume, from `error`, `error_extending`, `error_restoring`,
`error_managing`, or `error_deleting`. An administrator's [status
reset](volume-administration.md#volume-status-reset) reaches the same
statuses. A volume whose manage request failed keeps size 0.
The fault control uses the same path and admin-header rules as
[creation completion](#create-and-provision-a-volume). During a pending
extension, `PUT` on the fault control returns `409`. Use
`fail-extend` to make the extension fail. `PUT` also returns `409` for an
`in-use` or `reserved` volume and while a backup, restore, transfer,
re-image, or locked migration is in progress. It changes nothing for a
volume already in an error status.
[Reset the sandbox](reset.md) to restore the original values and timestamps.

## Fail the next volume detail read

Send `PUT` to `/_sandstack/volume/volumes/{volume_id}/unavailable-detail`
with `X-SandStack-Admin-Token` to schedule one failure for that volume.
The control returns `204`. The next authorized `GET /volumes/{volume_id}`
for the selected volume returns `503` with a `serviceUnavailable` error.
Retry `volumes.Get` with the same project token to read the volume's
current state, or its retained snapshot when the stale-detail control below
is enabled. See the [Cinder WSGI fault mapping].

Detailed lists, detail reads of other volumes, and rejected requests
leave the failure pending. Repeating `PUT` before a failure is consumed
keeps one failure scheduled. Send `DELETE` to the same control with the
admin token for a `204` and cancel the pending failure. A [sandbox reset]
also clears pending failures.

## Retain an earlier volume detail response

Send `PUT` to `/_sandstack/volume/volumes/{volume_id}/stale-detail`
with `X-SandStack-Admin-Token`. The control returns `204` and captures
the current volume values. Later authorized `volumes.Get` calls return
that snapshot. Repeating `PUT` keeps the first capture, even after the live
volume changes. Send `DELETE` to the same URL to resume live detail reads.
Both methods return `404` for an unknown volume. A missing or invalid
administrator token returns `401`.

For example, read an available volume, retain its detail, then enable the
[volume fault](#inject-and-clear-a-volume-fault). The same Gophercloud
client still reads `available` through `volumes.Get`, while a detailed
list filtered by `error` includes the current volume. Cancel the retained
snapshot and the next detail read shows `error` as well.

The snapshot includes status, capacity, timestamps, metadata, and attachment
fields. Detailed lists, dedicated metadata reads, mutations, and Nova's
internal volume lookup continue to use live values. The snapshot does not
block provisioning, extension, attachment, or deletion. A caller without
ownership receives `404` before the snapshot or pending detail failure is
used. When both detail controls are enabled, one authorized read returns
`503`, then subsequent reads return the retained snapshot.

Deletion, a successful ownership transfer, and [sandbox reset] clear the
snapshot. After a transfer, only the new owner can read the volume, and its
response carries the new owner's project fields and links.
A pending one-shot detail failure remains on the volume and is consumed by
the next authorized read, including a read by its new owner.

This is a SandStack test control. Its underlying Cinder v3.0 detail and
detailed-list fields follow Cinder
`60299d2ecc26cf864bb13a51f10cf3944fd549a0`, verified as the latest upstream
commit when the scenario was added. See [Cinder detail and list controller],
[Cinder volume detail view], and [Cinder volume ownership].

## Verification

Run `go test ./...` to exercise discovery, creation, provisioning, volume
reads, deletion, faults, and reset through Gophercloud. The extension
tests check `extending` with the original size, both completion outcomes,
and recovery after a failed extension. `go test ./internal/app/volume -run
'InUseExtension|FailedInUseExtension' -count=1` and `go test
./internal/api/server -run InUseVolume -count=1` check the in-use extension through
Gophercloud at 3.41 and 3.42 and over raw HTTP: the `400` below 3.42, the
unchanged size check, `extending` with the attachment kept, the return to
`in-use`, the failed outcome, the refused deletion, and clearing to
`in-use`. `go test ./internal/api/server -run
FinishedExtensionRecordsServerActionWire -count=1` checks the `extend_volume`
action. The HTTP tests use the
[create volume reference] and [delete volume reference].
The volume update tests check field omission, explicit clearing, validation,
metadata replacement, and preservation of an existing attachment. HTTP
tests in `internal/api/server/volume_cinder_parity_test.go` cover the
summary list, ignored query parameters, transfer list filters, quota
sets, create with several sources, the snapshot source status message,
and cascading deletion.
Detailed list tests exercise Gophercloud filters after volume updates and
check empty results and invalid queries over HTTP.
The transient detail outage test checks the Cinder `503` response and
reads the live volume on retry through Gophercloud.
The stale-detail tests compare a baseline with retained detail and live
lists through Gophercloud, and check metadata independence, one-shot failure
ordering, cancellation, ownership transfer, and reset. Application tests
also check detached map values and cleanup when an ID is reused. No
reference OpenStack deployment was observed for this control scenario.

Encoded completion and fault-control tests observe the entire volume
through Gophercloud before and after each change. They check creation
completion, fault set and clear, idempotent repeats, rejected admin headers,
and double-escaped IDs. They also preserve pending extension state when a
fault request returns `409`. These checks exercise SandStack's own control
API and run without a reference OpenStack deployment.

Encoded extension-control tests drive both outcomes through Gophercloud
volume reads, checking the original size while pending and the resulting
size and state afterwards. They verify `409` for either repeated outcome
and unchanged pending state after rejected admin headers or double-escaped
IDs. These checks exercise SandStack's own controls.

Encoded-volume path regressions exercise detail, update, and deletion
through Gophercloud and raw HTTP. They check canonical identity and
links, literal name and description values, attachment and deletion
guards, authorization, double encoding, and detail fault controls. These
checks follow Cinder `e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified
as the latest upstream commit when added. They run against SandStack
without a reference OpenStack deployment.

Project-path regressions use the catalog-selected Gophercloud endpoint
with an equivalently encoded project segment for volume lists and the
create, detail, update, and delete lifecycle. HTTP checks compare canonical
responses and cover authorization, scope and version checks, project
mismatches, double encoding, and foreign-volume visibility. These checks
follow Cinder `e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified as the
latest upstream commit when added. They run against SandStack without a
reference OpenStack deployment.

Metadata path regressions use Gophercloud's real `ServiceClient` for
GET, PUT, and POST and typed volume reads to observe the result. They
check merge and replacement semantics, literal values, validation,
authorization, double encoding, retained attachments and timestamps, and
detail fault controls. These checks follow Cinder
`e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified as the latest upstream
commit when added. They run against SandStack without a reference
OpenStack deployment.

Single-key metadata tests read, add, change, and delete keys through
Gophercloud's `ServiceClient` and compare the collection and the full
`volumes.Get` result with a baseline, including a pending detail failure.
Raw HTTP checks cover the `meta` response shape, request IDs, empty
`DELETE` bodies, URI mismatch, envelope and length validation, missing
keys and volumes, authorization, query rejection, and an encoded slash in
the key. Application tests check that deletion leaves other keys, state,
and earlier list results unchanged. These checks follow Cinder
`e44a02bac805e89eacaf0cf0c0837396c1d94f75`, verified as the latest
upstream commit when added. They run against SandStack without a
reference OpenStack deployment.

Microversion tests parse and negotiate header values up to 3.71, check
`OpenStack-API-Version`, `Vary`, and fault bodies over raw HTTP, and list
volumes through Gophercloud with no microversion, `3.0`, `3.44`, `3.47`, `3.58`, `3.66`, `3.67`, `3.68`, `3.69`, `3.70`, `3.71`, and
`latest`. Version discovery tests compare both version documents over
raw HTTP, check authentication and negotiation on them, and read the
3.0 to 3.71 range through Gophercloud's `utils.GetSupportedMicroversions`,
`utils.RequireMicroversion`, and `utils.GetServiceVersions`. These are
source-backed checks against SandStack. Negotiation follows Cinder
`e44a02bac805e89eacaf0cf0c0837396c1d94f75`, and the advertised range
follows Cinder `a04d1ae208d2fb1273064cce13d83e2756fc598f`; no reference OpenStack
deployment was run.

Action-path regressions exercise the shared encoded-ID lookup through
typed SDK actions and raw HTTP for all supported volume actions. They
check canonical state changes, accepted responses, literal JSON
references, authorization, double encoding, and detail-failure
independence. These checks follow Cinder
`e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified as the latest upstream
commit when added. They run against SandStack without a reference
OpenStack deployment.

### Reference run

The conformance harness ran the `volume-lifecycle`,
`volume-microversion-3.13`, `volume-update-metadata`, `volume-list-filters`,
`volume-actions`, `volume-snapshots`, `volume-transfers`,
`volume-project-isolation`, `volume-errors`, `volume-types-attachments`,
`volume-catalog`, and `volume-validation` scenarios in
`test/conformance/volume_scenarios_test.go` against a DevStack deployment
on 2026-12-04: DevStack `42fbe375`, Cinder `e44a02ba` with the LVM driver
(`lvmdriver-1` as the default type with a `null` description, beside
Cinder's `__DEFAULT__` type), no `cinder-backup` service, and `alt_demo` as
the second project. The scenarios cover creation, detail and lists,
extension, update, volume metadata, metadata and status filters with
sorting and pagination, read-only, bootable, reserve and unreserve actions,
snapshots, snapshot metadata, and volumes created from snapshots,
transfers listed and accepted by another project, cross-project `404`s,
fault messages, request schema and list query validation messages, list
markers, volume types with an unknown marker, extra specs read by a member,
limits, availability zones, resource filters, messages, group types, the
volume summary, attachments at 3.27 and 3.44, and an empty group list at
3.13. Backups were not run, because the deployment has no backup service.

The run matched SandStack for the built-in volume types, the omitted
create and update tenant attribute, `null` `replication_status`, the
`application/json` empty action responses with both request ID headers,
the `text/html; charset=UTF-8` deletions without `X-Compute-Request-Id`,
and the fault and validation messages above. Remaining differences are
deployment values: the demo project's raised quotas in `/limits`, usage
totals that count volumes the scenario did not create, and
`Vary: Accept-Encoding` that the web server adds to the empty `200` `text/html` metadata item deletions.

The `volume-summary-list`, `volume-quota-sets`, and
`volume-queries-sources` scenarios cover the summary list, quota sets,
ignored query parameters, volume update with metadata, create with
several sources, the snapshot source status message, and cascading
deletion. Their behavior follows the Cinder `e44a02ba` sources linked
above; they have not yet been run against the reference deployment.

[Cinder request schemas]: https://github.com/openstack/cinder/tree/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas
[Cinder validators]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L98-L238
[Cinder schedule failure]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/flows/create_volume.py#L141-L162
[Cinder volume size type]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/parameter_types.py#L220-L227
[Cinder tenant attribute extension]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_tenant_attribute.py#L20-L37
[Cinder volume entry creation]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/flows/api/create_volume.py#L548-L555
[Cinder extend scheduler]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py#L456-L487
[Cinder extend checks]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L1576-L1600
[Cinder microversion header parsing]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L292-L326
[Cinder version format]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/api_version_request.py#L165-L201
[Cinder version faults]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L280-L291
[Cinder version response headers]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L959-L964
[Cinder fault version headers]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1346-L1377
[Cinder negotiation faults]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L821-L830
[Cinder version routes]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/etc/cinder/api-paste.ini#L5-L17
[Cinder versions controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/versions.py#L35-L92
[Cinder version view]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/views/versions.py#L50-L81
[Cinder microversion history]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/openstack/rest_api_version_history.rst
[Cinder API pipelines]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/etc/cinder/api-paste.ini
[Gophercloud version discovery]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/utils/discovery.go
[Cinder fault wrapper]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/middleware/fault.py#L45-L79
[WebOb 1.8.11 exceptions]: https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/exc.py#L658-L675
[WebOb 1.8.11 server errors]: https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/exc.py#L1040-L1056
[exception module]: https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/exc.py
[Cinder project filter]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/db/api.py#L331-L370
[Cinder volume action controllers]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/volume_actions.py#L199-L333
[Cinder image metadata action]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/volume_image_metadata.py#L123-L127
[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Cinder URL project check]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/openstack/wsgi.py#L897-L902
[Cinder volume delete controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/volumes.py#L68-L95
[Cinder volume delete checks]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/volume/api.py#L417-L518
[Cinder volume lookup]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/db/api.py#L2377-L2395
[Cinder snapshot lookup]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/db/api.py#L3783-L3797
[Cinder backup lookup]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/db/api.py#L6368-L6390
[Cinder volume type visibility]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/volume/volume_types.py#L49-L54
[Cinder volume list scope]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/volume/api.py#L633-L686
[create volume reference]: https://docs.openstack.org/api-ref/block-storage/v3/#create-a-volume
[Cinder volume create schema]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/schemas/volumes.py#L25-L72
[Cinder volume type resolution]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L395-L400
[Gophercloud volume create options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L105-L164
[detailed volume list reference]: https://docs.openstack.org/api-ref/block-storage/v3/#list-accessible-volumes-with-details
[Cinder volume list controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/volumes.py#L154-L221
[Cinder pagination parameters]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L63-L103
[Cinder collection links]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L255-L350
[Gophercloud volume list options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L220-L253
[update volume reference]: https://docs.openstack.org/api-ref/block-storage/v3/#update-a-volume
[Cinder volume update schema]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/schemas/volumes.py#L86-L115
[Cinder volume update controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/volumes.py#L478-L513
[Gophercloud volume update options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L285-L307
[Cinder size limits]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_types.py#L463-L497
[Cinder bootable action]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/volume_actions.py#L319-L333
[Cinder bootable schema]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/schemas/volume_actions.py#L145-L159
[Gophercloud bootable options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L626-L656
[Cinder read-only action]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/volume_actions.py#L291-L305
[Cinder read-only update]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/volume/api.py#L1865-L1881
[Cinder read-only schema]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/schemas/volume_actions.py#L228-L243
[Cinder boolean schema]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/validation/parameter_types.py#L137-L143
[Cinder schema error format]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/validation/validators.py#L439-L453
[Cinder visible admin metadata]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/api_utils.py#L87-L134
[Cinder read-only attach check]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L847-L854
[Cinder read-only attachment mode]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L2509-L2523
[Cinder volume metadata controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/volume_metadata.py#L40-L144
[Cinder volume metadata schema]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/schemas/volume_metadata.py#L24-L54
[merge volume metadata reference]: https://docs.openstack.org/api-ref/block-storage/v3/#create-a-volumes-metadata
[delete volume reference]: https://docs.openstack.org/api-ref/block-storage/v3/#delete-a-volume
[volume details reference]: https://docs.openstack.org/api-ref/block-storage/v3/#show-a-volume-s-details
[Cinder WSGI fault mapping]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/openstack/wsgi.py#L1310-L1340
[Cinder detail and list controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/volumes.py#L97-L221
[Cinder volume detail view]: https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/api/v3/views/volumes.py#L106-L162
[Cinder volume ownership]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/volume/api.py#L598-L612
[sandbox reset]: reset.md
[extend volume reference]: https://docs.openstack.org/api-ref/block-storage/v3/#extend-a-volume-size
[Cinder extended volume notification]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L3003-L3024
[Cinder extended event]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/compute/nova.py#L216-L227
[Cinder extension completion]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/manager.py#L3008-L3043
[Cinder 3.42 extend action]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_actions.py#L271-L289
[Cinder attached extension]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L1554-L1683
[Cinder default sorting]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L141-L187
[show volume metadata key reference]: https://docs.openstack.org/api-ref/block-storage/v3/#show-a-volume-s-metadata-for-a-specific-key
[update volume metadata key reference]: https://docs.openstack.org/api-ref/block-storage/v3/#update-a-volume-s-metadata-for-a-specific-key
[delete volume metadata key reference]: https://docs.openstack.org/api-ref/block-storage/v3/#delete-a-volume-s-metadata
[Cinder volume metadata key controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_metadata.py#L106-L173
[Cinder volume metadata key schema]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volume_metadata.py#L25-L49
[Cinder metadata not-found errors]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L335-L350
[Cinder volume metadata status checks]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L1293-L1320

[Cinder cascade checks]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L488-L538
[Cinder volume view]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/volumes.py
[Cinder backup view]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/backups.py
[Cinder volume object save]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/objects/volume.py#L395-L442
[Cinder scheduler hints schema]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/schemas/scheduler_hints.py#L23-L78
[Cinder default scheduler filters]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/scheduler/host_manager.py#L45-L52
