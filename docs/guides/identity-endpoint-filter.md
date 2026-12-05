# Filter the catalog by project

Associate endpoints and endpoint groups with projects through Keystone's
`OS-EP-FILTER` extension, with an
[administrator token](identity.md#administrator-tokens). A project with at
least one associated endpoint receives only those endpoints in its token
catalog and `GET /identity/v3/auth/catalog`. In Gophercloud v2.15.0,
`openstack/identity/v3/projectendpoints` covers project endpoint
associations; endpoint groups have no Gophercloud client.

| Request | Result |
| --- | --- |
| `GET /identity/v3/OS-EP-FILTER/projects/{project_id}/endpoints` | `200` with the project's endpoints, direct associations first. |
| `GET /identity/v3/OS-EP-FILTER/projects/{project_id}/endpoints/{endpoint_id}` | `204` when the endpoint is associated with the project. |
| `PUT /identity/v3/OS-EP-FILTER/projects/{project_id}/endpoints/{endpoint_id}` | `204` after associating the endpoint. |
| `DELETE /identity/v3/OS-EP-FILTER/projects/{project_id}/endpoints/{endpoint_id}` | `204` after removing the association. |
| `GET /identity/v3/OS-EP-FILTER/endpoints/{endpoint_id}/projects` | `200` with the projects directly associated with the endpoint. |
| `GET /identity/v3/OS-EP-FILTER/endpoint_groups` | `200` with the endpoint groups, in creation order. |
| `POST /identity/v3/OS-EP-FILTER/endpoint_groups` | `201` with the created endpoint group. |
| `GET /identity/v3/OS-EP-FILTER/endpoint_groups/{endpoint_group_id}` | `200` with the endpoint group. |
| `PATCH /identity/v3/OS-EP-FILTER/endpoint_groups/{endpoint_group_id}` | `200` with the updated endpoint group. |
| `DELETE /identity/v3/OS-EP-FILTER/endpoint_groups/{endpoint_group_id}` | `204` after deleting the group and its project associations. |
| `GET /identity/v3/OS-EP-FILTER/endpoint_groups/{endpoint_group_id}/endpoints` | `200` with the endpoints the group's filters select. |
| `GET /identity/v3/OS-EP-FILTER/endpoint_groups/{endpoint_group_id}/projects` | `200` with the projects associated with the group. |
| `GET /identity/v3/OS-EP-FILTER/endpoint_groups/{endpoint_group_id}/projects/{project_id}` | `200` with the association. |
| `PUT /identity/v3/OS-EP-FILTER/endpoint_groups/{endpoint_group_id}/projects/{project_id}` | `204` after associating the group. |
| `DELETE /identity/v3/OS-EP-FILTER/endpoint_groups/{endpoint_group_id}/projects/{project_id}` | `204` after removing the association. |
| `GET /identity/v3/OS-EP-FILTER/projects/{project_id}/endpoint_groups` | `200` with the project's endpoint groups. |

Every `GET` route accepts `HEAD` too.

## Policy

Reads admit the `admin` role or a system-scoped `reader`; changes require
the `admin` role. Every route checks the policy before it looks anything
up, so a member receives `403` with the route's action, such as
`You are not authorized to perform the requested action: identity:list_endpoint_groups.`.
Endpoint group bodies and the list query are validated before the policy.
See the [Keystone OS-EP-FILTER routes], [Keystone project endpoint policy],
and [Keystone endpoint group policy].

## Project endpoints

Lookups run in Keystone's order and return `404` with Keystone's message:

- checking or adding an association looks up the endpoint, then the
  project: `Could not find endpoint: {endpoint_id}.` or
  `Could not find project: {project_id}.`;
- an association that does not exist returns
  `Endpoint {endpoint_id} not found in project {project_id}`, and removal
  checks only the association;
- listing a project's endpoints or endpoint groups looks up the project;
  listing an endpoint's projects looks up the endpoint.

Adding an existing association returns `409` with
`Conflict occurred attempting to store project_endpoint - Duplicate entry.`.
Endpoint lists have the same members as `GET /identity/v3/endpoints`,
including `region`.

## Endpoint groups

`POST` takes `{"endpoint_group": {...}}` with a required `name` (1 to 255
characters), `filters`, and an optional `description` (a string or
`null`). No other field is accepted. After the policy, empty or missing
`filters` return `400` with `filters field is required and cannot be empty`,
and a filter other than `service_id`, `region_id`, or `interface` returns
`400` with `Expecting to find service_id or region_id or interface in endpoint_group.`
followed by Keystone's client error sentence. `PATCH` takes at least one of
the same fields and checks filter names only when `filters` is sent.

```json
{"endpoint_group": {
  "id": "<32 hex digits>",
  "name": "compute",
  "description": null,
  "filters": {"service_id": "f1746a2a9de3473aa728b42dd5da3c7d", "interface": "public"},
  "links": {"self": "http://127.0.0.1:8080/identity/v3/OS-EP-FILTER/endpoint_groups/<endpoint_group_id>"}
}}
```

A group selects every endpoint whose attributes equal all of its filters,
enabled or not; `"region_id": null` selects endpoints without a region.
`GET .../endpoint_groups` filters by `name`; any other query parameter
returns `400`. An unknown group returns `404` with
`Could not find Endpoint Group: {endpoint_group_id}.`.

Associating a group with a project looks up the project, then the group.
The association reads as:

```json
{"project_endpoint_group": {
  "endpoint_group_id": "<endpoint_group_id>",
  "project_id": "<project_id>",
  "links": {"self": "/OS-EP-FILTER/endpoint_groups/<endpoint_group_id>/projects/<project_id>"}
}}
```

The `self` link is relative, as Keystone writes it. A missing association
returns `404` with `Endpoint Group Project Association not found`, and a
duplicate returns `409` for `project_endpoint_group`. Listing a group's
projects does not look up the group.

## Catalog filtering

A project-scoped token's catalog keeps only the endpoints associated with
its project, directly or through a group, and drops services left without
endpoints. When every associated endpoint is disabled, the catalog is
empty. A project with no associated endpoint, and a domain- or
system-scoped token, receive the full catalog. See the
[Keystone catalog builder].

Deleting an endpoint through `DELETE /identity/v3/endpoints/{endpoint_id}`
removes its project associations, and deleting a project removes its
endpoint and endpoint group associations. Deleting a service deletes its
endpoints but, as in Keystone, leaves their project associations, which
listings and the catalog ignore.

## Not implemented

- Changes send no notifications.

[Keystone OS-EP-FILTER routes]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/os_ep_filter.py
[Keystone project endpoint policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/project_endpoint.py
[Keystone endpoint group policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/endpoint_group.py
[Keystone catalog builder]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/catalog/backends/sql.py
