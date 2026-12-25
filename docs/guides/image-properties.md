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
strings and Unicode values are supported, except for the
[characters Glance does not store](#characters-glance-does-not-store). Values containing `%2F` or `+`
remain literal, and there is no 255-character value limit. SandStack limits
a PATCH body to 16 MiB, though Glance sets no limit. Null and non-string values return
`400`, except that `kernel_id` and `ramdisk_id` accept `null`.

## Patch operations

`PATCH` accepts both `application/openstack-images-v2.1-json-patch`, which the
SDK sends, and `application/openstack-images-v2.0-json-patch`, whose
operations name the path under `add`, `remove` or `replace`. Every operation
is validated before any applies, and either all apply or none, except
for [refused tags](#characters-glance-does-not-store). An empty array changes
nothing.

Paths decode `~1` to `/` and `~0` to `~` and trim surrounding spaces. In the
newer format `add` sets a value whether or not it exists. In the older format
`add` of an existing attribute or property returns `409` with
`Property <name> already present.` Core attributes accept `add` and
`replace`; removing one returns `403` with
`Property <name> may not be removed.`

Values must match the image schema, or the request returns `400` with the
schema explanation. Read-only, reserved and encryption attributes return
`403`. On an image with an encryption key ID, `replace` of the visibility or a
format returns `403`. Location changes always return `403`, as on a deployment
that hides locations.

A location value must match the schema, or the request returns `400` with the
schema explanation. A path that is not a string returns `500`, as in Glance.

Some names are attributes of Glance's image object. `helper`, `member`, `repo`,
`context`, `notifier` and the lifecycle method names accept `add` and `replace`
without storing anything. `base`, `image_id`, `extra_properties`, `__class__`
and `__dict__` return `500`. Removing any of them returns `403`, and the older
`add` returns `409`.

A `null` name, `kernel_id` or `ramdisk_id` is stored as `null`. A negative
capacity minimum returns `400`
after the image and the `modify_image` policy are checked, and more than 128
tags return `413` at the same point, before duplicates are removed. See the
[patch deserializer](https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1647-L1779)
and [patch operations](https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L833-L901).

## Ownership, state, and quota

Only the owner changes annotations, as the [Image policy](image-policy.md)
describes. Other projects receive `403` for visible images and `404`
otherwise. Custom annotations can change while
queued, uploading, active, or deactivated; they do not share the
[format replacement restriction](image-format-updates.md).
Every `PATCH` with at least one operation refreshes `updated_at`, even when it
assigns the current values; an empty array leaves it. See the
[image save](https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/sqlalchemy/api.py#L1027-L1032).
Unrelated metadata and image bytes are retained.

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
slot. Other than [refused tags](#characters-glance-does-not-store),
rejected operations leave all image state unchanged. Property changes,
failed changes, lists, uploads, and downloads leave the
[metadata failure](image.md#fail-the-next-image-metadata-read) pending.

Error responses use the [error format](image.md#error-responses).
Properties also [filter the image list](image-list-queries.md#filter-by-property-or-attribute).
Custom schemas and configurable property protections or quota are not
available.

## Characters Glance does not store

Glance refuses four-byte UTF-8 characters, such as emoji, after the policy and
quota checks. Create and `PATCH` return `400`:

| Value | Message |
| --- | --- |
| Name, owner, or property value | `Name can't contain 4 byte unicode characters.`, with the attribute's name in title case |
| Property name | `Property names can't contain 4 byte unicode.` |
| Tag | `Param values can't contain 4 byte unicode.` |

Adding one tag prefixes the tag message with `Could not update image: `. An
image member ID is refused as `Member`. Glance saves the image before its
tags, so a refused tag leaves a created image without tags, or the other
changes of a `PATCH` applied. See the
[character check](https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/common/utils.py#L705-L743)
and the [image repository](https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/__init__.py#L162-L190).

## Custom properties on create

Image creation accepts further members as custom properties. Values are
strings, except that `kernel_id` and `ramdisk_id` also accept `null` and must
otherwise be UUIDs. A value the schema
refuses returns `400` with the schema explanation. A name longer than 255
characters returns `400`.

`location`, `locations`, `deleted`, `deleted_at` and names beginning with
`os_glance` are reserved. `direct_url`, `self`, `file`, `schema`, `stores`,
`created_at`, `updated_at`, `status`, `checksum`, `size` and `virtual_size`
are read-only. Both return `403`. `os_hash_algo` and `os_hash_value` are
ignored. More than 128 properties return `413`.

The `os_encrypt_*` properties are checked as Glance checks them. The format
and key ID are required together, and the `luks` container requires both. The
format must be `LUKSv1`, and the image formats must be `bare` with `qcow2` or
`luks` with `raw`. An image with `os_encrypt_key_id` or
`cinder_encryption_key_id` must be `private`, or creation returns `400` with
`Encrypted images must be created with visibility set to private.`
Image does not register or verify the secret, also when the
[Key Manager API](key-manager.md) is served.

See the
[create deserializer](https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1546-L1590)
and [encryption checks](https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L146-L244).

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
snapshot isolation, atomicity, lifecycle independence, and timestamp refreshes.
These are source-backed checks against SandStack; no reference Glance
deployment was run for this scenario.
