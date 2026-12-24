# Image data in the Glance sandbox

[Image sandbox](image.md)

Use the project token and image ID from the Image sandbox. To test
upload, first [create a queued image](image.md#create-a-queued-image).
Upload and download file URLs decode the image ID path segment once, so
an escaped unreserved character addresses the same image. A double-escaped
ID remains unknown. The binary request and response data are preserved.

## Upload a queued image file

Create a queued image with `ContainerFormat: "bare"` and
`DiskFormat: "qcow2"`, then pass its ID and a reader to
`imagedata.Upload`. It sends `PUT /images/{image_id}/file` with
`Content-Type: application/octet-stream`. The response has an empty
`204` body with `Content-Type: text/html; charset=UTF-8`, as WebOb sends
it, after the image becomes `active`. Read its metadata through
`images.Get` and retrieve the original bytes with `imagedata.Download`.
See the [Glance upload reference], [Glance upload tests], [Glance upload
controller], and [Gophercloud image upload].

SandStack receives the whole file before it starts the upload, so an image
never reports `saving`, and an interrupted request leaves it `queued` with a
new `updated_at`. A stage request likewise shows `uploading` only once its
data is complete. An [import](image-import.md#hold-an-import) can be held to
observe an image between `queued` and `active`.

The active image records the following values.

| Field | Value |
| --- | --- |
| `size` | Uploaded byte count |
| `checksum` | MD5 of the data |
| `os_hash_algo` | `sha512`, the default [Glance hashing algorithm] |
| `os_hash_value` | SHA-512 of the data |
| `virtual_size` | Disk size declared by the data, or `null` |

For a `bare` container, Glance inspects the data while it stores it, as
described in [Image formats](#image-formats). A matching upload records
the virtual size declared by the data, such as `1048576` for the blank
QCOW2 fixture. A rejected upload returns `415` with one of the
following details.

| Condition | Detail |
| --- | --- |
| Detected format differs | `Image disk_format <disk_format> does not match stream data <detected>` |
| More than one format matches | `Multiple formats detected: <formats>` |
| A safety check fails | `Image failed safety checks` |
| The data ends before a structure the checks read | `Incomplete file cannot be safety checked` |
| The matched inspector cannot read its virtual size | `Image format inspection failed` |

The rejected image stays `queued` with `null` size and virtual size, but
records the checksum and hash of the rejected data, as DevStack does.
On DevStack, a second upload to that image returns `500`, because the
file store keeps the rejected file and then refuses to overwrite it.
SandStack does not reproduce this: the leftover file is a store cleanup
defect rather than an API contract, and the image is still `queued`, a
state from which Glance's upload accepts data. SandStack accepts the
retry. See the [Glance format inspection] and the [oslo.utils format
inspector].

Glance computes these values in its store layer while it writes the data.
A queued image reports `null` for each of them. Gophercloud v2.15.0 has no
fields for the hash values and returns them in `Image.Properties`. See the
[Glance image data writer], [Glance filesystem store], and [Glance image
serializer].

The images that Nova creates from [server snapshots](compute-snapshots.md)
and Cinder creates from [volume uploads](volume-upload-image.md) record
the same values for their data, because Nova and Cinder send that data
through the same upload. The fixture image is seeded as uploaded data and
records them too.

The server accepts up to 16 MiB per upload, including chunked bodies.
A missing or wrong media type returns `415`, and an upload to an active
image returns `409`. Missing formats return `400`, such as `Properties
disk_format, container_format must be set prior to saving data.` An
`x-openstack-image-size` header that is not an integer returns `400` before
the image is read. Another value must equal the received byte count, as
described in [Declared size](#declared-size). The
`x-image-meta-store` header is ignored without multiple stores. A missing
image returns `404` with `No image found with ID <id>`. The `415` body is
WebOb's unsupported media type text, `The request media type <type> is
not supported by this server.`, followed by the detail `Invalid content
type <type>`. A missing type renders `${CONTENT_TYPE}` in the first part
and `None` in the detail, as Glance does. A payload above
the limit returns `413` with `The incoming image is too large: The provided
image is too large.`, as Glance does above its `image_size_cap`. See the
[Glance upload size error]. A payload refused for its size
leaves the image `queued` and updates its `updated_at`, as the
[Glance restore] does. An uploaded empty file becomes active with size zero and the
MD5 and SHA-512 of an empty payload. Its full download returns `200`
with zero bytes.

### Declared size

An upload or stage request may declare its size in
`x-openstack-image-size`. Zero counts as undeclared. The file store reads the
data in 64 KiB chunks and refuses a different size with `400`:

| Received data | Message |
| --- | --- |
| Shorter than declared, or empty | `Size mismatch: expected <declared> bytes, got <received> bytes` |
| Longer than declared | `Size exceeds: expected <declared> bytes, got <read> bytes` |

`<read>` counts the bytes through the first chunk that passes the declared
size, so 200 KiB declared as `70000` reports `131072`. This check precedes the
format inspection, and the 16 MiB limit when the declared size is below it.
The image accepts the same request again with the correct size. Gophercloud
does not send the header. See the [glance_store size checks].

## Image formats

Creation, format updates, and the image schema accept Glance's default
`image_format` options. DevStack keeps these defaults.

| Field | Values, in schema order |
| --- | --- |
| `container_format` | `ami`, `ari`, `aki`, `bare`, `ovf`, `ova`, `docker`, `compressed`, `luks` |
| `disk_format` | `ami`, `ari`, `aki`, `vhd`, `vhdx`, `vmdk`, `raw`, `qcow2`, `vdi`, `iso`, `ploop` |

Another value returns `400` with Glance's JSON schema detail, for example
`Provided object does not match schema 'image': 'qcow3' is not one of
[None, 'ami', ...]`, followed by the failed `enum` rule and the instance.
A non-string value fails the `type` rule instead, as
`5 is not of type 'null', 'string'`. The comparison is case-sensitive.

Glance inspects uploaded and imported data only for the `bare` container.
Other containers store the data without inspection, and the image
records no virtual size. For `bare`, the oslo.utils `10.3.0` inspectors
read the data in the 64 KiB chunks of the file store: QCOW2, VHD, VHDX,
VMDK, VDI, QED, ISO, GPT (MBR), and LUKS. Data that matches none of them
is `raw`. ISO data with a GPT boot record counts as ISO.

| Declared `disk_format` | Accepted data | Recorded virtual size |
| --- | --- | --- |
| `qcow2`, `vhd`, `vhdx`, `vmdk`, `vdi`, `iso` | The same format | Declared by the data, or `null` when absent |
| `raw` | Any data | Byte count |
| `ami`, `ari`, `aki`, `ploop` | Data that matches no inspector | `null` |

The matched format must then pass its safety checks. QCOW2 rejects a
backing file, an external data file, unknown incompatible features, and
versions other than 2 and 3. VMDK accepts only the `monolithicSparse`
and `streamOptimized` create types, with a descriptor of comments, `ddb`
lines, header fields, and extent lines without a `/`; a stream-optimized
footer must repeat the header. An MBR must define a valid partition, LUKS
must be version 1, and QED is always rejected. VHD, VHDX, VDI, and ISO
only need complete headers. A text-only VMDK descriptor is also
recognized as VMDK. When such text is ASCII in its first 512 bytes but
not in the rest of its first 64 KiB, Glance's inspection stops with an
attribute error that it ignores, so the upload is accepted without a
virtual size.

## Download the fixture image

Use Gophercloud's `imagedata.Download(ctx, client, imageID).Extract()` to
open the image stream, and close it after reading. The request is
`GET /image/v2/images/{image_id}/file` with the project's `X-Auth-Token`.

The `200` response contains a 1,792-byte blank QCOW2 image with a virtual
size of 1 MiB. It sends `Content-Type: application/octet-stream`,
`Content-Length: 1792`, and a hexadecimal `Content-MD5` checksum. The
length and checksum match the image metadata. See the
[Glance download reference] and [Glance download serializer].

## Download one byte range

Use the same file URL with a single `Range` header. A closed range, an
open-ended range, and a suffix range all return `206` and the selected
bytes. For the seeded image the following requests each return four bytes.

| Request `Range` | Response `Content-Range` |
| --- | --- |
| `bytes=0-3` | `bytes 0-3/1792` |
| `bytes=1788-` | `bytes 1788-1791/1792` |
| `bytes=-4` | `bytes 1788-1791/1792` |

`Content-Length` gives the number of bytes in the response body.
`Content-MD5` still matches the checksum of the complete image. An end
offset past the file is clipped to the final byte. A suffix at least as
large as the file returns all bytes with `206`.

`bytes=-0` returns all bytes. Errors carry no `Content-Range` header and
use the [error format](image.md#error-responses):

| Request `Range` | Status | Explanation and detail |
| --- | --- | --- |
| Multiple ranges | `400` | `Requests with multiple ranges are not supported in Glance. You may make multiple single-range requests instead.` |
| Malformed or reversed range | `416` | `The Range requested is not available.`, `Invalid Range header.` |
| Start at or past the end | `416` | `The Range requested is not available.`, `Invalid start position in Range header. Start position MUST be in the inclusive range [0, 1791].` |

Repeated `Range` headers also receive `400`. A full download of a
DevStack deployment is chunked, without `Content-Length`, because of its
web server; SandStack sends the length. See the [Glance range parser],
[Glance download serializer], and [HTTP range semantics].

Use a low-level Gophercloud request to send the range and accept `206`.
`imagedata.Download` remains the full-download helper.

```go
response, err := client.Get(
    ctx, client.ServiceURL("images", imageID, "file"), nil,
    &gophercloud.RequestOpts{
        MoreHeaders:     map[string]string{"Range": "bytes=0-3"},
        OkCodes:         []int{http.StatusPartialContent},
        KeepResponseBody: true,
    },
)
```

On success, read and close `response.Body`. The fixture supports full and
single-range downloads through the baseline Glance v2.0 API.

Without `Range`, Glance also reads a legacy request `Content-Range` header
such as `bytes 0-3/*` and returns `206`. A malformed or out-of-bounds value
returns `416`, and a `*` range returns `500`. A `prefer` query parameter that
names a store returns `400` with `Store selection for download is not
available when multiple backends are not enabled.`, after the
`download_from_store` policy. Other query parameters are ignored, but a query
that is not UTF-8 returns `400` before the image lookup, as in the
[image list](image-list-queries.md#check-order). Ranged uploads are outside
this scope.

An image without data returns `204`. A queued image has no size, so Glance
fails a `Range` or `Content-Range` request for it with `500`, and SandStack
does the same. See the [Glance request ranges].

## Deactivate and reactivate an image

The fixture image starts with status `active`. Set `image_id` to its ID, or
to the ID of any image with data, and send the SandStack admin token with the control request.

```sh
image_url="http://127.0.0.1:8080/_sandstack/image/images/${image_id}/deactivated"
curl --fail -X PUT -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" "$image_url"
```

The control returns `204`, `404` for an unknown image, and `409` for an image
that has no data yet, whose status Glance's own [deactivate
action](image-deactivate.md) refuses too. Image metadata remains readable and reports
`deactivated`, while the Nova server still references the same image.
Full and ranged downloads with a project member's token now return `403`.
Send `DELETE` to the control URL to reactivate the image and download the
original bytes again. `DELETE` changes nothing for an image that is not
deactivated. [Reset the sandbox](reset.md) also restores the
original image and requires a fresh token. See the [Glance download policy].

## Fail the next image download

Send `PUT` to
`/_sandstack/image/images/{image_id}/unavailable-download` with
`X-SandStack-Admin-Token`. The control accepts any image with data and
returns `204`, `404` for an unknown image, or `409` for an image that has no
data yet. Each image has its own pending failure, which deleting the image
discards. The next valid download of the active image returns `503`. This also applies to a
valid byte-range request. Glance returns `503` when its image store is
temporarily unavailable. SandStack sends a text error without image data,
an image checksum, or a content range. See the [Glance store error
handling].

Retry the same download to read the original bytes and checksum. Image
metadata and timestamps remain stable. Metadata requests, unauthorized
requests, downloads of a missing or deactivated image, and invalid
download requests leave the failure pending. Repeating `PUT` schedules
one failure. Send `DELETE` to cancel it. A [sandbox reset](reset.md)
also clears it.

## Verification

Run `go test ./...` to exercise uploads and downloads through Gophercloud.
The HTTP tests check the response headers, file metadata, and
download denial while deactivated. Range tests check the exact bytes and
headers of a partial response and the rejection statuses.
The transient download test checks `503`, a byte-identical SDK retry,
and a ranged retry over HTTP.
The upload tests check size, checksum, hash, and complete and ranged
reads. Create and import tests check the `null` hash fields of queued and
staged images.
An SDK test and the `image-data-refusals` conformance scenario refuse an
upload or stage by another project and on an active image.
Encoded file-path tests check SDK binary upload and download, activation,
checksum metadata, and repeated-upload rejection. Raw HTTP checks cover
queued `204`, complete `200`, ranged `206`, authentication, project scope,
private-image hiding, and single decoding. Community images remain readable
by another project, whose upload is forbidden. Upload and download leave a
pending metadata outage untouched. Encoded fixture downloads preserve a
pending download failure across an invalid range, then return `503` once
and the original bytes on retry. These source-backed tests run against
SandStack at the Glance `3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`
and glance_store `fd967c46dffb6624176d5462348aa26c5756951c` contract,
the latest commits when upload hashing was implemented.

Format inspection tests check the accepted virtual sizes and each
rejection in the domain, and the exact `415` JSON, HTML, and plain bodies
over HTTP, with the rejected image left queued with its checksum.
Domain tests build VHD, VHDX, VMDK (sparse, stream-optimized, and text),
VDI, ISO, LUKS, and QED data from the oslo.utils `10.3.0` layouts, and
check each virtual size, safety rejection, incomplete header, and
uninspected container. HTTP tests create and update images with every
default format, check the exact `enum` and `type` schema details, and
upload VHD, raw, and uninspected data. These format checks are
source-backed against Glance `3db7567f` and oslo.utils `10.3.0`. The
`image-formats` conformance scenario covers these uploads and the
`400` responses, but the DevStack reference was unreachable when it was
added, so it has run only with SandStack as both subject and reference. The
`image-data` conformance scenario was compared against a DevStack
reference run on 2026-12-04: DevStack `42fbe375`, Glance `3db7567f` with
the file store, requirements `5f6b132b` (oslo.utils `10.3.0`), and the
default policies. It covers the queued `204`, upload and full download
headers, a `206` range, a `416` range, the mismatched-format `415`, the
wrong media type `415`, and a failed import task. The only remaining
difference is the [version document](image-import.md#api-version). The
reference run also showed the chunked full download and the `500` retry
upload described above, which the scenario does not record.

[Glance request ranges]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/common/wsgi.py#L325-L377
[Glance upload reference]: https://docs.openstack.org/api-ref/image/v2/#upload-binary-image-data
[Glance upload tests]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/tests/functional/v2/test_images.py#L971-L989
[Glance filesystem store]: https://github.com/openstack/glance_store/blob/fd967c46dffb6624176d5462348aa26c5756951c/glance_store/_drivers/filesystem.py#L645-L748
[Glance hashing algorithm]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/config.py#L220-L221
[Glance format inspection]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/location.py#L597-L697
[oslo.utils format inspector]: https://opendev.org/openstack/oslo.utils/src/tag/10.3.0/oslo_utils/imageutils/format_inspector.py
[Glance image data writer]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/location.py#L490-L534
[Glance image serializer]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1756-L1771
[Gophercloud image upload]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/imagedata/requests.go#L10-L18
[Glance download reference]: https://docs.openstack.org/api-ref/image/v2/#download-binary-image-data
[Glance download policy]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L490-L507
[Glance range parser]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/wsgi.py#L325-L349
[Glance download serializer]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L628-L715
[Glance store error handling]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L689-L715
[HTTP range semantics]: https://www.rfc-editor.org/rfc/rfc9110.html#name-content-range
[Glance restore]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/image_data.py#L56-L71
[glance_store size checks]: https://github.com/openstack/glance_store/blob/b2a68a286e2e52431b7ff89849aadb62e8e57a61/glance_store/_drivers/filesystem.py#L677-L718
[Glance upload size error]: https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/image_data.py#L276-L281
[Glance upload controller]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L129-L152
