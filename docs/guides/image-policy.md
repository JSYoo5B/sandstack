# Image policy

The Image API authorizes every implemented route with the default Glance
policy rules from `openstack/glance` commit
`a5e540f5fce9cd58c385941c0c2c67122b146947`. Glance does not override the
`oslo.policy` defaults, so scope checks and the new defaults are always
enforced; the deprecated `default`-based rules do not apply. Rules read the
roles of the project-scoped token, including implied roles, so a token with
`admin` also holds `member` and `reader` through the bootstrap role
inferences. See the [Glance base rules], the [Glance image rules], the
[Glance discovery rules], and the [oslo.policy defaults].

The primary [Identity fixture](identity.md) user holds `member` and
`reader`, so it creates, changes, shares, and downloads the images of its
own project. Use the [Keystone role assignments](identity-role-assignments.md)
to obtain tokens with other roles.

## Rules

`admin` satisfies every rule through `context_is_admin`. The other roles
apply as follows, where the owner project is the image's `owner`:

| Rule | Routes | Allowed without `admin` |
| --- | --- | --- |
| `get_images` | `GET /v2/images` | `reader` |
| `get_image` | `GET /v2/images/{id}`, `GET /v2/images/{id}/tasks` | `reader` on an image the project can see |
| `add_image` | `POST /v2/images` | `member` |
| `modify_image` | `PATCH`, tag `PUT` and `DELETE`, `PUT /stage`, `POST /import` | `member` of the owner project |
| `publicize_image` | `public` visibility on create or `PATCH` | none |
| `communitize_image` | `community` visibility on create or `PATCH` | `member` of the owner project |
| `delete_image` | `DELETE /v2/images/{id}` | `member` of the owner project |
| `upload_image` | `PUT /v2/images/{id}/file` | `member` of the owner project |
| `download_image` | `GET /v2/images/{id}/file` | `member` on an image the project can see |
| `deactivate`, `reactivate` | `POST /v2/images/{id}/actions/*` | `member` of the owner project |
| `get_members`, `get_member` | member list and detail | `reader` of the owner or member project |
| `add_member`, `delete_member` | member create and delete | `member` of the owner project |
| `modify_member` | member status update | `member` of a member project |
| `import_info_detail` | `GET /v2/info/import/detail` | `service` |
| `fetch_image_location` | `GET /v2/images/{id}/locations` | `service` |
| `cache_list`, `cache_delete` | `GET`, `DELETE /v2/cache`, and `DELETE /v2/cache/{id}` | none |
| `cache_image`, `list_cached_nodes` | `PUT /v2/cache/{id}`, `GET /v2/cache/nodes/{id}` | none |

The [metadata definition namespace](image-metadefs.md) routes use their own
rules and order of checks.

Schemas, `GET /v2/info/import`, `GET /v2/info/stores`, and
`GET /v2/info/usage` have no rule. `GET /v2/info/stores/detail` returns
`404` before its rule, because there are no multiple stores. See the
[Glance stores detail lookup].

## Order of checks

Each image route first finds the image as the database layer does. A
project sees images it owns, `public` and `community` images, and `shared`
images it is a member of; an `admin` token sees every image. An image the
project cannot see returns the route's existing `404`. The rule runs after
the lookup and after the route's request validation. When it fails, the
response is `403`, unless the token also fails `get_image` for that image;
then the response is `404` with the `webob` default
`The resource could not be found.`, so the image stays hidden. A token
without `reader`, such as one holding only `service`, therefore receives
`404` for the images of its own project. See the [Glance image policy
wrapper] and the [Glance image visibility check].

A visibility change checks `publicize_image` or `communitize_image` before
`modify_image`, and that refusal is never hidden. Create checks
`add_image` before the visibility rule. The list checks `get_images` with
the caller's project before reading the marker. Import checks the image
status before `modify_image`. Downloading a `deactivated` image returns
`403` with `The requested image has been deactivated. Image data download
is forbidden.` for a token without `admin`, before `download_image`. Member
routes check `get_image` before their own rule. Member detail, status
update, and removal check `get_member` before the member lookup, and the
update and removal rules after it, before the status is validated. See the
[Glance visibility rule order], the [Glance list rule], the [Glance
download check], and the [Glance member controller].

## Domain- and system-scoped tokens

Every rule in the table above accepts only a project scope, so a token
scoped to a domain or to the system fails each of them, even with `admin`.
Image list and create return the `403` refusal of their rule. Routes for one
image find the image first and then hide it, because `get_image` fails too:
the response is `404`, with `The resource could not be found.` for an image
the lookup finds. `context_is_admin` has no scope, so the lookup of an
`admin` token still finds every image. Routes without a rule, such as
schemas and `GET /v2/info/import`, keep their usual response. An
[unscoped token](identity-unscoped.md#resource-api-scope) passes the scope
check as a project scope without a project or a role, so the same requests
are refused with the same statuses. Nova's image proxy passes the token on,
so it answers these tokens as the Image API does. See the [Glance scope refusal].

[Glance scope refusal]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/policy.py#L57-L79

## Refusals

A refused rule returns `403` with
`You are not authorized to complete <rule> action.` in the [error
format](image.md#error-responses):

```text
403 Forbidden

You are not authorized to complete add_image action.
```

With `Accept: application/json`, the body is
`{"message": "You are not authorized to complete add_image action.<br /><br />\n\n\n", "code": "403 Forbidden", "title": "Forbidden"}`.
A member detail request converts a `get_member` refusal to `404` with the
same message. See the [Glance Forbidden message].

## Administrators

An `admin` token from any project reads, updates, deletes, uploads to,
downloads, deactivates, and reactivates the images of other projects, and
may create or change images to `public`. Its image list includes the
images of every project, with `shared` images regardless of
`member_status`; `community` images of other projects still appear only
with a `visibility` filter. It lists, reads, updates, and removes the
members of any `shared` image. See the [Glance admin image list].

An `admin` token also reads the tasks of every project through
`GET /v2/images/{image_id}/tasks`; other tokens see only the tasks their
project recorded. The public Tasks API returns `410` to every token, as
described in [Glance tasks](image-tasks.md), and this Glance revision
defines no `tasks_api_access`, `get_tasks`, or `get_task` rule. See the
[Glance image task controller] and the [Glance task visibility check].

### Change the owner

Only an `admin` token replaces `owner`. Send one JSON Patch `replace` for
`/owner` with a project ID or `null`:

```json
[{"op": "replace", "path": "/owner", "value": "<project_id>"}]
```

Gophercloud v2.15.0 has no owner patch type; any `images.Patch` whose
`ToImagePatchMap` returns this operation works with `images.Update`. The
response is `200` with the updated image. An empty string or `null`
leaves the image without an owner, shown as `"owner": null`. The value
must be a string of at most 255 characters or `null`; other values
return `400`. Glance does not check that the project exists. See the
[Glance owner replacement], the [Glance owner schema], and the [Glance
owner canonicalization].

The check uses `context_is_admin` and runs after the image lookup, before
any rule, so a token without `admin` that can see the image receives `403`
even without `member` or `reader`. The body carries the WebOb default
explanation followed by the detail:

```text
403 Forbidden

Access was denied to this resource.

 Owner can't be updated by non admin.
```

The plain text body ends with two spaces after the detail. With
`Accept: application/json`, the message is
`Access was denied to this resource.<br /><br />\nOwner can't be updated by non admin.\n\n`.
An `add` of `/owner` is refused the same way, in both patch formats. See the
[Glance owner add guard]. An image the token cannot see returns `404` with
`No image found with ID <image_id>`.

After the change, the new owner project owns the image under every rule
above, and the previous owner sees it only through its visibility or a
membership. Members and their statuses are kept, so a `shared` image
stays visible to its members, and the new owner lists, adds, and removes
them.
Import tasks keep the project that recorded them. An image without an
owner is visible to every project at the lookup, but `get_image` still
hides a `private` one with `404`, and only an `admin` token changes it.
See the [Glance image visibility check].

### Create an image for another project

The create body accepts `owner` with the same values. An `admin` token
creates the image for that project or without an owner. A token without
`admin` may name only its own project; any other value, including `null`,
returns `403` with the default explanation and the detail
`You are not permitted to create images owned by '<owner>'`, where a
`null` owner reads `None`. A token that fails `add_image` for its own
project receives the usual `add_image` refusal, as does a `null` owner from a
system or domain token, which has no project. See the [Glance create
owner default] and the [Glance add image check].

## Omissions

Glance's default configuration hides `locations` and `direct_url`
from every token, so `get_image_location`, `set_image_location`, and
`delete_image_location` guard nothing that SandStack serves, and this
revision defines no `show_image_location` rule. The `add_image_location`
rule guards `POST /v2/images/{id}/locations`, which SandStack does not
serve. `cache_clean` and `cache_prune` guard routes that Glance's router
never reaches, `manage_image_cache` is only their deprecated alias, and `copy_image`
needs the `copy-image` import method, which SandStack does not offer. See the [Glance location display] and the
[Glance location rules].

[Glance base rules]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/policies/base.py
[Glance image rules]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/policies/image.py
[Glance discovery rules]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/policies/discovery.py
[oslo.policy defaults]: https://github.com/openstack/oslo.policy/blob/1ba12b667f931073317b6cc5f1b62ef7e6c7af3e/oslo_policy/opts.py#L26-L42
[Glance stores detail lookup]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/discovery.py#L238-L245
[Glance image policy wrapper]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/policy.py#L139-L204
[Glance image visibility check]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/utils.py#L44-L73
[Glance visibility rule order]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/policy.py#L206-L222
[Glance list rule]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L724-L744
[Glance download check]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/image_data.py#L490-L507
[Glance member controller]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/image_members.py#L101-L344
[Glance Forbidden message]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/common/exception.py#L108-L109
[Glance admin image list]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L588-L713
[Glance image task controller]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L775-L790
[Glance task visibility check]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L1968-L1983
[Glance owner replacement]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L833-L861
[Glance owner add guard]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L863-L884
[Glance owner schema]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L2169-L2173
[Glance owner canonicalization]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L1023-L1025
[Glance create owner default]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L241-L245
[Glance add image check]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/policy.py#L246-L264
[Glance location display]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L2007-L2033
[Glance location rules]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/policies/image.py#L159-L221
