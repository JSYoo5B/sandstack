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

## Omissions

The `owner` attribute cannot be changed. The location, cache, and copy
rules have no implemented routes. Image tasks remain limited to those the
caller's project recorded, as described in
[Glance tasks](image-tasks.md#omissions).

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
