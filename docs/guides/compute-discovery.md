# Compute discovery

[Compute sandbox](compute.md)

`GET /extensions` and `GET /extensions/{alias}` return Nova's extension
list, under `os_compute_api:extensions`, which any token passes. Nova's
list is fixed and names extensions whatever a deployment serves, so it
does not say which SandStack routes exist. An unknown alias gets `404`.
Use `extensions.List` and `extensions.Get` in Gophercloud.

`GET /versions/v2.1` returns the same document as `GET /` of the
Compute endpoint, `GET /versions/v2.0` the deprecated 2.0 document, and
another ID gets `404`. Both need a token. See the [Nova extension list]
and [Nova version documents].

`GET` of the Compute root lists `v2.1` only. Nova's default configuration also
serves the deprecated `/v2` endpoint, which ignores microversion headers and
unknown request fields, and lists `v2.0` first. SandStack does not serve that
endpoint and returns `404` for `/compute/v2`, so it does not list the version.
See the [Nova version list] and [Nova legacy endpoint].

The Compute root returns the `v2.1` version document instead of the list when
the `Content-Type`, or otherwise the preferred JSON type of `Accept`, carries
`version=2.1`. See [Nova URL map].

[Nova URL map]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/urlmap.py
[Nova version list]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/views/versions.py#L49-L64
[Nova legacy endpoint]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/etc/nova/api-paste.ini#L18-L31
[Nova extension list]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/extension_info.py
[Nova version documents]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/versions.py#L30-L70
