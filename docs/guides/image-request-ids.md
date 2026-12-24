# Glance response request IDs

Use response request IDs to distinguish an image metadata read, an injected
failure, and an explicit retry through Gophercloud v2.15.0. Authenticate with
the [Identity fixture](identity.md) and discover the Image v2 client as in
the [Image sandbox](image.md).

Keep the result from `images.Get` before calling `Extract`. Read
`result.Header.Get("X-Openstack-Request-Id")` on both successful results and
errors. The header contains one `req-` prefix followed by a UUID4. Each
request without an ID of its own receives a fresh one; retrying a failed
read receives another ID.
Gophercloud retains the response headers even when the request returns an
error. See [Gophercloud response parsing].

Read the fixture metadata once, arm its [metadata outage](image.md#fail-the-next-image-metadata-read),
and issue the same read again. The injected `503` has its own request ID.
An explicit retry succeeds with a third ID and the original image metadata.
The ID identifies the response; it does not change the image or schedule
another failure. SandStack does not add the Nova-specific
`X-Compute-Request-Id` alias to Glance responses.

## Supported boundary

SandStack adds the header after accepting a project-scoped token on its
registered authenticated Glance v2 routes. It survives handler errors as
well as successful responses, including metadata and list reads, schemas,
image creation and deletion, uploads, and full or partial downloads.
The [request journal](requests.md) records this response ID as `request_id`.

Authentication and scope errors, public version discovery, unknown routes,
and unsupported methods are outside its compatibility claims.

## Incoming request IDs

An `X-Openstack-Request-ID` sent with an authenticated request becomes the
response's request ID, with `req-` added in front when it is missing. This is
where Glance differs from the other services, which keep such a value as a
global request ID and answer with an ID of their own. See
[Glance context construction] and the [response hook]. Glance fails on an ID
of more than 64 characters; SandStack ignores it and generates one.

## Source and verification

The source baseline is Glance
`3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef`, the latest default-branch
commit checked for this scenario, and oslo.context 6.6.0 at
`43e577f6742ec36e15419235be347f74d32f0bea`.
The [default authenticated pipeline] uses Glance's own context middleware.
Its [response hook] adds `x-openstack-request-id`; a missing context ID
uses oslo.context's [UUID4 generator] and [context default]. An early
middleware rejection can bypass the response hook, as shown by the
[request middleware flow]. These sources do not establish that every
unauthorized response carries an ID.

The Gophercloud test checks distinct IDs on the baseline, injected `503`,
explicit retry, and subsequent reads, with unchanged successful metadata.
Raw HTTP tests check one UUID4 header, no Nova alias, and distinct IDs on
metadata, list, schema, data, range, mutation, visibility, validation, and
injected-failure responses. Focused API tests check that an injected factory
runs once after accepted project authentication and before the handler.
Run `go test ./...` to execute these tests against SandStack. These are
source-backed checks against the assembled local handler; no reference
OpenStack deployment was run for this scenario.

[Gophercloud response parsing]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/service_client.go#L166-L179
[default authenticated pipeline]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/etc/glance-api-paste.ini#L37-L44
[response hook]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/middleware/context.py#L71-L86
[Glance context construction]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/middleware/context.py#L135-L149
[UUID4 generator]: https://github.com/openstack/oslo.context/blob/43e577f6742ec36e15419235be347f74d32f0bea/oslo_context/context.py#L67-L69
[context default]: https://github.com/openstack/oslo.context/blob/43e577f6742ec36e15419235be347f74d32f0bea/oslo_context/context.py#L220-L223
[request middleware flow]: https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/wsgi.py#L87-L97
