# Update image string annotations

Use Gophercloud v2.15.0 `images.Update` with one `UpdateImageProperty`
operation to manage an owned image's custom string annotation:

```go
images.Update(ctx, client, imageID, images.UpdateOpts{
    images.UpdateImageProperty{Op: images.AddOp, Name: "role", Value: "guest"},
})
```

`AddOp` creates a key or overwrites its existing value. `ReplaceOp` changes
an existing key. `RemoveOp` deletes an existing key; omit its value. All
successful operations return `200` with the current image. Replacing or
removing a missing key returns `409` with explanation
`Property role does not exist.` for the key `role`.

Annotations appear as top-level string fields in raw image responses and
as entries in the SDK's `Image.Properties`, including list results. Empty
strings and Unicode values are supported. Values containing `%2F` or `+`
remain literal, and there is no 255-character value limit. The existing
64 KiB PATCH body limit still applies. Null and non-string values return
`400`.

## Supported patch subset

Send one operation with the SDK's
`application/openstack-images-v2.1-json-patch` media type. Add and replace
need exactly `op`, `path`, and `value`; remove needs `op` and `path` only.
This newer patch format allows add to overwrite an existing annotation.
The older patch draft's different add behavior is outside this scenario.

Names use ASCII letters followed by letters, digits, underscore, dot,
colon, or hyphen. Leading underscores, whitespace, Unicode names, nested
paths, and JSON Pointer escapes are outside this subset and return `400`.
The SDK does not escape its `Name` for JSON Pointer syntax. Existing core
image updates retain their documented replace-only rules; annotations do
not add operations for owner, locations, stores, or other core fields.

Read-only attributes such as `id`, `status`, and `size` return `403`.
The reserved names `location`, `deleted`, and `deleted_at`, and every name
beginning with `os_glance`, also return `403`. Common implementation
attributes such as `image_id`, `extra_properties`, `base`, `helper`,
`member`, and data/lifecycle method names are rejected with `400`.
Native implementation-attribute collisions, including plugin proxy
attributes, are outside compatibility claims. This does not emulate
Python object attribute assignment.

## Ownership, state, and quota

Only the owner changes annotations, as the [Image policy](image-policy.md)
describes. Other projects receive `403` for visible images and `404`
otherwise. Custom annotations can change while
queued, uploading, active, or deactivated; they do not share the
[format replacement restriction](image-format-updates.md).
Actual changes update `updated_at`, while an identical assignment is a
no-op. Unrelated metadata and image bytes are retained.

The current `auto_disk_config` annotation participates in
[Nova rebuild restrictions and inheritance](compute-image-disk-config.md).

The fixed limit is 128 extra properties per image, following the upstream
default. Existing properties from snapshots or volume uploads count too;
internal keys beginning with `os_glance` do not count and cannot be written
through these operations. Adding a 129th key returns `413` with explanation:

```text
The limit has been exceeded on the number of allowed image properties. Attempted: 129, Maximum: 128
```

Overwriting an existing key at the limit succeeds. Removing a key frees a
slot. Rejected operations leave all image state unchanged. Property changes,
failed changes, lists, uploads, and downloads leave the
[metadata failure](image.md#fail-the-next-image-metadata-read) pending.

Error responses use the [error format](image.md#error-responses).
This scenario does not add property filtering, custom schemas, configurable
property protections or quota, or arbitrary JSON Patch operations.

## Custom properties on create

Image creation accepts further members as custom properties. Values are
strings, except that `kernel_id` and `ramdisk_id` also accept `null`, which
SandStack leaves unset, and must otherwise be UUIDs. A value the schema
refuses returns `400` with the schema explanation. A name longer than 255
characters returns `400`.

`location`, `locations`, `deleted`, `deleted_at` and names beginning with
`os_glance` are reserved. `direct_url`, `self`, `file`, `schema`, `stores`,
`created_at`, `updated_at`, `status`, `checksum`, `size` and `virtual_size`
are read-only. Both return `403`. `os_hash_algo` and `os_hash_value` are
ignored. More than 128 properties return `413`.

The `os_encrypt_*` properties are checked as Glance checks them: the format
and key ID are required together, the formats must be `bare` with `qcow2`,
and the image must be `private`. SandStack has no key manager, so it does not
register or verify the secret.

Creation still requires a name and does not accept `id` or `tags`. See the
[create deserializer](https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1546-L1590)
and [encryption checks](https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L146-L235).

## Sources and verification

This scenario follows Glance commit
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, verified as the latest
default-branch commit when implemented. See the
[property operations](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L657-L718),
[reserved/read-only guards](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1450-L1463),
and [patch draft selection](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1507-L1522).
[String additional properties](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/schema.py#L108-L116)
and the [default property quota](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/config.py#L265-L272)
are applied with the [new-key count check](https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/quota/__init__.py#L101-L120).

Assembled-server tests use Gophercloud v2.15.0 for all three operations,
overwrite behavior, long Unicode values, list projection, and active-image
changes with data reads and an independent detail failure. Raw HTTP checks cover
shape/type guards, reserved names, ownership, the 128-key boundary, failure
preservation, and removal freeing quota. App tests check seeded-key counting,
snapshot isolation, atomicity, lifecycle independence, and no-op timestamps.
These are source-backed checks against SandStack; no reference Glance
deployment was run for this scenario.
