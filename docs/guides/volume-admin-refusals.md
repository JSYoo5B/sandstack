# Admin-only Block Storage APIs

[Block Storage sandbox](volume.md)

Cinder added several operator APIs in microversions 3.7 to 3.32. Their
default policy is `rule:admin_api`, so a project member token can only reach
the refusal. SandStack serves these routes for clients that need to see the
same status codes and fault messages a member receives from Cinder. It
stores no clusters, workers, or log levels, and it never manages backend
storage objects. An admin token receives the same refusal on these routes,
except the [lists](#administrator-lists), [worker
cleanup](#worker-cleanup-by-an-admin), and [log level
changes](#log-level-changes-by-an-admin).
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
| `POST /workers/cleanup` | 3.24 | version, schema, policy | `workers:cleanup` |
| `PUT /os-services/set-log`, `PUT /os-services/get-log` | 3.32 | version, schema, policy | `volume_extension:services:update` |

The list and show routes check the policy before query parameters or the
cluster name, so a member's filters and unknown names still return `403`.

The two manage routes validate the body before the version check. An
invalid body returns `400` at any microversion, and a valid body below 3.8
returns `404`. The volume manage schema accepts `cluster` only from 3.16.
Snapshot manage then looks up `volume_id` in the token's project. An
unknown or foreign volume returns `404` with `Volume <id> could not be
found.` before the policy refusal.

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
  and a disabled service `400`. Otherwise the list is empty, because the
  backend holds nothing that Block Storage does not manage.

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
the other binaries. `get-log` returns the policy refusal to an admin too,
because SandStack has no log levels to report. See the [Cinder log level
check].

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

SandStack does not check the printable-character pattern of the manage
`description` fields.

## Gophercloud

Gophercloud v2.15.0 has a client only for volume manage:
`manageablevolumes.ManageExisting`. Set `ServiceClient.Microversion` to
`3.8` or later to receive the `403`. Below 3.8, the request receives `404`
when its body is valid. Use `gophercloud.ResponseCodeIs` to check the
status. The other routes have no Gophercloud client in that release.

## Verification

Raw HTTP tests check each route below and at its microversion, with valid
and invalid bodies, the fault kind and message, and the version headers.
A Gophercloud test checks the manage-volume refusal and its version
handling. These checks are derived from Cinder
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
