# Compute image proxy

[Compute sandbox](compute.md)

Nova forwards these calls to the Image service with the caller's token,
so [image](image.md) visibility and policy apply. Use the Image API for
new code.

| Path | Methods | Removed from |
| --- | --- | --- |
| `/images`, `/images/detail` | `GET` | 2.36 |
| `/images/{id}` | `GET`, `DELETE` | 2.36 |
| `/images/{id}/metadata` | `GET`, `POST`, `PUT` | 2.39 |
| `/images/{id}/metadata/{key}` | `GET`, `PUT`, `DELETE` | 2.39 |

From those microversions the routes return `404`.

An image has `status` `ACTIVE` or, while queued, `SAVING`; other Image
statuses show as `UNKNOWN`. Its `metadata` is the custom properties.

The lists accept `name`, `status`, `changes-since`, `server`, `type`,
`minRam`, `minDisk`, `property-*`, `limit`, and `marker`, and use the
Image default order, newest first. Nova strips the characters of `property-` from the front of a
`property-*` name, not the prefix, so `property-os_distro` filters on
`s_distro`; SandStack does the same. `images_links` has a `next` link
when a page holds `limit` images, or 1000 without a limit, and repeats only
the parameters Nova knows. `limit`, `page_size`, and `offset` must be at
least `1`; `0`, an empty value, or a non-digit gets `400`. See the
[Nova image query schema].

A query parameter on a metadata `GET` gets `500` naming `KeyError`, because
Nova gives those routes an empty query schema. See [Nova query validation].

A metadata write replaces the image's properties and is limited by the
`metadata_items` quota, which returns `403` `Image metadata limit
exceeded`. Deleting a protected or unowned image gets `403`.

A pending [image list](image-list-fault.md) or [image
metadata](image.md#fail-the-next-image-metadata-read) failure is consumed by
the matching proxied read, which returns `500` `computeFault` naming
`glanceclient.exc.HTTPServiceUnavailable`. The metadata routes read the image
first and consume it too.

See the [Nova image proxy], [Nova image metadata], [Nova Glance client],
and [python-glanceclient list].

[Nova image proxy]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/images.py
[Nova image query schema]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/schemas/images.py#L27-L55
[Nova query validation]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/__init__.py#L351-L376
[Nova image metadata]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/image_metadata.py
[Nova Glance client]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/image/glance.py#L774-L813
[python-glanceclient list]: https://github.com/openstack/python-glanceclient/blob/616dbd4bba8b36100dae6e3307426376af814d2b/glanceclient/v2/images.py#L84-L181
