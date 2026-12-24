# Admin-only Block Storage APIs

[Block Storage sandbox](volume.md)

Cinder added several operator APIs in microversions 3.7 to 3.32. Their
default policy is `rule:admin_api`, so a project member token can only reach
the refusal. SandStack serves these routes for clients that need to see the
same status codes and fault messages a member receives from Cinder. It
stores no clusters, workers, or log levels, and it never manages backend
storage objects. An admin token receives answers from that state: see the
[lists](#administrator-lists), [manage
requests](#manage-requests-by-an-admin), [cluster
changes](#cluster-changes-by-an-admin), [worker
cleanup](#worker-cleanup-by-an-admin), and [log
levels](#log-level-changes-by-an-admin).
Volume type management, quota set changes, admin actions, and
`all_tenants` lists are served for admin tokens instead; see [Administer the Block Storage
sandbox](volume-administration.md). See [Block Storage policy](volume-policy.md).

## Routes and checks

Each route returns the generic `404` `itemNotFound` fault with the message
`The resource could not be found.` when the request version is below the
route's microversion. At or above that version, the checks run in the
order shown. A refused request returns `403` `forbidden` with the message
`Policy doesn't allow <rule> to be performed.`

| Route | Microversion | Order of checks | Policy rule |
| --- | --- | --- | --- |
| `GET /clusters`, `GET /clusters/detail` | 3.7 | version, policy | `clusters:get_all` |
| `GET /clusters/{name}` | 3.7 | version, policy | `clusters:get` |
| `PUT /clusters/enable`, `PUT /clusters/disable` | 3.7 | version, schema, policy | `clusters:update` |
| `GET /manageable_volumes`, `GET /manageable_volumes/detail` | 3.8 | version, policy | `volume_extension:list_manageable` |
| `GET /manageable_snapshots`, `GET /manageable_snapshots/detail` | 3.8 | version, policy | `snapshot_extension:list_manageable` |
| `POST /manageable_volumes` | 3.8 | schema, version, policy | `volume_extension:volume_manage` |
| `POST /manageable_snapshots` | 3.8 | schema, version, volume lookup, policy | `snapshot_extension:snapshot_manage` |
| `GET /os-volume-manage`, `GET /os-volume-manage/detail` | 3.0 | policy | `volume_extension:list_manageable` |
| `GET /os-snapshot-manage`, `GET /os-snapshot-manage/detail` | 3.0 | policy | `snapshot_extension:list_manageable` |
| `POST /os-volume-manage` | 3.0 | schema, policy | `volume_extension:volume_manage` |
| `POST /os-snapshot-manage` | 3.0 | schema, volume lookup, policy | `snapshot_extension:snapshot_manage` |
| `POST /workers/cleanup` | 3.24 | version, schema, policy | `workers:cleanup` |
| `PUT /os-services/set-log`, `PUT /os-services/get-log` | 3.32 | version, schema, policy | `volume_extension:services:update` |

The list and show routes check the policy before query parameters or the
cluster name, so a member's filters and unknown names still return `403`.

The manage routes validate the body before the version check. An
invalid body returns `400` at any microversion, and a valid body below 3.8
returns `404`. The volume manage schema accepts `cluster` only from 3.16.
Snapshot manage then looks up `volume_id` in the token's project. For a
member, an unknown or foreign volume returns `404` with `Volume <id> could not be
found.` before the policy refusal.

## Manage requests by an admin

`POST /os-volume-manage` and `POST /manageable_volumes` check, after the
policy and in this order:

1. Exactly one of `host` and `cluster` from 3.16, or `host` below it
   (`400`).
2. The `volume_type` name or ID (`400` `Invalid volume type: Cannot find
   requested '<type>' volume type`).
3. A `ref` `source-name` of `volume-<id>` that names a volume SandStack
   holds (`400` `Invalid volume: Unable to manage existing volume. The volume
   is already managed`). A string `ref` containing `source-name`, or a
   `source-name` that is not a string, returns `500` as in Cinder.
4. The requested or default type's encryption (`400` `Invalid volume type:
   Managing to an encrypted volume type is not supported.`).
5. The volume service: an unknown host or any cluster returns `400` `Host
   '<host>' not found` or `Cluster '<cluster>' not found`, and a disabled
   service `400` `Service is unavailable at this time.`

`POST /os-snapshot-manage` and `POST /manageable_snapshots` find the volume
in any project. A volume that was never scheduled returns `404`, a disabled
service `400`, and a volume in `maintenance` or `error`, or one that is
migrating, `400` `Invalid volume: <reason>`.

A request that passes every check returns `202`. A volume has status
`creating`, size 0, and the request's name and description (trimmed),
metadata and `bootable`. It belongs to the caller's project and counts in
the volume quota; an exhausted quota returns `413`. A snapshot belongs to
the caller's project and takes the volume's size. Its response uses the
[Cinder base snapshot view], which at every microversion omits
`group_snapshot_id`, `user_id` and `consumes_quota`. See the [Cinder volume
manage controller flow] and [Cinder snapshot manage controller flow].

[Cinder base snapshot view]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/views/snapshots.py#L46-L74

A volume keeps the `availability_zone` the request names, as Cinder does
without checking it, or gets `nova`. Another volume cannot be made from one
in an unknown zone, or from its snapshot: creation returns `400`
`Availability zone '<zone>' is invalid.`, or `Invalid input received: Volume
must be in the same availability zone as the source volume` (`as the
snapshot`) when the request names `nova`. See the [Cinder zone selection].

The request then waits for a control:

- `/_sandstack/volume/volumes/{id}/complete-create` stands for a backend
  that found the reference: the volume becomes `available`, with the size of
  the unmanaged volume it names, or 1 otherwise. `PUT .../{id}/fault` leaves
  it in `error`.
- `/_sandstack/volume/snapshots/{id}/complete-create` makes the snapshot
  `available`, and `.../fail-create` leaves it in `error`.

`complete-create` returns `409` for either resource when the backend object
is gone or its size exceeds the quota. The resource then ends in `error`.

With `SANDSTACK_COMPLETE_VOLUME_OPERATIONS=true` both finish at once. A
reference that names no [unmanaged volume](#unmanaged-volumes-and-snapshots)
ends in `error`, as the [Cinder LVM driver] does. A volume that no backend can
take also ends in `error`. An `error` volume keeps size 0 and can be deleted.

## Unmanaged volumes and snapshots

`os-unmanage` leaves the backend object, as the [Cinder LVM driver] does:
`volume-<id>` for a volume and `_snapshot-<id>` for a snapshot. To manage it
again, send `"ref": {"source-name": "<name>"}`; a snapshot also accepts the
name as a string. The driver has no `source-id`, so that reference is unknown.
When the request completes, the new resource takes the backend object's size,
and the name leaves the manageable lists as an unmanaged entry. A size over
the gigabytes quota ends in `error` and keeps the object. A volume and a
snapshot name can each be managed as either kind. Reset forgets them.

[Cinder list pagination]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_utils.py#L869-L926
[Cinder zone selection]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L255-L353
[Cinder volume manage checks]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2006-L2132
[Cinder volume manage controller flow]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_manage.py#L46-L173
[Cinder snapshot manage controller flow]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/snapshot_manage.py#L44-L107
[Cinder LVM driver]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/drivers/lvm.py#L663-L715

## Cluster changes by an admin

`PUT /clusters/enable` and `/clusters/disable` return `404` `Cluster
{'binary': 'cinder-volume', 'name': '<name>'} could not be found.` with the
request's `binary`, shown as `None` when it is `null`.

## Administrator lists

- `GET /clusters` and `/clusters/detail` return `{"clusters": []}`. An
  unknown filter returns `400` `Invalid input received: Invalid filter keys:
  <keys>`, and `is_up` or `disabled` must be a boolean. The replication
  filters are accepted from 3.26.
- `GET /clusters/{name}` returns `404` `Cluster {'binary': 'cinder-volume',
  'name': '<name>'} could not be found.`
- `GET /manageable_volumes`, `/manageable_snapshots`, and their `/detail`
  forms need `host`, or `cluster` from 3.17. Without exactly one, they return
  `400` `Invalid input received: One and only one of cluster and host must be
  set.`, or `Host field is missing.` below 3.17. Invalid `limit`, `offset`,
  and sort parameters return `400`; the sort keys are `reference` and `size`.
  An unknown host returns `404` `Service cinder-volume could not be found on
  host <host>.`, a cluster `404` `Service cinder-volume could not be found.`,
  and a disabled service `400`.

The volume list has every volume the backend holds, and the snapshot list
every snapshot, in all projects. An entry has `reference`, `size`, and
`safe_to_manage`; a snapshot entry also has `source_reference`, naming its
volume, or `null` once the backend no longer holds that volume. The `/detail`
forms add `reason_not_safe`, `cinder_id`, and `extra_info`. A managed entry is
unsafe with `already managed`. Volumes that are creating, managing, in
`error`, or were never scheduled have no backend object. The default sort is
`reference` descending, the limit is 1000, and `marker` is the JSON of an
entry's `reference`; see [Cinder list pagination]. A marker that is not JSON
or names no entry returns `400`.

For `/workers`, only `POST /workers/cleanup` does anything. `GET` and `POST
/workers` and `GET`, `PUT`, and `DELETE /workers/{id}`, including
`/workers/cleanup`, return `404` `itemNotFound` with `The resource could not
be found.`

See the [cluster list], [manageable list], [service lookup], and [worker
routes].

[cluster list]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/clusters.py#L35-L108
[manageable list]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/resource_common_manage.py#L44-L76
[service lookup]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2006-L2044
[worker routes]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/router.py#L314-L317

## Worker cleanup by an admin

An admin token receives `202` from `POST /workers/cleanup` with
`cleaning`, the services that receive the request, and an empty
`unavailable`. Each entry has `id`, `host`, `binary`, and a `null`
`cluster_name`. The `id` values `1`, `2`, and `3` belong to the scheduler,
volume, and backup services of [the service list](volume-backend.md).

As in Cinder, `is_up` defaults to false and then selects only services
that are down, so `cleaning` is empty unless `is_up` is true. `host`,
`binary`, and `disabled` narrow the selection. A `cluster_name` matches no
service, and a `service_id` matches none because Cinder filters services
on a column they do not have. An empty `service_id` returns `500`.

A `resource_type` other than `Volume` or `Snapshot` in any case returns
`400` `Invalid input received: Resource type <Type> not valid, must be
Volume or Snapshot`. Cinder joins the two names in no fixed order. SandStack
has no pending workers, so a `resource_id` without `service_id`,
`cluster_name`, or `host` returns `400` with Cinder's tuple formatted
message `('There is no resource with UUID %s pending cleanup.', '<id>')`.
Cleanup changes nothing. See the [Cinder cleanup scheduler] and the
[Cinder service query].

## Log level changes by an admin

An admin token receives `202` with an empty body from `PUT
/os-services/set-log`, and nothing changes because the sandbox has no
loggers. As in Cinder, a request without `level` returns `400` `Invalid
input received:  is not a valid log level.` when `binary` selects the API
service: it is absent, empty, `*`, or `cinder-api`. It returns `202` for
the other binaries. See the [Cinder log level check].

`get-log` returns `200` with a `log_levels` entry per matching service, each
with empty `levels` because the sandbox has no loggers. No `binary`, or `*`,
reports `cinder-api` and then the scheduler, volume, and backup services.
`cinder-api` reports only that entry. `server` selects services by host and
keeps the `cinder-api` entry only when it equals `sandstack`. See the [Cinder
log level actions].

[Cinder log level actions]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/services.py#L170-L240

## Request bodies

Body parsing runs before every other check on the routes that take a body.
A non-JSON media type returns `415` `badMediaType` with `Unsupported
Content-Type`, and invalid JSON returns `400` `badRequest` with `Malformed
request body`. Cinder passes no body to a request without a body or
without `Content-Type`, and its schema check then fails with Cinder's
generic `500` `computeFault`. SandStack returns that `500` once the schema
step is reached.

Schema failures return `400` `badRequest`. SandStack reports the first
failure in the order jsonschema 4.26.0 checks the Cinder schema: keywords
in schema order and properties in schema order. Field failures use
`Invalid input for field/attribute <field>. Value: <value>. <reason>`,
where `<field>` is the innermost property. Failures on the whole body,
such as a missing required field at the top level, carry the jsonschema
message alone. These exceptions follow Cinder's format checkers:

- A cluster `name` of only whitespace returns `An invalid 'name' value was
  provided. The 'name' can not be empty.`
- A `set-log` `level` other than `INFO`, `WARNING`, `ERROR`, or `DEBUG` in
  any case returns `Invalid input received: <level> is not a valid log
  level.` A `null` level is reported with an empty level.
- A `disabled_reason` that is empty after trimming whitespace, or longer
  than 255 characters, fails as `is not a 'disabled_reason'`.

A manage `description` with a control character, such as a tab, or a
character outside the Basic Multilingual Plane fails Cinder's
[description pattern], and the message ends with the
[full pattern](volume-groups.md#request-bodies).

[description pattern]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/validation/parameter_types.py#L28-L117

## Gophercloud

Gophercloud v2.15.0 has a client only for volume manage:
`manageablevolumes.ManageExisting`. Set `ServiceClient.Microversion` to
`3.8` or later to receive the `202`, or the `403` for a member. Below 3.8, the request receives `404`
when its body is valid. Use `gophercloud.ResponseCodeIs` to check the
status. The other routes have no Gophercloud client in that release.

## Verification

Raw HTTP tests check each route below and at its microversion, with valid
and invalid bodies, the fault kind and message, and the version headers.
They also check accepted manage requests with controls and with completed
operations, and managing unmanaged volumes and snapshots again with their
list entries, paging, and reset.
Gophercloud tests check the manage-volume refusal, its version handling and
an accepted request. These checks are derived from Cinder
`e44a02bac805e89eacaf0cf0c0837396c1d94f75`, verified as the latest upstream
commit when added. They run against SandStack without a reference
OpenStack deployment.

See the [Cinder cluster controller], [Cinder cluster routes], [Cinder
cluster schemas], [Cinder manageable list check], [Cinder volume manage
controller], [Cinder snapshot manage controller], [Cinder volume manage
schema], [Cinder snapshot manage schema], [Cinder worker controller],
[Cinder worker schema], [Cinder log level controller], [Cinder log level
schemas], [Cinder log level check], [Cinder policy fault], [Cinder
version dispatch], [Cinder body parsing], [Cinder schema decorator],
[Cinder schema error format], [Cinder name format], [Cinder fault wrapper],
[Gophercloud manage existing], and [OpenStack dependency constraints].

[Cinder cluster controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/clusters.py#L35-L162
[Cinder cluster routes]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/router.py#L184-L194
[Cinder cluster schemas]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/clusters.py#L25-L47
[Cinder manageable list check]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/resource_common_manage.py#L39-L85
[Cinder volume manage controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_manage.py#L32-L39
[Cinder snapshot manage controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/snapshot_manage.py#L41-L93
[Cinder volume manage schema]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volume_manage.py#L24-L51
[Cinder snapshot manage schema]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/snapshot_manage.py#L23-L42
[Cinder worker controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/workers.py#L40-L47
[Cinder worker schema]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/workers.py#L23-L36
[Cinder cleanup scheduler]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py#L577-L635
[Cinder service query]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L794-L854
[Cinder log level controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/services.py#L188-L240
[Cinder log level schemas]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/services.py#L43-L63
[Cinder log level check]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/utils.py#L786-L795
[Cinder policy fault]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L164-L165
[Cinder version dispatch]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1001-L1010
[Cinder body parsing]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L836-L895
[Cinder schema decorator]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/__init__.py#L27-L66
[Cinder schema error format]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L439-L453
[Cinder name format]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L139-L147
[Cinder fault wrapper]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/middleware/fault.py#L45-L79
[Gophercloud manage existing]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/manageablevolumes/requests.go#L49-L61
[OpenStack dependency constraints]: https://github.com/openstack/requirements/blob/9df5a54ec1a9c0dce52031fdf4490b33c6ddd4ab/upper-constraints.txt#L537
