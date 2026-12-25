# Neutron response request IDs

Use response request IDs to distinguish a network read, an injected
failure, and an explicit retry through Gophercloud v2.15.0. Authenticate
with the [Identity fixture](identity.md) and discover the Networking v2
client as in the [Networking sandbox](network.md).

Keep the result from `networks.Get` before calling `Extract`. Read
`result.Header.Get("X-Openstack-Request-Id")` on successful and failed
results. The response has one value with a `req-` prefix followed by a
UUID4. Each new request receives a fresh ID. Neutron responses do not add
Cinder's `X-Compute-Request-Id` compatibility alias.

Read the fixture network, arm its [detail outage](network.md#fail-the-next-network-detail-read),
and read it again. The injected `503` has its own ID. Gophercloud retains
response headers even when `Extract` returns an error; see [Gophercloud
response parsing]. Explicitly retry the read to receive the original
network state with a third ID. These checks use the default retry
configuration and do not install an automatic retry callback.

## Supported boundary

SandStack adds the header after accepting an identity on its registered
Neutron routes. This includes project-scoped operations and the existing
[unscoped external-resource reads](identity-unscoped.md). Policy checks
still control access. A valid unscoped identity's create request without a
project, for example, receives an ID alongside its `400`; this does not grant
that identity any new access. Handler validation and visibility
errors, mutations, and the injected network detail failure retain the
header. The [request journal](requests.md) records the response ID as `request_id`.

This scenario sends no incoming request ID. Incoming/global request-ID
propagation, missing or invalid authentication, public version discovery,
unknown routes and unsupported methods are outside its compatibility
claims. Native Neutron's request-ID middleware precedes authentication,
so its response coverage is broader than this bounded implementation.

## Source and verification

The baseline is Neutron `be191840c3d7a746ed33717b74fad1d57cbbbe6b`,
verified as the latest default-branch commit for this scenario. The
[default API pipeline] uses `oslo_middleware.RequestId`; its named
[API router] delegates networks, subnets, and ports to Pecan, after an
extensions filter that serves the other resources. The [Pecan application] installs context
and exception-translation hooks. Its [authentication context] checks the
user identity without requiring a project; the existing handlers and
policies decide access afterward. The [exception translation] produces
Neutron errors without adding a compute-named request-ID header.

The [dependency constraints] pin oslo.middleware 8.3.0, whose immutable
source is `a3f6844dc10d265bdd9643ffed59c0ef437ce887`. Its [response wrapper]
generates a local ID and adds `x-openstack-request-id`; [compatibility
headers] default to empty. The [UUID4 generator] is from oslo.context 6.6.0
at `43e577f6742ec36e15419235be347f74d32f0bea`.

Gophercloud tests check distinct IDs across a baseline read, injected
`503`, explicit retry and further reads, with unchanged network state.
Raw HTTP tests check one UUID4 header, no compute alias, resource and tag
reads, collection routes, extension and availability-zone reads, policy
and validation errors, scoped and unscoped visibility, network mutations,
and failure recovery. Focused API tests check factory injection after
accepted identity and before project-policy rejection. Run `go test ./...`
to execute these source-backed checks against SandStack. No reference
OpenStack deployment was run for this scenario.

[Gophercloud response parsing]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/service_client.go#L166-L179
[default API pipeline]: https://github.com/openstack/neutron/blob/be191840c3d7a746ed33717b74fad1d57cbbbe6b/etc/neutron/api-paste.ini#L7-L18
[API router]: https://github.com/openstack/neutron/blob/be191840c3d7a746ed33717b74fad1d57cbbbe6b/neutron/api/v2/router.py#L17-L28
[Pecan application]: https://github.com/openstack/neutron/blob/be191840c3d7a746ed33717b74fad1d57cbbbe6b/neutron/pecan_wsgi/app.py#L27-L47
[authentication context]: https://github.com/openstack/neutron/blob/be191840c3d7a746ed33717b74fad1d57cbbbe6b/neutron/auth.py#L28-L37
[exception translation]: https://github.com/openstack/neutron/blob/be191840c3d7a746ed33717b74fad1d57cbbbe6b/neutron/pecan_wsgi/hooks/translation.py#L27-L43
[dependency constraints]: https://github.com/openstack/requirements/blob/9df5a54ec1a9c0dce52031fdf4490b33c6ddd4ab/upper-constraints.txt#L289
[response wrapper]: https://github.com/openstack/oslo.middleware/blob/a3f6844dc10d265bdd9643ffed59c0ef437ce887/oslo_middleware/request_id.py#L62-L79
[compatibility headers]: https://github.com/openstack/oslo.middleware/blob/a3f6844dc10d265bdd9643ffed59c0ef437ce887/oslo_middleware/request_id.py#L48-L51
[UUID4 generator]: https://github.com/openstack/oslo.context/blob/43e577f6742ec36e15419235be347f74d32f0bea/oslo_context/context.py#L67-L69
