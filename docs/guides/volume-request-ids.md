# Cinder response request IDs

Use response request IDs to distinguish a volume detail read, an injected
failure, and an explicit retry through Gophercloud v2.15.0. Authenticate
with the [Identity fixture](identity.md) and discover the Block Storage v3
client as in the [Block Storage sandbox](volume.md).

Keep the result from `volumes.Get` before calling `Extract`. Its `Header`
contains both `X-Openstack-Request-Id` and `X-Compute-Request-Id`, each with
one identical value: `req-` followed by a UUID4. A new request receives a
fresh ID. Cinder retains the compute-named compatibility header in its
WSGI response path; it is not limited to Nova. See [Cinder response IDs].

Read the fixture volume once, arm its [detail outage](volume.md#fail-the-next-volume-detail-read),
and repeat the read. The injected `503` carries both headers, with a new
ID. Gophercloud retains response headers even when `Extract` returns an
error; see [Gophercloud response parsing]. An explicit retry succeeds with
a third ID and the original volume state. Default Gophercloud retry
configuration is used; these checks do not install an automatic retry
callback.

## Supported boundary

SandStack adds both headers on its registered Cinder routes, with or
without the project ID, after accepting authentication, API version, and
the URL project's match with the scoped token when the URL names one.
The supported version remains `3.0`. Handler errors retain both headers,
including the sandbox's injected detail failure. The [request
journal](requests.md) records the standard response header as
`request_id`; the equal compatibility alias adds no extra field.

Cinder adds `X-Compute-Request-Id` only while serializing a controller
result. Controllers that return a bare WebOb response skip that step:
deletion of a volume, snapshot, or transfer, and deletion of one volume or
snapshot metadata key. These responses carry only
`X-Openstack-Request-Id` and WebOb's default `Content-Type: text/html;
charset=UTF-8`. Empty action results, such as `os-extend` or
`os-set_bootable`, are serialized and carry both headers with
`Content-Type: application/json`. See the [Cinder result serialization]
and [Cinder volume delete response]. A DevStack run at Cinder
`e44a02bac805e89eacaf0cf0c0837396c1d94f75` showed the same headers; see
the [Block Storage reference run](volume.md#reference-run).

This scenario sends no incoming request ID. Inbound and global request-ID
propagation, discovery, authentication and scope errors, rejected API
versions, mismatched URL projects, unknown routes, and unsupported methods
are outside its compatibility claims. The native Cinder pipeline installs
request-ID middleware before authentication and discovery and therefore
has broader coverage than this bounded implementation. See [Cinder API
pipeline].

## Source and verification

The baseline is Cinder `e0d047d05006cf2b9e14dc6ce782a58f3bd553f1`,
verified as the latest default-branch commit for this scenario. Its own
[request-ID middleware] subclasses oslo.middleware's implementation. The
[dependency constraints] pin oslo.middleware 8.3.0, whose immutable source
is `a3f6844dc10d265bdd9643ffed59c0ef437ce887`. Its [request-ID response
wrapper] generates a fresh local ID and adds `x-openstack-request-id`.
The [Cinder context construction] preserves the generated ID; normal
[response serialization] and [fault serialization] add
`x-compute-request-id` from that same context. The [UUID4 generator] is
from oslo.context 6.6.0 at
`43e577f6742ec36e15419235be347f74d32f0bea`.

The Gophercloud test checks equal headers, fresh IDs across the baseline,
injected `503`, explicit retry and further reads, and unchanged volume
state. Raw HTTP tests check single headers, equality, UUID4 shape,
version headers, resource and metadata reads, list routes, creation,
update, deletion, handler errors and failure recovery. Focused API tests
check factory injection and guard ordering. Run `go test ./...` to run
these tests against SandStack. These are source-backed checks against the
assembled local handler; no reference OpenStack deployment was run for
this scenario.

[Cinder response IDs]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/openstack/wsgi.py#L1369-L1372
[Gophercloud response parsing]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/service_client.go#L166-L179
[Cinder API pipeline]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/etc/cinder/api-paste.ini#L13-L68
[request-ID middleware]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/middleware/request_id.py#L26-L70
[dependency constraints]: https://github.com/openstack/requirements/blob/9df5a54ec1a9c0dce52031fdf4490b33c6ddd4ab/upper-constraints.txt#L289
[request-ID response wrapper]: https://github.com/openstack/oslo.middleware/blob/a3f6844dc10d265bdd9643ffed59c0ef437ce887/oslo_middleware/request_id.py#L62-L79
[Cinder context construction]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/middleware/auth.py#L81-L88
[response serialization]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/openstack/wsgi.py#L915-L927
[fault serialization]: https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/openstack/wsgi.py#L1345-L1361
[UUID4 generator]: https://github.com/openstack/oslo.context/blob/43e577f6742ec36e15419235be347f74d32f0bea/oslo_context/context.py#L67-L69
[Cinder result serialization]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L525-L549
[Cinder volume delete response]: https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L68-L95
