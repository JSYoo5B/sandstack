# Glance tasks in the image sandbox

[Image sandbox](image.md)

Glance no longer serves the public Tasks API. Every request to it returns
`410 Gone`, so the Gophercloud v2.15.0 `tasks.Create`, `tasks.Get`, and
`tasks.List` calls fail. Glance records an `api_image_import` task for each
[interoperable image import](image-import.md) instead, and the image's
project reads those records with `GET /image/v2/images/{image_id}/tasks`.

## The Tasks API is gone

`tasks.Create` sends `POST /image/v2/tasks`, `tasks.Get` sends
`GET /image/v2/tasks/{task_id}`, and `tasks.List` sends `GET /image/v2/tasks`
with its query. Each receives `410` in the [error format](image.md#error-responses) with this
explanation:

```text
The Tasks API is no longer available. Use the interoperable image import API and GET /v2/images/{image_id}/tasks instead.
```

`gophercloud.ResponseCodeIs(err, http.StatusGone)` reports the status. The
same `410` applies to `DELETE /image/v2/tasks/{task_id}` and to the
`/image/v2/schemas/task` and `/image/v2/schemas/tasks` schemas. Glance
returns it before any policy check, so a member token never sees a `403`.
See the [Glance tasks controller] and [Glance tasks routes].

The routes return these statuses:

| Condition | Status | Message |
| --- | --- | --- |
| No valid `X-Auth-Token` | `401` | `A valid authentication token is required.` |
| `GET` or `DELETE` with a body | `400` | `A body is not expected with this request.` |
| Other method | `405` | Default text with the route's `Allow` header |
| Any other request | `410` | The message above |

A `POST /image/v2/tasks` body is not parsed, so malformed JSON also returns
`410`. See the [Glance body rejection].

## Read the tasks of an image

Gophercloud v2.15.0 has no helper for the image task list. Send a `GET`
through the image client:

```go
var body struct {
    Tasks []map[string]any `json:"tasks"`
}
_, err := client.Get(ctx, client.ServiceURL("images", imageID, "tasks"), &body, nil)
```

The request is `GET /image/v2/images/{image_id}/tasks` and returns `200`
with a `tasks` array. Glance lists the unexpired tasks of the image that
belong to the caller's project. Another project that can see the image
receives an empty array. An `admin` token receives the tasks of every
project, and a task keeps the project that recorded it when an
administrator [changes the image owner](image-policy.md#change-the-owner).
See the [Glance image task controller], [Glance image task query], and
[Glance task visibility].

After a successful `glance-direct` import, the array holds one task:

| Field | Value |
| --- | --- |
| `id` | Task ID from the injected generator |
| `type` | `api_image_import` |
| `status` | `success` |
| `owner` | Project of the import token |
| `user_id` | User of the import token |
| `request_id` | `X-Openstack-Request-Id` of the import response, or the import request's own ID without an added `req-` |
| `image_id` | Imported image ID |
| `input` | `{"image_id": <id>, "import_req": <import body>, "backend": [null]}` |
| `result` | `{"image_id": <id>}` |
| `message` | Empty string |
| `created_at`, `updated_at` | Import time |
| `expires_at` | Import time plus 48 hours |
| `deleted_at` | `null` |
| `deleted` | `false` |

`import_req` is the import request body as sent, including `stores` and
`all_stores`. `backend` is `[null]` because SandStack has no multiple
stores. See the [Glance import task input], [Glance task factory], [Glance
task result], and [Glance task format].

An import whose staged data fails [format
inspection](image-data.md#upload-a-queued-image-file) records a task with
`status` `failure`, `message` `Task failed due to Internal Error`, and
`result` `null`. The other fields are the same.

Glance runs the import asynchronously, so its task moves through
`pending` and `processing` first. SandStack completes the import before
the `202`, as described in the import guide, so the task is already
`success` and the creation, update, and success times are equal. The task of
a [held import](image-import.md#hold-an-import) is `processing`, with a
`null` `result` and `expires_at` and an empty `message`, until the import
ends. See the [Glance task states].
Timestamps use `YYYY-MM-DDTHH:MM:SS.000000` in UTC. Glance's `DateTime`
columns hold whole seconds on MySQL, and its JSON serializer prints six
fractional digits. See the [Glance task model] and [Glance JSON
serializer].

A task stays listed until 48 hours after it succeeds, the default
`task_time_to_live`, and disappears after that. A [sandbox reset](reset.md)
removes all tasks. See the [Glance task time to live].

Error explanations, in the [error format](image.md#error-responses):

| Condition | Status | Message |
| --- | --- | --- |
| No valid `X-Auth-Token` | `401` | `A valid authentication token is required.` |
| Request with a body | `400` | `A body is not expected with this request.` |
| Unknown, deleted, or invisible image | `404` | `The resource could not be found.` |

## Omissions

SandStack records `glance-direct` imports. A task never reports `pending`,
because its import starts with the request. `location_import` tasks are not
recorded, because SandStack does not serve the location writes that create
them. Expired tasks are hidden rather than
soft-deleted, so they never appear with `deleted: true`.

## Baseline

This scenario follows `openstack/glance` commit
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, the latest default-branch commit
when tasks were implemented, with the default configuration and policies and
`enforce_new_defaults` enabled. Administrator task visibility follows
`openstack/glance` commit `a5e540f5fce9cd58c385941c0c2c67122b146947`, the
[Image policy](image-policy.md) baseline.

## Verification

Run `go test ./...`. Application and HTTP tests check the failed task of
a mismatched import. The `image-data` conformance scenario reads that task
from DevStack. Application tests check the recorded task, its
project scope, administrator reads across projects, its expiry at 48
hours, and the visibility errors. The Gophercloud tests receive `410`
from `tasks.Create`, `tasks.Get`, and `tasks.List`, including `tasks.List`
with an `admin` token, import a staged image, and read its task. Raw HTTP
tests cover each gone route, authentication, body rejection, `405` with
`Allow`, the task fields, another project's empty list, the `404` cases,
the `404` after image deletion, and an `admin` token reading another
project's task. These checks run against SandStack using the
recorded source baseline; no reference OpenStack deployment was run for
this scenario.

[Glance tasks controller]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/tasks.py#L22-L42
[Glance tasks routes]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/router.py#L564-L591
[Glance body rejection]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/wsgi.py#L503-L509
[Glance image task controller]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L599-L614
[Glance image task query]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L1840-L1873
[Glance task visibility]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L1968-L1983
[Glance import task input]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L394-L474
[Glance task factory]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/domain/__init__.py#L433-L499
[Glance task result]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/async_/flows/api_image_import.py#L760
[Glance task format]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L2018-L2043
[Glance task model]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/models.py#L62-L86
[Glance JSON serializer]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/wsgi.py#L429-L440
[Glance task states]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/domain/__init__.py#L394-L450
[Glance task time to live]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/config.py#L159-L164
