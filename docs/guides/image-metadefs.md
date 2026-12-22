# Metadata definition namespaces in the image sandbox

[Image sandbox](image.md)

SandStack serves Glance metadata definition namespaces. The catalogue starts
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

## Nested content

SandStack stores no objects, properties, tags, or resource type
associations. On create, an empty `objects`, `tags`,
`resource_type_associations`, or `properties` member is accepted and echoed
in the `201` response. A non-empty one returns `400` with
`SandStack does not store metadata definition objects, properties, tags, or
resource type associations.`, and nothing is created. Glance would store it
instead. Update ignores these members, as Glance does, after checking their
JSON type. Their inner structure is not validated, so SandStack does not
return the schema errors Glance has for it.

## List namespaces

`limit` defaults to 25 and is capped at 1000. `marker` is a namespace name.
`sort_dir` is `desc` by default, or `asc`. `sort_key` is `created_at` by
default; `namespace`, `display_name`, `description`, `visibility`,
`protected`, `owner`, and `updated_at` break ties by creation order, and
`id` sorts by creation order. `visibility` filters by `public` or `private`.
Because there are no associations, any `resource_types` value returns an
empty list. Sorting by text compares code points; a Glance database may
collate differently.

## Authorization

| Rule | Routes | Allowed without `admin` |
| --- | --- | --- |
| `get_metadef_namespaces`, `list_metadef_resource_types` | list | `reader` |
| `get_metadef_namespace` | detail | `reader` on an owned or `public` namespace |
| `add_metadef_namespace`, `modify_metadef_namespace`, `delete_metadef_namespace` | create, update, delete | none |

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
| Delete of a protected namespace | `403` | `Metadata definition namespace <name> is protected and cannot be deleted.` |
| Create with a used name | `409` | `The metadata definition namespace=<name> already exists.` |
| Rename to a used name | `409` | `Invalid update. It would result in a duplicate metadata definition namespace with the same name of <name>` |
| Four-byte character in a text member | `400` | `Couldn't create metadata namespace: ...` or `Couldn't update metadata namespace: ...` |
| `self`, `schema`, `created_at`, or `updated_at` in a body | `403` | `Attribute '<name>' is read-only.` |
| Body that does not match the schema | `400` | `Provided object does not match schema 'namespace': ...` |
| Negative `limit` | `400` | `limit param must be positive` |
| Unknown `sort_dir` or `visibility` | `400` | `Invalid sort direction: <value>` or `Invalid visibility value: <value>` |

Glance fails with `500` for a `limit` that is not an integer, an unknown
`sort_key`, and a detail request whose query lacks `resource_type`, such as
`?verbose=1`. SandStack returns `500` for these too, with its own
explanation. Errors use the [image error format](image.md#error-responses).
The request body is limited to 64 KiB, a SandStack limit.

[Glance namespace controller]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_namespaces.py
[Glance namespace database]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/metadef_api/namespace.py
[Glance metadata definition rules]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/policies/metadef.py
[Glance metadata definition policy]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/policy.py
