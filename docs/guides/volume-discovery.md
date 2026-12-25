# Volume types and availability zones

[Block Storage sandbox](volume.md)

Use the project-scoped Block Storage endpoint to discover a volume type
and availability zone before [creating a volume](volume.md#create-and-provision-a-volume).

## Discover the default volume type

Use `volumetypes.Get(ctx, client, "default").Extract()` in Gophercloud
v2.15.0. It sends `GET /types/default` to the project endpoint and
returns the public `standard` type, which SandStack configures as the
deployment's default volume type. When an administrator sets a [project
default volume
type](volume-microversion-changes.md#project-default-volume-types), the
project reads that type instead. Pass the returned ID to
`volumetypes.Get` for its details.

The built-in types mirror a Cinder deployment with one backend:

| Name | ID | Description | Role |
| --- | --- | --- | --- |
| `standard` | `3190e22a-9606-4cf7-b9bd-4eb5af3dc601` | `null` | Deployment type set as `default_volume_type`, like DevStack's `lvmdriver-1` |
| `__DEFAULT__` | `6f0c2b8e-4d1a-4e7b-9c35-2a8f1d7e5b90` | `Default Volume Type` | Type that the Cinder database migration creates in every deployment |

Clients that need the configured default should read `GET /types/default`
instead of relying on a name, because the default type's name is
deployment configuration. Pass either type's name or UUID in
`volumes.CreateOpts.VolumeType` to create a volume of that type. The
created volume reports the type name. An omitted type, an explicit empty
string, or `null` selects the project default type, or otherwise
`standard`, for blank, image-backed, and backup-backed volumes. A
volume created from a snapshot or a source volume inherits that source's
type instead. An unknown type selector returns `404`. See the [Cinder
default type reference], [Cinder type inheritance], [Cinder default type
migration], and [Gophercloud volume type lookup]. To change the type of an
existing volume, see [Change a volume type](volume-retype.md).

Both reads return `200` with a `volume_type` object containing the
ID, name, description, public flag, and an empty `extra_specs` object.
The UUID detail includes Cinder's legacy public flag for project members.
An unknown ID returns `404`. See the [Cinder type detail reference] and
[Cinder legacy type extension]. The [Cinder type response tests]
cover the public fields and fields controlled by policy.

Type detail decodes the URL selector once. Equivalent encoded UUIDs and
encoded `default` return the same fixture as their canonical forms.
UUID lookup includes the legacy public field; the `default` response
omits it. GET by a type name returns `404`, as does double-encoded UUID
or alias text. See the [Cinder type show controller], [Cinder type lookup],
[Cinder default type lookup], [Cinder legacy type extension], and
[URI equivalence].

### List visible volume types

Use `volumetypes.List(client, nil).AllPages(ctx)` and
`volumetypes.ExtractVolumeTypes` in Gophercloud v2.15.0. The
`GET /types` response contains `standard` and then `__DEFAULT__` in a
`volume_types` array with the same fields as UUID detail. Types created
at runtime come first. Project members see the public types and the
private types their project can access, regardless of the `is_public`
option. `name` and `description` filters have no effect on this member
request. Admin filters are described in [Administer the Block Storage
sandbox](volume-administration.md#list-filters). See the [Cinder type list controller]
and [Gophercloud volume type list options].

Set `Limit: 1` to exercise pagination. A full page includes a
`volume_type_links` entry with the last type ID as the next marker. The
first page returns `standard`, the second returns `__DEFAULT__`, and
the third is empty. `offset` skips types after the marker. As in Cinder,
a marker that is not a type ID is ignored and the list starts from the
first type, and unknown query keys are ignored. A raw `limit=0` yields an
empty array. A non-integer limit returns `400` with
`limit param must be an integer`, a negative limit returns
`limit param must be positive`, and a non-integer offset returns
`offset must be an integer`. See
[repeated parameters](volume-list-filters.md#repeated-parameters). See the [Cinder collection links] and [Cinder type marker
lookup].

`sort=<key>:<dir>` or `sort_key` and `sort_dir` order the list, newest
first by default. The keys are `name`, `id`, `description`, `is_public`,
`qos_specs_id`, `created_at`, `updated_at`, `deleted_at`, and `deleted`.
Ties follow creation time in the first direction. Changing a type or its
QoS spec association sets `updated_at`; a type without one sorts first in
ascending order. The deletion keys are equal for every listed type. A
direction other than `asc` or `desc`, another key, or `sort` with
`sort_key` or `sort_dir` returns `400`. A filter that matches no column
returns an empty list before the key is checked. See the [Cinder type
pagination].

### Read volume type extra specs

Use `volumetypes.ListExtraSpecs` and `volumetypes.GetExtraSpec`. Project
members read `GET /types/{id}/extra_specs` as `{"extra_specs":{}}` for
both types, because Cinder hides backend extra specs such as
`volume_backend_name` from members. A key read returns `404` with
`Volume Type {id} has no extra specs with key {key}.`. The `default` alias
is not resolved here and returns `404`. Creating, updating, or deleting
extra specs returns `403` with Cinder's policy message for a member; an
admin token [changes extra specs](volume-administration.md#extra-specs). See the [Cinder
extra specs controller].

## Discover the storage availability zone

Use `availabilityzones.List(client).AllPages(ctx)` and
`availabilityzones.ExtractAvailabilityZones` from Gophercloud's
Block Storage v3 package. The project endpoint's
`GET /os-availability-zone` returns `200` with one
`availabilityZoneInfo` entry. Its `zoneName` is `nova` and its
`zoneState.available` is `true`. Pass that name in
`volumes.CreateOpts.AvailabilityZone` to select it explicitly and
read the same name from the created volume. See the [Cinder zone
reference], [Cinder zone response], and [Gophercloud zone operations].

## Limit a type to availability zones

The extra spec `RESKEY:availability_zones` holds a comma-separated list of
zones. When the list leaves out `nova`, creating a volume of the type returns
`400` `Volume type is only supported in these availability zones: ['az1',
'az2']`, whatever zone the request names. A copy of a group with such a
volume and a backup restore into a new volume return the same fault. When
the list holds `nova`, a request for another zone returns `400`
`Availability zone '<zone>' is invalid.`. A retype to a type without `nova`
is accepted with `202`, and the volume keeps its type. See the [Cinder zone
selection], [Cinder type zones], and [Cinder retype zones].

The type list filter `extra_specs={"RESKEY:availability_zones":"az1"}`
matches every type whose list holds that text, without regard to case. Other
extra specs match only their whole value. See [Cinder type filters].

## Verification

Run `go test ./...` to check type and zone discovery and volume creation
through Gophercloud. HTTP tests check the discovery response fields, list
pagination, and project scope.

Encoded-path regressions use Gophercloud to read the default and UUID
selectors, then create and provision a volume using the discovered type.
HTTP checks compare canonical and encoded fields, legacy-field presence,
name rejection, double encoding, authentication, and project scope. These
checks follow Cinder `e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, verified
as the latest upstream commit when added. They run against SandStack
without a reference OpenStack deployment.

[Cinder default type reference]: https://docs.openstack.org/api-ref/block-storage/v3/#show-default-volume-type
[Cinder default type migration]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/migrations/versions/921e1a36b076_initial.py#L1061-L1074
[Cinder type marker lookup]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L4761-L4771
[Cinder type filters]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L4474-L4501
[Cinder extra specs controller]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/types_extra_specs.py
[Cinder type show controller]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/types.py#L50-L66
[Cinder type lookup]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/volume/volume_types.py#L172-L184
[Cinder default type lookup]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/volume/volume_types.py#L214-L240
[Cinder legacy type extension]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/volume_type_access.py#L59-L69
[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[Cinder type detail reference]: https://docs.openstack.org/api-ref/block-storage/v3/#show-volume-type-detail
[Cinder type response tests]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/tests/unit/api/v3/test_types_orig.py#L322-L371
[Cinder type inheritance]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/volume/flows/api/create_volume.py#L397-L430
[Cinder type pagination]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2960-L3016
[Cinder type list controller]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/types.py#L76-L123
[Gophercloud volume type lookup]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumetypes/requests.go#L59-L66
[Gophercloud volume type list options]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumetypes/requests.go#L74-L130
[Cinder zone selection]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/flows/api/create_volume.py#L254-L329
[Cinder type zones]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/volume_utils.py#L689-L698
[Cinder retype zones]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L1991-L2000
[Cinder zone reference]: https://docs.openstack.org/api-ref/block-storage/v3/#list-availability-zone-information
[Cinder zone response]: https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/views/availability_zones.py#L20-L30
[Gophercloud zone operations]: https://github.com/gophercloud/gophercloud/tree/v2.15.0/openstack/blockstorage/v3/availabilityzones
[Cinder collection links]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/common.py#L297-L350

## API extensions

`GET /extensions` returns `200` with the 32 standard extensions Cinder
loads by default, each with `name`, `alias`, `description`, `updated`,
and an empty `links` array. `GET /extensions/{alias}` returns one as
`{"extension": {...}}`, or `404` `The resource could not be found.` The
list is ordered by Cinder module name; Cinder's own order follows its
file system. Gophercloud's `common/extensions` package reads both routes.
See the [Cinder extensions resource] and [Cinder standard extensions].

[Cinder extensions resource]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/extensions.py#L80-L108
[Cinder standard extensions]: https://github.com/openstack/cinder/tree/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib
