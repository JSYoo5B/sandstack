# Manage regions

Create, read, list, update, and delete Keystone regions. Any valid token
lists and reads regions; creating, updating, and deleting them needs an
[administrator token](identity.md#administrator-tokens). In Gophercloud
v2.15.0, use `openstack/identity/v3/regions`.

| Request | Result |
| --- | --- |
| `GET /identity/v3/regions` | `200` with the regions, in creation order. Accepts `HEAD` too. |
| `POST /identity/v3/regions` | `201` with the created region. |
| `GET /identity/v3/regions/{region_id}` | `200` with the region. Accepts `HEAD` too. |
| `PUT /identity/v3/regions/{region_id}` | `201` with the region created under the path ID. |
| `PATCH /identity/v3/regions/{region_id}` | `200` with the updated region. |
| `DELETE /identity/v3/regions/{region_id}` | `204` after deleting the region and its child regions. |

The [bootstrap](identity.md#bootstrap) creates `RegionOne`, the region of
every bootstrap endpoint.

## Policy

`identity:list_regions` and `identity:get_region` admit any valid token.
`identity:create_region` (for `POST` and `PUT`), `identity:update_region`,
and `identity:delete_region` require the `admin` role. Every route checks
the policy before it looks up the region, so a member receives `403` with
the action in the Keystone ForbiddenAction message for any region ID.
Request bodies and list query parameters are validated before the policy.
See the [Keystone region routes] and [Keystone region policy].

## Create

The body is `{"region": {...}}`. Every field is optional:

- `id`: up to 255 characters. With `POST`, a missing, `null`, or empty
  ID becomes 32 random hexadecimal digits. With `PUT`, a body `id` must
  equal the path ID, or the request returns `400` with
  `Conflicting region IDs specified: "{path_id}" != "{body_id}"`.
- `description`: up to 255 characters; `null` or missing stores `""`.
- `parent_region_id`: an existing region, or `404` with
  `Could not find region: {parent_region_id}.`.
- any other field is stored and returned as an extra attribute, with `:`
  and `-` in its name replaced by `_`.

```json
{"region": {
  "id": "RegionTwo",
  "description": "",
  "parent_region_id": "RegionOne",
  "links": {"self": "http://127.0.0.1:8080/identity/v3/regions/RegionTwo"}
}}
```

An ID already in use returns `409` with
`Conflict occurred attempting to store region - Duplicate ID, {region_id}..`,
including the doubled period Keystone writes.

## Update

The body is `{"region": {...}}` with at least one field. An `id` other than
the path ID returns `400` with `Cannot change ID`. A missing parent returns
`404` before the region is looked up. `parent_region_id: null` makes the
region a root, and a parent that would make the region its own ancestor
returns `400` with
`The specified parent region {region_id} would create a circular region hierarchy.`.
Extra attributes merge into the stored ones; names are kept as sent.

## List

`parent_region_id` filters by exact parent. Any other query parameter,
including `limit` and `marker`, returns `400` with
`Additional properties are not allowed ('{name}' was unexpected)`.

## Delete

A region that has endpoints, or whose descendants have endpoints, returns
`403` with
`Unable to delete region {region_id} because it or its child regions have associated endpoints.`.
Otherwise the region and all its descendants are deleted.

## Not implemented

- Region changes send no notifications.

[Keystone region routes]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/regions.py
[Keystone region policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/region.py
