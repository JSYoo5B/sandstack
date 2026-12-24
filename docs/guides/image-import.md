# Image import in the Glance sandbox

[Image sandbox](image.md)

Use interoperable image import to put data into a queued image in two
steps: stage the bytes, then import them with the `glance-direct` method.
Start from a [queued image](image.md#create-a-queued-image) owned by the
token's project. The stage and import URLs decode the image ID path
segment once. An escaped unreserved character addresses the same image;
a double-escaped ID does not. JSON method names and URI values remain
literal, including percent sequences.

## Discover the import methods

Use `imageimport.Get` in Gophercloud v2.15.0. It sends
`GET /image/v2/info/import` and receives `200` with one
`import-methods` object whose `value` is `["glance-direct"]`. The image
create response also carries `OpenStack-image-import-methods:
glance-direct`, which Gophercloud exposes as
`Image.OpenStackImageImportMethods`. See the [Glance import discovery],
[Glance create serializer], and [Gophercloud image import].

## Stage the image data

Pass the image ID and a reader to `imagedata.Stage`. It sends
`PUT /image/v2/images/{image_id}/stage` with
`Content-Type: application/octet-stream` and receives `204` with an empty
body. The image moves from `queued` to `uploading` and reports the staged
size. Its checksum stays `null` and its file download still returns `204`
with no data. Staging does not need the disk and container formats. See
the [Glance stage controller] and [Glance stage deserializer].

A stage request uses the same 16 MiB limit as an upload. Its errors match
Glance:

| Condition | Status | Message |
| --- | --- | --- |
| Missing or other media type | `415` | `Invalid content type <type>`, or `None` when missing |
| Image the project cannot see | `404` | `No image found with ID <id>` |
| Visible image of another project | `403` | `You are not authorized to complete modify_image action.` |
| Image not `queued` | `409` | `Image status transition from <status> to uploading is not allowed` |
| Size other than declared | `400` | The [declared size](image-data.md#declared-size) messages |
| Payload above 16 MiB | `413` | `The incoming image is too large: The provided image is too large.` |

The `409` follows the [Glance image status transitions]. A rejected stage
keeps no data. A size refusal or an interrupted request leaves the image
`queued` with a new `updated_at`, and the other errors leave it unchanged.
Empty staged data reports size zero and imports like any other data.

## Import the staged image

An import body that is an array, or whose `method` is not an object, returns
`500` as the [Glance import deserializer] fails on it.

Use `imageimport.Create` with `imageimport.CreateOpts{Name:
imageimport.GlanceDirectMethod}`. It sends
`POST /image/v2/images/{image_id}/import` with
`{"method":{"name":"glance-direct","uri":""}}` and receives `202` with an
empty body. Glance runs the import as an asynchronous task. SandStack
completes it before the response, as it does for an upload, so the next
`images.Get` reports `active`. [Hold the import](#hold-an-import) to observe
it in progress. Download the bytes with
`imagedata.Download`. See the [Glance import controller] and the [Glance
import flow].

The import inspects the staged data as an
[upload](image-data.md#upload-a-queued-image-file) does. When the data
fails inspection, the response is still `202`, and the image stays
`importing` with the staged size, a `null` checksum, and empty
`os_glance_*` properties. Its [task](image-tasks.md) reports `failure`
with the message `Task failed due to Internal Error`, as observed on
DevStack.

The imported image records the following values.

| Field | Value |
| --- | --- |
| `size` | Staged byte count |
| `checksum` | MD5 of the data |
| `os_hash_algo` | `sha512`, the default [Glance hashing algorithm] |
| `os_hash_value` | SHA-512 of the data |
| `os_glance_importing_to_stores` | Empty string |
| `os_glance_failed_import` | Empty string |

Glance sets both `os_glance_*` properties when the flow starts and merges
the target stores into them. Without multiple stores the only target is
the default store, so both lists stay empty. See the [Glance import store
lists]. Gophercloud v2.15.0 has no fields for the hash or `os_glance_*`
values and returns them in `Image.Properties`. An
[upload](image-data.md#upload-a-queued-image-file) records the same size,
checksum, and hash values. A staged image reports `null` for both hash
fields.

### Hold an import

To test a client that polls an import, hold the imports requested afterwards
with the dedicated admin token, then complete or fail each one.

```sh
controls="http://127.0.0.1:8080/_sandstack/image"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$controls/hold-imports"
# Stage and import the image with the Image API, then:
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" \
  "$controls/images/${image_id}/complete-import"
```

While held, the image is `importing` with the staged size and a `null`
checksum, and its download returns `204`. It also carries
`os_glance_import_task`, the ID of its `processing` [task](image-tasks.md),
which Glance removes when the import ends. Another import returns the `409`
for an image that is not staged, and a stage or upload returns `409` with
`Image status transition from importing to <status> is not allowed`. The
formats, properties, and members can still change, and `images.Delete`
removes the image. Deactivation and reactivation return `403`, and a server
or volume created from the image returns `400` with
`Image <id> is not active.`. A project that the image is shared with sees
it as `importing` but receives an empty task list. See the [Glance import
lock], the [Glance import start], and the [Glance image states].

`complete-import` inspects the data and ends the import as described above.
`fail-import` ends it as a store failure does: the image stays `importing`
and the task reports `Task failed due to Internal Error`. Each control
returns `204`, `409` when the image has no pending import, and `404` for an
unknown image. Send `DELETE` to `hold-imports` to complete later imports
immediately again. A [sandbox reset](reset.md) also stops holding them. See
the [Glance import failure].

### Import errors

Import errors match Glance and are checked in the same order:

| Condition | Status | Message |
| --- | --- | --- |
| No body | `400` | `Body expected in request.` |
| Invalid JSON | `400` | `Malformed JSON in request body.` |
| No `method` | `400` | `Import request requires a 'method' field.` |
| No `method.name` | `400` | `Import request requires a 'name' field.` |
| Method other than `glance-direct` | `400` | `Unknown import method name '<name>'.`, where a name that is not a string appears as Python prints it |
| Non-boolean `all_stores_must_succeed` | `400` | `'all_stores_must_succeed' must be boolean value only` |
| Non-boolean `all_stores` | `400` | `'all_stores' must be boolean value only` |
| Image the project cannot see | `404` | `No image found with ID <id>` |
| `active` image | `409` | `Image with status active cannot be target for import` |
| Image not `uploading` | `409` | `Image needs to be staged before 'glance-direct' method can be used` |
| No container format | `409` | `'container_format' needs to be set before import` |
| No disk format | `409` | `'disk_format' needs to be set before import` |
| Visible image of another project | `403` | `You are not authorized to complete modify_image action.` |
| `all_stores_must_succeed: false` | `400` | `All_stores_must_succeed can only be set with enabled_backends <uri>` |

The state checks run before the ownership check, as in Glance, so another
project that can see a queued image receives `409`. In the last message
`<uri>` is the request's `method.uri`, or `None` when it is absent.
SandStack has no multiple stores, so it ignores `stores` and
`all_stores`, as Glance does without `enabled_backends`. See the [Glance
import body validation].

## Omissions

SandStack enables only `glance-direct`. The `web-download`, `copy-image`,
and `glance-download` methods return the unknown-method `400`, as Glance
does when they are absent from `enabled_import_methods`. The
administrator import detail endpoint `/v2/info/import/detail` returns
`403` to project members without the `admin` or `service` role, as in
Glance; see the [Image policy](image-policy.md). Import plugins and multiple
stores are not implemented; Glance enables neither by default. A held import
keeps its lock without the 60-minute expiry, which matters only for the
import methods that SandStack does not enable. Each import
records a task; see [Glance tasks](image-tasks.md).
Errors use the [error format](image.md#error-responses). See the [Glance import methods option] and [Glance
import routes].

## API version

The unversioned `/image/` document lists `v2.15` as `CURRENT` and `v2.9`
and `v2.7` to `v2.0` as `SUPPORTED`. These are the versions whose
member-usable additions SandStack serves:

| Version | Addition |
| --- | --- |
| `v2.1` to `v2.5` | Members, the gone Tasks API, deactivation, and community visibility |
| `v2.6` | Interoperable import and `/v2/info/import` |
| `v2.7` | Hidden images and multihash values |
| `v2.9` | Import without multiple stores |
| `v2.15` | `/v2/info/usage`, and the administrator stores detail, which returns `404` without multiple stores |

Glance lists `v2.8` and `v2.10` to `v2.13` only with multiple stores.
`v2.14`, `v2.16`, and `v2.18` add the administrator image cache API and
appear only with an image cache directory; SandStack answers its routes as
Glance does [without one](image.md#version-prefixes-unserved-methods-and-the-image-cache).
`v2.17` adds the location API, whose reads need a service role and whose writes
need the `http` store. SandStack does not serve the writes, so the document
stops at `v2.15`.

A DevStack reference run of the same Glance commit, with an image cache
directory and without multiple stores, lists `v2.18` as `CURRENT` and
`v2.17` to `v2.14`, `v2.9`, and `v2.7` to `v2.0` as `SUPPORTED`. The
conformance allow-list records that difference. See the [Glance versions
document], the [Glance version history], and the [Glance v2 router].

## Baseline

Discovery, staging, and import follow `openstack/glance` commit
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, the latest commit when import
was implemented, with the default configuration and policies and
`enforce_new_defaults` enabled.

## Verification

Run `go test ./...`. The application test stages and imports an image and
checks the state, size, checksum, hash, properties, and ownership errors.
The Gophercloud test discovers the method, creates, stages, and imports an
image, and downloads the original bytes. The HTTP test checks the
discovery document, the create header, and each stage and import error
status and message.
Encoded-path tests exercise the SDK stage/import lifecycle, unpublished
staged data, activation, checksums, and byte-identical downloads. They
verify that staging and import leave a pending metadata outage untouched.
Raw HTTP tests cover both encoded routes, single decoding, authentication,
project scope, foreign private images, and owner-only mutations of visible
community images. Rejected import requests preserve staged state, and
errors retain literal method and URI values. Application and HTTP tests
import mismatched data and check the `202`, the `importing` image, and
the failed task. The `image-data` and `image-discovery` conformance
scenarios ran against the DevStack reference described in the [image
verification](image.md#verification). Its other enabled import methods,
`web-download` and `copy-image`, are an allowed difference.

[Glance import discovery]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/discovery.py#L47-L57
[Glance create serializer]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1829-L1843
[Gophercloud image import]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/imageimport/requests.go
[Glance stage controller]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L341-L488
[Glance stage deserializer]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L594-L607
[Glance image status transitions]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/domain/__init__.py#L99-L115
[Glance import controller]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L317-L515
[Glance import flow]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/async_/flows/api_image_import.py#L1050-L1056
[Glance import lock]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L652-L661
[Glance import start]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/async_/flows/api_image_import.py#L1049-L1056
[Glance image states]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/domain/__init__.py#L95-L270
[Glance import failure]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/async_/flows/api_image_import.py#L501-L745
[Glance import store lists]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/async_/flows/api_image_import.py#L278-L300
[Glance hashing algorithm]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/config.py#L220
[Glance import body validation]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1696-L1727
[Glance import methods option]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/config.py#L569-L578
[Glance import routes]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/router.py#L438-L445
[Glance versions document]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/versions.py#L79-L128
[Glance v2 router]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/router.py#L243-L250
[Glance version history]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/api-ref/source/versions/index.rst
[Glance import deserializer]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py
