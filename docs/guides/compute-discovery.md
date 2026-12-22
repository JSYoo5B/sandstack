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

[Nova extension list]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/extension_info.py
[Nova version documents]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/versions.py#L30-L70
