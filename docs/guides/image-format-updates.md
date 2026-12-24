# Complete queued image formats

Create an image without formats, then use Gophercloud v2.15.0
`images.Update` to complete its metadata before uploading bytes:

```go
images.Update(ctx, client, imageID, images.UpdateOpts{
    images.UpdateImageProperty{
        Op: images.ReplaceOp, Name: "container_format", Value: "bare",
    },
})
```

Repeat with `Name: "disk_format", Value: "qcow2"`, or pass both operations
in one request. The image stays
`queued`, and both fields appear in the update, detail, and list responses.
Both formats are required before the [file upload](image-data.md#upload-a-queued-image-file)
can activate the image. Uploaded bytes are stored as supplied; this does
not add a file codec validator.

## Values and lifecycle

Either field accepts the default Glance
[image formats](image-data.md#image-formats), the same values that
creation and the image schema accept. A raw single
`replace` operation can also set either field to JSON `null` while queued:

```json
[{"op":"replace","path":"/disk_format","value":null}]
```

Null clears the field and blocks upload until it is supplied again. The
SDK's `UpdateImageProperty.Value` is a string, so use a raw PATCH for null.
Empty strings, other format values, and non-string/non-null values return
`400` with the schema validation detail described in
[Image formats](image-data.md#image-formats). The PATCH media
type and rules are the same as for
[other image updates](image-properties.md#patch-operations).

Set formats before staging or uploading data. In the local `uploading`,
`active`, or `deactivated` states, replacement returns `403`, including
when assigning the current value or null. The explanation is
`Attribute disk_format can be only replaced for a queued image.`, or the
same message with `container_format` for that field, in the
[error format](image.md#error-responses).
No image metadata or bytes change on rejection. As in Glance, the formats of
an `importing` image can still change, for example during a
[held import](image-import.md#hold-an-import).

Only the owner can change formats, as the [Image policy](image-policy.md)
describes. Other projects receive `403` for visible images and `404` for
images they cannot see. Valid queued updates
[refresh `updated_at`](image-properties.md#ownership-state-and-quota) and
retain all unrelated metadata. Updates, uploads, downloads, and rejected
format changes leave
the [metadata failure](image.md#fail-the-next-image-metadata-read) pending.

## Sources and verification

This scenario follows Glance commit
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, verified as the latest
default-branch commit when implemented. See the
[format setters](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/domain/__init__.py#L197-L221),
[update and error mapping](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L617-L678),
and [nullable format schema](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1955-L1963).
The [SDK property update builder](https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/image/v2/images/requests.go#L390-L419)
provides the replace operations.

Assembled-server tests use Gophercloud v2.15.0 to create a formatless image,
complete its formats, upload and download bytes, and observe active-format
rejection with an independent metadata failure. Raw HTTP checks cover null,
invalid values, ownership, and uploading/active/deactivated errors. App tests
cover lifecycle checks before mutation, same-value rejection, repeated values,
and upload readiness after clearing and restoring formats. These are
source-backed checks against SandStack; no reference Glance deployment was run.
