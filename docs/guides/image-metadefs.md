# Metadata definition namespaces in the image sandbox

[Image sandbox](image.md)

SandStack serves Glance metadata definition namespaces, their resource type
associations, their properties, objects, and tags. The catalogue starts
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
| `GET /image/v2/metadefs/namespaces/{namespace}/properties` | `200` with `properties`, keyed by name |
| `POST /image/v2/metadefs/namespaces/{namespace}/properties` | `201` with the property |
| `DELETE /image/v2/metadefs/namespaces/{namespace}/properties` | `204` |
| `GET`, `PUT`, `DELETE /image/v2/metadefs/namespaces/{namespace}/properties/{property}` | `200`, `200`, `204` |
| `GET /image/v2/schemas/metadefs/property` | `200` with the property schema |
| `GET /image/v2/schemas/metadefs/properties` | `200` with the property list schema |
| `GET /image/v2/metadefs/namespaces/{namespace}/objects` | `200` with `objects` and `schema` |
| `POST /image/v2/metadefs/namespaces/{namespace}/objects` | `201` with the object |
| `DELETE /image/v2/metadefs/namespaces/{namespace}/objects` | `204` |
| `GET`, `PUT`, `DELETE /image/v2/metadefs/namespaces/{namespace}/objects/{object}` | `200`, `200`, `204` |
| `GET /image/v2/schemas/metadefs/object` | `200` with the object schema |
| `GET /image/v2/schemas/metadefs/objects` | `200` with the object list schema |
| `GET /image/v2/metadefs/namespaces/{namespace}/tags` | `200` with `tags` |
| `POST /image/v2/metadefs/namespaces/{namespace}/tags` | `201` with `tags` |
| `DELETE /image/v2/metadefs/namespaces/{namespace}/tags` | `204` |
| `GET`, `POST`, `PUT`, `DELETE /image/v2/metadefs/namespaces/{namespace}/tags/{tag}` | `200`, `201`, `200`, `204` |
| `GET /image/v2/schemas/metadefs/tag` | `200` with the tag schema |
| `GET /image/v2/schemas/metadefs/tags` | `200` with the tag list schema |

A namespace holds `namespace`, the optional `display_name` and `description`,
`visibility` (`private` by default, or `public`), `protected` (`false` by
default), `owner` (the caller's project by default), `created_at`,
`updated_at`, `self`, and `schema`. Names are unique across all projects. A
name containing `/` can be stored but its detail route returns `404`.

`PUT` replaces the namespace: an omitted `display_name` or `description` is
removed, and omitted `visibility`, `protected`, and `owner` return to their
defaults, with the owner taken from the caller. The response carries the
`updated_at` from before the update; the next read shows the new time. It
also omits `resource_type_associations`, which the namespace keeps.
`protected` blocks `DELETE` only. See the [Glance namespace database].

## Resource type associations

An association holds `name`, the optional `prefix` and `properties_target`,
`created_at`, and `updated_at`. The first association with a name adds that
resource type to `GET /image/v2/metadefs/resource_types`, which lists every
resource type to any project, including those of invisible namespaces. A
resource type stays after its associations or namespaces are removed. A
namespace name can be associated once per resource type; `protected` blocks
removing an association but not adding one. Namespace detail and list
responses include non-empty `resource_type_associations`. See the [Glance resource type controller] and the
[Glance association database].

## Properties

A property has `title`, `type`, and optionally the other members of the
property schema. Glance models it before storing it: `default` becomes a
string (`null` for an array or object), and `minimum`, `maximum`, and the
length and item limits become integers. A nested create also accepts
`confidential`, converting an integer or a word such as `yes` or `off` to a
boolean. `POST` and `PUT` require `name`;
`PUT` replaces the property and may rename it. `protected` blocks deleting a
property or all properties, not adding or updating one. Deleting all
properties checks the `delete_metadef_namespace` rule.

Namespace detail includes non-empty `properties`. With
`?resource_type=<type>`, each name gets that association's `prefix`. On a
property detail, the same query requires the requested name to start with the
prefix and looks up the rest. See the [Glance property controller] and the
[Glance property model].

## Objects

An object has `name`, unique in its namespace, and optionally `description`,
`required`, and `properties`. A detail or list response always carries
`required` and `properties`, empty when unset; create and update responses
echo only the members of the request. `required` is stored as comma-separated
text, so a name containing a comma comes back split. `PUT` replaces the object
and may rename it, and its response carries the earlier `updated_at`. The list
returns every object in creation order: `limit`, `sort_dir`, and `visibility`
are validated, and they, `marker`, and `sort_key` have no effect. `protected`
blocks deleting one object or all of them, and deleting all checks the
`delete_metadef_namespace` rule. Namespace detail includes non-empty
`objects`, with `required` and property names prefixed for
`?resource_type=<type>`. See the [Glance object controller].

## Tags

A tag has `name`, unique in its namespace, `created_at`, and `updated_at`.
`POST` on a tag path creates that tag without a body. `POST` on the
collection replaces all tags with the given ones, or adds to them when
`X-Openstack-Append` is true. A repeated name returns `409` and changes
nothing, an empty list changes nothing, and a body without `tags` returns
`500`. The collection create does not check for four-byte characters or the
80-character limit, and replaces tags of a `protected` namespace. The list
returns names only, newest first by default. It takes `limit`, `marker` (a
tag name), `sort_dir`, and `sort_key` (`created_at`, `name`, `updated_at`,
`id`, or `namespace_id`; another key returns `500`). `PUT` renames the tag,
and its response carries the earlier `updated_at`. `protected` blocks
deleting one tag or all of them; deleting all checks
`delete_metadef_namespace` and `delete_metadef_tags`. Namespace detail
includes non-empty `tags`, newest first. See the [Glance tag controller] and
the [Glance tag database].

## Nested content

A namespace create body can carry `resource_type_associations`, `objects`,
`tags`, and `properties`, stored in that order. They are stored, and the `201` response echoes the request's
association members rather than the stored times. A repeated association name
returns `409` and removes the new namespace; a `protected` namespace is kept
with the associations added before the repeat, because Glance cannot remove
it. A property that fails the four-byte or non-ASCII `default` check returns
`400`, and the namespace stays with everything added before it. A repeated
object or tag name returns `409` and removes the new namespace unless it is
`protected`. A nested object with `self` returns `500` and leaves the
namespace with the content added before it.

Update ignores all nested members, as Glance does,
after validating them.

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
| `get_metadef_properties`, `get_metadef_property` | property list and detail | `reader` on an owned or `public` namespace |
| `add_metadef_property`, `modify_metadef_property`, `remove_metadef_property` | property create, update, delete | none |
| `get_metadef_objects`, `get_metadef_object` | object list and detail | `reader` on an owned or `public` namespace |
| `add_metadef_object`, `modify_metadef_object`, `delete_metadef_object` | object create, update, delete | none |
| `get_metadef_tags`, `get_metadef_tag` | tag list and detail | `reader` on an owned or `public` namespace |
| `add_metadef_tag`, `add_metadef_tags`, `modify_metadef_tag`, `delete_metadef_tag`, `delete_metadef_tags` | tag create, update, delete | none |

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
| Missing property | `404` | `Could not find property <name>` |
| Name without the queried prefix | `404` | `Property <name> does not start with the expected resource type association prefix of '<prefix>'.` |
| Repeated property name | `409` | `A metadata definition property with name=<name> already exists in namespace=<namespace>.` |
| Rename to a used property name | `409` | `Invalid update. It would result in a duplicate metadata definition property with the same name=<name> in namespace=<namespace>.` |
| Delete of a protected property | `403` | `Metadata definition property <name> is protected and cannot be deleted.` |
| Non-ASCII property `default`, or a query that is not UTF-8 | `400` | `Error decoding your request. Either the URL or the request body contained characters that could not be decoded by Glance` |
| Missing namespace on an object route | `404` | `Metadata definition namespace=<name> was not found.` |
| Invisible namespace on an object route | `404` | `Namespace <name> not found` |
| Missing object | `404` | `Could not find metadata object <name>` |
| Repeated object name | `409` | `A metadata definition object with name=<name> already exists in namespace=<namespace>.` |
| Rename to a used object name | `409` | `Invalid update. It would result in a duplicate metadata definition object with the same name=<name> in namespace=<namespace>.` |
| Delete of a protected object | `403` | `Metadata definition object <name> is protected and cannot be deleted.` |
| Missing tag or `marker` | `404` | `Could not find metadata tag <name>` |
| Repeated tag name | `409` | `A metadata tag with name=<name> already exists in namespace=<namespace>. (Please note that metadata tag names are case insensitive).` |
| Delete of a protected tag | `403` | `Metadata definition tag <name> is protected and cannot be deleted.` |
| Delete of a protected namespace | `403` | `Metadata definition namespace <name> is protected and cannot be deleted.` |
| Create with a used name | `409` | `The metadata definition namespace=<name> already exists.` |
| Rename to a used name | `409` | `Invalid update. It would result in a duplicate metadata definition namespace with the same name of <name>` |
| Four-byte character in a text member | `400` | `Couldn't create metadata namespace: ...` or `Couldn't update metadata namespace: ...` |
| `created_at` or `updated_at` in an association or property body | `403` | `Attribute '<name>' is read-only.` |
| `self`, `schema`, `created_at`, or `updated_at` in a namespace body | `403` | `Attribute '<name>' is read-only.` |
| Body that does not match the schema | `400` | `Provided object does not match schema 'namespace': ...` `'resource_type_association': ...`, `'property': ...`, `'object': ...`, `'tag': ...`, or `'tags': ...` |
| Negative `limit` | `400` | `limit param must be positive` |
| Unknown `sort_dir` or `visibility` | `400` | `Invalid sort direction: <value>` or `Invalid visibility value: <value>` |

Glance fails with `500` for a `limit` that is not an integer, an unknown
`sort_key`, and a detail request whose query lacks `resource_type`, such as
`?verbose=1`, on a namespace or a property. It also fails with `500` for an
association or property member that its model lacks, such as `required` in a
property or an unknown association member, and for a missing association
`name`. SandStack returns `500` for these too, with Glance's explanation,
`The server has either erred or is incapable of performing the requested
operation.` A query is never refused as malformed: an invalid escape is read
literally. The
model behavior follows [WSME's JSON converter], which Glance does not pin.
Errors use the [image error format](image.md#error-responses).
When a body fails a schema in several places, the refusal names the
shallowest value, then the path that sorts last, as jsonschema 4.26.0 does.
The request body is limited to 16 MiB, a SandStack limit; Glance sets none.

[Glance namespace controller]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_namespaces.py
[Glance resource type controller]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_resource_types.py
[Glance association database]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/metadef_api/resource_type_association.py
[Glance property controller]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_properties.py
[Glance object controller]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_objects.py
[Glance tag controller]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_tags.py
[Glance tag database]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/metadef_api/tag.py
[Glance property model]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/model/metadef_property_type.py
[WSME's JSON converter]: https://opendev.org/openstack/wsme/src/commit/bc10cb9be689794a6c3a73cf6885f014b4497de8/wsme/rest/json.py
[Glance namespace database]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/metadef_api/namespace.py
[Glance metadata definition rules]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/policies/metadef.py
[Glance metadata definition policy]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/policy.py
