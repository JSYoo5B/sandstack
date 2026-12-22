# Host aggregates in the Compute sandbox

[Compute sandbox](compute.md)

Use an administrator token to create, read, rename, and delete host
aggregates. This guide follows Nova at commit
`441df858f0e2ac98f571143797c17c40e5bf21a4`.

The sandbox starts without aggregates, and reset removes them. Aggregate
IDs start at `1` and are not reused until reset. Gophercloud v2.15.0
`aggregates.Create`, `List`, `Get`, `Update`, and `Delete` cover these
operations. See the [Nova aggregates API].

## Requests and responses

| Request | Body | Response |
| --- | --- | --- |
| `GET /os-aggregates` | | `200` with `aggregates` |
| `POST /os-aggregates` | `name`, optional `availability_zone` | `200` without `hosts` and `metadata` |
| `GET /os-aggregates/{id}` | | `200` with `aggregate` |
| `PUT /os-aggregates/{id}` | `name`, `availability_zone`, or both | `200` with `aggregate` |
| `DELETE /os-aggregates/{id}` | | `200` with an empty body |

An aggregate has `id`, `name`, `availability_zone`, `hosts`, `metadata`,
`created_at`, `updated_at`, `deleted`, and `deleted_at`, and from
microversion 2.41 `uuid`. `hosts` is `[]`. `availability_zone` repeats
`metadata.availability_zone` and is `null` without it. Query parameters
are ignored.

Names and zones are at most 255 printable characters, and surrounding
spaces are removed from stored names. A zone cannot contain `:`. A zone,
and a name on create, cannot start or end with a space; a name on update
can.
See the [Nova aggregate schemas].

## Errors and update order

- A name that another aggregate has returns `409` with
  `Aggregate {name} already exists.` Names are compared exactly.
- An unknown ID returns `404` with `Aggregate {id} could not be found.`,
  and an ID that is not an integer returns `400`.
- An update with `"availability_zone": null` returns `400` with
  `Cannot update aggregate {id}. Reason: Aggregate {name} does not support
  empty named availability zone.`

An update renames before it changes the zone, so a rename in the same
request stays when the zone is refused. A rename stores `updated_at`. A
zone change returns a new `updated_at` that later reads do not show,
because Nova stores it as metadata. See the [Nova aggregate update].

## Policy

All five operations require the `admin` role by default, through the
`os_compute_api:os-aggregates:index`, `create`, `show`, `update`, and
`delete` rules. See the [Nova aggregate policies].

## Omissions

The `add_host`, `remove_host`, and `set_metadata` actions and image
caching are not implemented. An aggregate therefore has no hosts and does
not change [availability zones](compute-availability-zones.md) or
scheduling.

[Nova aggregates API]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/aggregates.py#L51-L174
[Nova aggregate schemas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/aggregates.py#L19-L77
[Nova aggregate update]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6836-L6855
[Nova aggregate policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/aggregates.py
