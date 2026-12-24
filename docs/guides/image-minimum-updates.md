# Change image boot requirements

Use Gophercloud v2.15.0 `images.Update` with one
`images.ReplaceImageMinDisk{NewMinDisk: value}` or
`images.ReplaceImageMinRam{NewMinRam: value}` operation to change an owned
image's minimum boot requirements. Disk is measured in GiB and RAM in MiB.
Zero removes the respective minimum. Send separate requests to change both.

These operations use `PATCH /image/v2/images/{image_id}` with
`Content-Type: application/openstack-images-v2.1-json-patch`. Each request
contains one `replace` operation for `/min_disk` or `/min_ram` and returns
`200` with the updated image. Detail and list responses expose the current
values. Each update refreshes `updated_at`, even when it assigns the existing
value. Other metadata, image state, and image bytes are retained.

For example:

```json
[{"op":"replace","path":"/min_disk","value":2}]
```

The metadata update does not perform a resize or boot operation. Subsequent
image-backed requests use the current requirements. Raising `min_disk` to
`2` makes a Cinder image-backed volume request with `Size: 1` fail with
`400`. Resetting it to zero allows that request, subject to its other checks.
The [volume provisioning control](volume.md#create-and-provision-a-volume)
then completes the SandStack volume creation explicitly.

RAM changes are also checked during
[Nova rebuilds of the same image](compute-rebuild-minimum.md). A flavor
below the current minimum is rejected; equality satisfies the RAM check.

## Validation and ownership

Values must be nonnegative JSON integers. Whole-valued JSON numbers such
as `1.0` or `1e0` are also accepted by this PATCH path and returned as
integers. `-0.0` becomes zero. Strings, booleans, null, objects, arrays,
and fractional values return `400`. A value above `2147483647` returns `400`
with `'min_disk' value out of range, must not exceed 2147483647.`, on create
as well. See the [database integer limit](https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/sqlalchemy/api.py#L108-L122).
This addition does not change the image creation parser.

A negative whole value returns `400` in the [error format](image.md#error-responses). For example, setting
`min_disk` to `-1` returns
`Invalid value '-1' for parameter 'min_disk': Cannot be a negative value`
followed by a newline. Other invalid values receive SandStack's bounded
validation response; exact jsonschema diagnostic formatting is not emulated.

The owning project can change these properties without a new image state
transition; see the [Image policy](image-policy.md) for role checks. Another project receives `403` when it can see the image and
`404` otherwise. Rejected requests leave all image fields unchanged.
The [single-operation PATCH subset](image.md#rename-the-fixture-image) remains in
effect; this does not add arbitrary JSON Patch operations.

Updates, list reads, and internal image lookups for volume creation leave
the [metadata failure](image.md#fail-the-next-image-metadata-read) pending.
After it is consumed, a retried detail read returns the current minimums.

## Sources and verification

This scenario follows Glance commit
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, verified as the latest
default-branch commit when implemented. See the
[update controller](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L617-L678),
[integer properties](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1995-L2003),
and [negative minimum guards](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/domain/__init__.py#L223-L247).

The downstream volume check follows Cinder commit
`e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`, also verified as the latest
default-branch commit. The
[image-backed creation flow](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/volume/flows/api/create_volume.py#L235-L253)
uses [image minimum disk validation](https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/volume/volume_utils.py#L1119-L1126).

Glance's [schema validation](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/schema.py#L34-L38)
uses jsonschema without a declared draft. The current OpenStack
[constraints pin jsonschema 4.26.0](https://github.com/openstack/requirements/blob/9df5a54ec1a9c0dce52031fdf4490b33c6ddd4ab/upper-constraints.txt#L537).
Its [integer type checker](https://github.com/python-jsonschema/jsonschema/blob/a7277432b0f7bcd0551f6e589d30457017125df4/jsonschema/_types.py#L195-L204)
accepts whole-valued floats under the
[default validator](https://github.com/python-jsonschema/jsonschema/blob/a7277432b0f7bcd0551f6e589d30457017125df4/jsonschema/validators.py#L1396-L1399).

Assembled-server tests use Gophercloud v2.15.0 to update both minimums,
observe list/detail projections, reject a too-small image-backed volume,
and provision it after clearing the minimum. Raw HTTP checks cover numeric
forms, invalid values, repeated values, ownership, unchanged fields, and
a pending metadata failure. These are source-backed checks against
SandStack; no reference OpenStack deployment was run for this scenario.
