# Metadata definition namespaces in the image sandbox

[Image sandbox](image.md)

SandStack serves Glance metadata definition namespaces and their resource type
associations. The catalogue starts
empty, because Glance loads the shipped definitions only through
`glance-manage db_load_metadefs`, and a reset empties it again. Gophercloud
v2.15.0 has no metadata definition calls. See the [Glance namespace
controller].

## Routes

| Route | Result |
| --- | --- |
| `GET /image/v2/metadefs/namespaces` | `200` with `namespaces`, `first`, `schema`, and `next` for a full page |
| `POST /image/v2/metadefs/namespaces` | `201` with the namespace and a `Location` header |
| `GET /image/v2/metadefs/namespaces/{namespace}` | `200` |
| `PUT /image/v2/metadefs/namespaces/{namespace}` | `200` |
| `DELETE /image/v2/metadefs/namespaces/{namespace}` | `204` |
| `GET /image/v2/schemas/metadefs/namespace` | `200` with the namespace schema |
| `GET /image/v2/schemas/metadefs/namespaces` | `200` with the list schema |
| `GET /image/v2/metadefs/resource_types` | `200` with `resource_types` |
| `GET /image/v2/metadefs/namespaces/{namespace}/resource_types` | `200` with `resource_type_associations` |
| `POST /image/v2/metadefs/namespaces/{namespace}/resource_types` | `201` with the association |
| `DELETE /image/v2/metadefs/namespaces/{namespace}/resource_types/{resource_type}` | `204` |
| `GET /image/v2/schemas/metadefs/resource_type` | `200` with the association schema |
| `GET /image/v2/schemas/metadefs/resource_types` | `200` with the association list schema |

A namespace holds `namespace`, the optional `display_name` and `description`,
`visibility` (`private` by default, or `public`), `protected` (`false` by
default), `owner` (the caller's project by default), `created_at`,
`updated_at`, `self`, and `schema`. Names are unique across all projects. A
name containing `/` can be stored but its detail route returns `404`.

`PUT` replaces the namespace: an omitted `display_name` or `description` is
removed, and omitted `visibility`, `protected`, and `owner` return to their
defaults, with the owner taken from the caller. The response carries the
`updated_at` from before the update; the next read shows the new time.
`protected` blocks `DELETE` only. See the [Glance namespace database].

## Resource type associations

An association holds `name`, the optional `prefix` and `properties_target`,
`created_at`, and `updated_at`. The first association with a name adds that
resource type to `GET /image/v2/metadefs/resource_types`, which lists every
resource type to any project, including those of invisible namespaces. A
resource type stays after its associations or namespaces are removed. A
namespace name can be associated once per resource type; `protected` blocks
removing an association but not adding one. Namespace detail and list
responses include non-empty `resource_type_associations`. The `resource_type`
query on detail prefixes only properties and object members, which SandStack
does not store. See the [Glance resource type controller] and the
[Glance association database].

## Nested content

A namespace create body can carry `resource_type_associations`. They are
stored, and the `201` response echoes the request's members rather than the
stored times. A repeated name returns `409` and removes the new namespace; a
`protected` namespace is kept with the associations added before the repeat,
because Glance cannot remove it. An item without a `name` returns `500`.
Unknown item members are ignored.

SandStack stores no objects, properties, or tags. An empty `objects`, `tags`,
or `properties` member is accepted and echoed in the `201` response. A
non-empty one returns `400` with `SandStack does not store metadata definition
objects, properties, or tags.`, and nothing is created. Glance would store it
instead. Update ignores all nested members, as Glance does, after checking
their JSON type and the association items. The inner structure of objects,
properties, and tags is not validated, so SandStack does not return the schema
errors Glance has for it.

## List namespaces

`limit` defaults to 25 and is capped at 1000. `marker` is a namespace name.
`sort_dir` is `desc` by default, or `asc`. `sort_key` is `created_at` by
default; `namespace`, `display_name`, `description`, `visibility`,
`protected`, `owner`, and `updated_at` break ties by creation order, and
`id` sorts by creation order. `visibility` filters by `public` or `private`.
`resource_types` takes comma-separated names and keeps namespaces associated
with any of them. Sorting by text compares code points; a Glance database may
collate differently.

## Authorization

| Rule | Routes | Allowed without `admin` |
| --- | --- | --- |
| `get_metadef_namespaces`, `list_metadef_resource_types` | list | `reader` |
| `get_metadef_namespace` | detail | `reader` on an owned or `public` namespace |
| `add_metadef_namespace`, `modify_metadef_namespace`, `delete_metadef_namespace` | create, update, delete | none |
| `list_metadef_resource_types` | resource type list | `reader` |
| `list_metadef_resource_types`, `get_metadef_resource_type` | association list | `reader` on an owned or `public` namespace |
| `add_metadef_resource_type_association`, `remove_metadef_resource_type_association` | association create and delete | none |

A project sees its own and `public` namespaces; `admin` sees every one. A
refused rule returns `403`, or `404` when the caller also fails
`get_metadef_namespace`. See the [Glance metadata definition rules] and the
[Glance metadata definition policy].

## Errors

| Condition | Status | Explanation |
| --- | --- | --- |
| Missing namespace on detail or as `marker` | `404` | `Metadata definition namespace=<name> was not found.` |
| Invisible namespace on detail | `404` | `The resource could not be found.` |
| Invisible `marker` | `403` | `Forbidding request, metadata definition namespace=<name> is not visible.` |
| Missing or invisible namespace on update or delete | `404` | `Namespace <name> not found` |
| Missing or invisible namespace on an association route | `404` | `Namespace <name> not found` |
| Repeated association | `409` | `The metadata definition resource-type association of resource-type=<type> to namespace=<name> already exists.` |
| Removal of a missing association | `404` | `Failed to find resource type <type> to delete` |
| Removal from a protected namespace | `403` | `Metadata definition resource-type-association <type> is protected and cannot be deleted.` |
| Delete of a protected namespace | `403` | `Metadata definition namespace <name> is protected and cannot be deleted.` |
| Create with a used name | `409` | `The metadata definition namespace=<name> already exists.` |
| Rename to a used name | `409` | `Invalid update. It would result in a duplicate metadata definition namespace with the same name of <name>` |
| Four-byte character in a text member | `400` | `Couldn't create metadata namespace: ...` or `Couldn't update metadata namespace: ...` |
| `created_at` or `updated_at` in an association body | `403` | `Attribute '<name>' is read-only.` |
| `self`, `schema`, `created_at`, or `updated_at` in a namespace body | `403` | `Attribute '<name>' is read-only.` |
| Body that does not match the schema | `400` | `Provided object does not match schema 'namespace': ...` or `'resource_type_association': ...` |
| Negative `limit` | `400` | `limit param must be positive` |
| Unknown `sort_dir` or `visibility` | `400` | `Invalid sort direction: <value>` or `Invalid visibility value: <value>` |

Glance fails with `500` for a `limit` that is not an integer, an unknown
`sort_key`, and a detail request whose query lacks `resource_type`, such as
`?verbose=1`. SandStack returns `500` for these too, with its own
explanation. Errors use the [image error format](image.md#error-responses).
The request body is limited to 64 KiB, a SandStack limit.

[Glance namespace controller]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_namespaces.py
[Glance resource type controller]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_resource_types.py
[Glance association database]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/metadef_api/resource_type_association.py
[Glance namespace database]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/metadef_api/namespace.py
[Glance metadata definition rules]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/policies/metadef.py
[Glance metadata definition policy]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/policy.py
