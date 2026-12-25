# Unknown paths and unsupported methods

Under the Compute, Block Storage, Image and Networking version paths, a request
that matches no operation is authenticated first. Without a valid token it
receives that service's `401`.

`OPTIONS` requests are the exception, because every service loads the CORS
filter ahead of authentication. Compute, Block Storage, Networking and Identity
keep a successful answer and turn every other one into an empty `200`, with or
without a token. Image answers an empty `200` as described in
[the image guide](image.md#version-prefixes-unserved-methods-and-the-image-cache).

With a valid token:

| Service | Unknown path | Unsupported method on a known path |
| --- | --- | --- |
| Compute, Block Storage | `404` | `404` |
| Image | `404` | `405` with the upstream `Allow` list |
| Networking | `404` `HTTPNotFound` as a `NeutronError` | [`405` or `404`](network.md#unsupported-methods) as a `NeutronError` |

Compute, Block Storage and Image render the error as `text/html`,
`application/json` or `text/plain` according to `Accept`. A path that SandStack
does not implement is answered like an unknown one, even when upstream serves
it. These requests stay out of the [request journal](requests.md).

Identity answers without a token as Flask does: an unknown path gets an HTML
`404`, and an unsupported method a JSON `405` with `Allow`. Paths outside the
services get a plain-text `404`, and so do those of an optional service that is
off. The optional services use the error format of their guides.

## Upstream references

- [Nova router](https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/wsgi.py#L207-L222)
- [Cinder pipeline](https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/etc/cinder/api-paste.ini)
- [Glance reject routes](https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/router.py)
- [Neutron error translation](https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/hooks/translation.py)
