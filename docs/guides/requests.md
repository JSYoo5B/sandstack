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
