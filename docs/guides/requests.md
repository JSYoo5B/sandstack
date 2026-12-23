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

Compute and Block Storage routes that read a JSON body accept up to 114,688
bytes, the default `max_request_body_size` of the `sizelimit` filter in the
[Nova pipeline] and [Cinder pipeline], and answer `413` to a longer body.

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

The journal reads the outgoing response header. It does not collect
arbitrary incoming request IDs or other request headers, bodies, query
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
