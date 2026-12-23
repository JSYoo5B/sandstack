# Health checks

Networking, Image, Block Storage, and Identity serve the
`oslo.middleware` [health check](https://github.com/openstack/oslo.middleware/blob/464357252b64453aafec004b8c08983907ac7c86/oslo_middleware/healthcheck/__init__.py)
that their upstream API mounts. Compute has none.

| Path | Reasons | `X-Openstack-Request-Id` |
| --- | --- | --- |
| `/network/healthcheck` | `OK` | No |
| `/image/healthcheck` | `OK` | No |
| `/volume/healthcheck` | `OK` | Yes |
| `/identity/healthcheck` | none | Yes |

The mounts follow the [Neutron], [Glance], and [Cinder] paste files and the
[Keystone application]. Neutron, Glance, and Cinder configure the
[`disable_by_file` backend], which reports `OK`. SandStack has no control that
disables a service. Keystone configures no backend, so its reason list is
empty.

Every path below a mount, including a trailing slash, answers the same way. No
authentication applies, and the request body is not read. These requests are
not recorded in the [request journal](requests.md) and do not wait for a
reset.

`HEAD` returns `204` with no body. Every other method returns `200` in the type
the `Accept` header selects:

| Type | Body |
| --- | --- |
| `text/plain` (default) | The reasons, one per line. Keystone's body is empty. |
| `text/html` | An HTML page with a table of the reasons. |
| `application/json` | `detailed` (`false`) and `reasons`, indented by four spaces. |

A missing or invalid `Accept` header, or one that accepts none of these types,
selects plain text.

[Neutron]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/etc/neutron/api-paste.ini
[Glance]: https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/etc/glance-api-paste.ini
[Cinder]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/etc/cinder/api-paste.ini
[Keystone application]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/application.py
[`disable_by_file` backend]: https://github.com/openstack/oslo.middleware/blob/464357252b64453aafec004b8c08983907ac7c86/oslo_middleware/healthcheck/disable_by_file.py
