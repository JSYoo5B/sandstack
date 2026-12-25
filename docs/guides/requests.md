# Inspect recent requests

Use the request journal to check which OpenStack operations a client
attempted and how the sandbox responded. Typical checks include a `401`
followed by a new token request and a successful retry.

```sh
curl --fail -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" \
  http://127.0.0.1:8080/_sandstack/requests
```

The response contains a `requests` array. Each record has `sequence`,
`method`, `route`, and HTTP `status`. A response with an
`X-Openstack-Request-Id` header also records its value as `request_id`.
Responses without that header omit the optional field. The journal retains
the last 128
completed requests that match a supported OpenStack route. Entries appear
from oldest to newest. An empty journal returns `{"requests":[]}`.

The route is a registered template such as
`/compute/v2.1/{projectID}/servers/{serverID}`. Records contain the template,
method, status, sequence, and optional response ID. Identity requests
rejected by the [JSON precheck](identity.md#request-bodies) are recorded when
they match a supported route, using its template. Unknown paths remain
unrecorded. Health checks and SandStack controls leave
the journal untouched. [Reset the sandbox](reset.md) to clear the journal
and restart the sequence at one.

## Request body size

Compute, Block Storage, and Identity accept request bodies of up to 114,688
bytes, the default `max_request_body_size` of the [size limit filter] in the
[Nova pipeline], [Cinder pipeline], and [Keystone middleware]. A request whose
`Content-Length` is larger receives `413` before its token is checked. The body
follows `Accept` as a WebOb error does and explains `Request is too large.
Larger than max_request_body_size (114688).`

A chunked request declares no length, so Compute and Block Storage refuse a
longer body when they read it, after the token and microversion checks. That
`413` has the same form and explains `Request is too large. Larger than
114688.`

## Order of the body and project checks

Compute and Block Storage read the request body before they compare the project
ID in the path with the token's project. When both are wrong, the response is
the body's refusal:

| Request to another project's path | Status | Message |
| --- | --- | --- |
| Unsupported media type | `415` | `Unsupported Content-Type` |
| Body that is not JSON, or an action body without exactly one key | `400` | `Malformed request body` |
| Block Storage action without a body or a `Content-Type` | `400` | `There is no such action: None. ...` |
| Anything else | `400` | The project mismatch |

SandStack reports the mismatch for an unknown action name, where the services
report the action. See the order in the [Nova resource] and [Cinder resource].

## Malformed query strings

No query is refused for its escapes. Every service except Identity reads the
query as [WebOb 1.8.11][query parser] does: `&` and `;` both separate
parameters, `+` is a space, a name without `=` has an empty value, and an escape
that is not hexadecimal stays in the text. `name=%my%name%` therefore filters on
that literal name, and `name=a;b` is a filter on `a` followed by a parameter
`b`. Send `%3B` for a semicolon in a value. Identity [differs](identity.md) in
that `;` is part of the value, as do the `start`, `end`, `detailed`, and
`user_id` parameters that Nova takes [from the raw query][raw query] for usage
reports and for quota sets other than their `detail`.

A name or value whose bytes are not UTF-8 is refused where the service first
reads the query:

| Service | Status | Message or type |
| --- | --- | --- |
| Compute | `400` | [`Query string is not UTF-8 encoded`][compute query] |
| Block Storage | `400` | [`Error decoding your request. ...`][volume query] |
| Image | `400` | [`Error decoding your request. ...`](image-list-queries.md#check-order) |
| Placement | `400` | [`Invalid query string parameters: 'utf-8' codec can't decode byte ...`][placement query] |
| Networking | `500` | `HTTPInternalServerError` |
| DNS | `500` | `unknown` |

A route that does not read its query takes any, such as the Networking reads of
tags, quotas, and agent schedulers, and a Block Storage group below 3.25.
Differences from the services:

- Compute refuses the query of a `GET` before it answers `404` for a route that
  the microversion does not have. Nova answers `404`.
- Placement's `GET /usages` answers `400` after its policy check, where Placement
  fails with `500` before it.

Load Balancer, Key Manager, and Bare Metal take such a value as text that
matches nothing, where Octavia, Barbican, and Ironic fail with `500`. A list
request with more than 10,000 parameters can be refused with `400`; every other
request applies all of them.

## Forwarded headers

Links in responses ignore `Forwarded` and `X-Forwarded-*` headers, because the
[proxy header filter] leaves `enable_proxy_headers_parsing` off by default.

[query parser]: https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/compat.py#L96-L122
[raw query]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/simple_tenant_usage.py#L250-L255
[compute query]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/validation/__init__.py#L404-L413
[volume query]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/middleware/fault.py#L45-L50
[placement query]: https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/util.py#L206-L217
[size limit filter]: https://github.com/openstack/oslo.middleware/blob/a5251b660b48d01dbcf7bcdf6c596296834dc666/oslo_middleware/sizelimit.py#L92-L113
[Nova resource]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L505-L572
[Cinder resource]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L832-L901
[proxy header filter]: https://github.com/openstack/oslo.middleware/blob/a5251b660b48d01dbcf7bcdf6c596296834dc666/oslo_middleware/http_proxy_to_wsgi.py
[Keystone middleware]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/server/flask/core.py#L42-L62
[Nova pipeline]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/etc/nova/api-paste.ini
[Cinder pipeline]: https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/etc/cinder/api-paste.ini

## Spellings of a path

`route` is the template of the path that served the request, which can differ
from the path the client sent. Assert on the served template:

| Sent | Recorded |
| --- | --- |
| `/network/v2.0/policies`, `/network/v2.0/qos/policies.json` | `/network/v2.0/qos/policies` |
| `/network/v2.0/qos/networks` | `/network/v2.0/networks` |
| `/network/v2.0/security_groups` | `/network/v2.0/security-groups` |
| `/image/v2.9/images` | `/image/v2/images` |
| `/compute/v2.1/`, `/identity/v3/` | `/compute/v2.1`, `/identity/v3` |
| `/identity/v3/users/` | `/identity/v3/users` |

See [other spellings of a Networking path](network.md#other-spellings-of-a-path).
Compute and Block Storage paths with and without a project ID are separate
routes, so `/volume/v3/{projectID}/volumes` and `/volume/v3/volumes` are
recorded as sent. A spelling that no route serves, such as
`/network/v2.0/networks/`, is not recorded.

[Fault controls](network-list-fault.md) have no path patterns. They name a
project or resource, so every spelling that reaches the operation can consume
them.

Keep a Gophercloud result before calling `Extract` and read its
`Header.Get("X-Openstack-Request-Id")`, including when `Extract` returns an
error. Find that ID in the journal to associate the response with its
registered route and status. For example, a normal detail read, an injected
`503`, and an explicit retry have three distinct IDs and three records in
completion order. The journal records the standard response header once;
Nova and Cinder's equal `X-Compute-Request-Id` alias does not add another
field or record. Keystone responses carry the header too. See the
[Glance](image-request-ids.md),
[Cinder](volume-request-ids.md), and [Neutron](network-request-ids.md)
response-ID guides for their supported boundaries.

The journal reads the outgoing response header, which in Image can
[repeat the client's ID](image-request-ids.md#incoming-request-ids). It does not
collect other incoming request IDs or other request headers, bodies, query
strings, or resource path values. This diagnostic API is a SandStack
control, not an OpenStack endpoint. Recording an ID does not change the
operation, its fault, or the service's header coverage.

Run `go test ./...` to exercise SDK baseline, injected detail failure and
explicit retry correlation for Nova, Glance, Cinder and Neutron. Raw HTTP
checks cover the optional field, administrator-only access, request-data
exclusion and reset. Application tests check bounded retention, detached
snapshots, reset sequencing and concurrent records with their IDs. These
checks run against SandStack; no reference OpenStack deployment was run
for this journal scenario.
