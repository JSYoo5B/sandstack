# Deactivate and reactivate Glance images

[Image sandbox](image.md)

Use the project token and an image ID from the Image sandbox. The owner
project can deactivate an active image to block its data and reactivate
it later. The [fixture control](image-data.md#deactivate-and-reactivate-the-fixture-image)
remains available for the seeded image.

## Send the actions

Gophercloud v2.15.0 defines `images.ImageStatusDeactivated` but has no
helper for the actions. Send an empty `POST` through the image client and
accept `204`:

```go
noContent := &gophercloud.RequestOpts{OkCodes: []int{http.StatusNoContent}}
_, err := client.Post(ctx,
    client.ServiceURL("images", imageID, "actions", "deactivate"),
    nil, nil, noContent)
```

Use `"reactivate"` as the last path segment to reverse it. Both requests
are `POST /image/v2/images/{image_id}/actions/{action}` with `X-Auth-Token`
and return `204` with an empty body. See the [Glance image actions
controller], [Glance image action routes], and [Gophercloud image
statuses].

## Status changes

| Current status | `deactivate` | `reactivate` |
| --- | --- | --- |
| `active` | `204`, becomes `deactivated` | `204`, unchanged |
| `deactivated` | `204`, unchanged | `204`, becomes `active` |
| `queued` or `uploading` | `403` | `403` |

A change refreshes `updated_at`. A repeated action succeeds without saving
the image, so `updated_at` keeps its value. See the [Glance image status
transitions].

While an image is deactivated, `images.Get` and `images.List` still return
it with status `deactivated`, and the `status=deactivated` list filter
selects it. Full and ranged downloads return `403` to tokens without the
`admin` role, which Glance exempts; see the [Image policy](image-policy.md).
Nova rejects a server boot from the image with `400` and `Image <id> is not active.` Reactivating
restores the original bytes and allows the boot. See the [Glance download
check], [Nova image status check], and [Nova create error mapping].

## Errors

Error explanations use the [error format](image.md#error-responses) and match Glance with the
default policies and `enforce_new_defaults` enabled:

| Condition | Status | Message |
| --- | --- | --- |
| Request with a body, checked first | `400` | `A body is not expected with this request.` |
| Unknown image, or one the project cannot see | `404` | `No image found with ID <id>` |
| Visible image of another project | `403` | `You are not authorized to complete <action> action.` |
| Owned image in another status | `403` | `Not allowed to <action> image in status '<status>'` |
| Method other than `POST` | `405` | Default text with an `Allow: POST` header |

`<action>` is `deactivate` or `reactivate`. Glance can also return `400`
when a concurrent request changes the status between its read and save;
SandStack applies each action atomically, so this case does not occur.
See the [Glance body rejection], [Glance image lookup], [Glance policy
error mapping], and [Glance deactivate policy].

## Sources and verification

This scenario follows Glance commit
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef` and Nova commit
`20e4cd8ba54b624cddadc720573483972b8ff528`, verified as the latest
default-branch commits when implemented. The [Glance functional lifecycle
test] and [Glance image action unit tests] cover the same transitions.

An assembled-server test uses Gophercloud v2.15.0 to deactivate the fixture
image twice, read and list it, observe the download `403` and the Nova boot
`400`, then reactivate it twice and download the original bytes and boot.
Raw HTTP checks cover the `204` empty bodies, `updated_at` on change and
repeat, list and download behavior, every error above, and the unchanged
state after rejected requests. App tests cover the transitions, timestamps,
data access, rejected statuses, and ownership. These are source-backed
checks against SandStack; no reference OpenStack deployment was run.

[Glance image actions controller]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_actions.py#L46-L111
[Glance image action routes]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/router.py#L456-L474
[Gophercloud image statuses]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/types.go#L39-L41
[Glance image status transitions]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/domain/__init__.py#L257-L281
[Glance download check]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L490-L497
[Nova image status check]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L745-L746
[Nova create error mapping]: https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/servers.py#L857-L860
[Glance body rejection]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/wsgi.py#L503-L509
[Glance image lookup]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/__init__.py#L67-L74
[Glance policy error mapping]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/policy.py#L176-L196
[Glance deactivate policy]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/policies/image.py#L301-L328
[Glance functional lifecycle test]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/tests/functional/v2/test_images.py#L1024-L1071
[Glance image action unit tests]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/tests/unit/v2/test_image_actions_resource.py#L103-L191
