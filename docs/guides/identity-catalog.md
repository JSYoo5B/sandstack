# Manage services and endpoints

Create, read, list, update, and delete Keystone services and endpoints with
an [administrator token](identity.md#administrator-tokens). The token
catalog and `GET /identity/v3/auth/catalog` are built from the stored
services and endpoints, so a created endpoint appears in the next token or
catalog read. In Gophercloud v2.15.0, use
`openstack/identity/v3/services`, `openstack/identity/v3/endpoints`, and
`openstack/identity/v3/catalog`.

| Request | Result |
| --- | --- |
| `GET /identity/v3/services` | `200` with the services, in creation order. Accepts `HEAD` too. |
| `POST /identity/v3/services` | `201` with the created service. |
| `GET /identity/v3/services/{service_id}` | `200` with the service. Accepts `HEAD` too. |
| `PATCH /identity/v3/services/{service_id}` | `200` with the updated service. |
| `DELETE /identity/v3/services/{service_id}` | `204` after deleting the service and its endpoints. |
| `GET /identity/v3/endpoints` | `200` with the endpoints, in creation order. Accepts `HEAD` too. |
| `POST /identity/v3/endpoints` | `201` with the created endpoint. |
| `GET /identity/v3/endpoints/{endpoint_id}` | `200` with the endpoint. Accepts `HEAD` too. |
| `PATCH /identity/v3/endpoints/{endpoint_id}` | `200` with the updated endpoint. |
| `DELETE /identity/v3/endpoints/{endpoint_id}` | `204`. |

## Policy

Reads (`identity:list_services`, `identity:get_service`,
`identity:list_endpoints`, `identity:get_endpoint`) admit the `admin` role
or a system-scoped `reader`. Writes require the `admin` role. Every route
checks the policy before it looks up the resource, so a member receives
`403` for an unknown ID and an administrator receives `404` with
`Could not find service: {service_id}.` or
`Could not find endpoint: {endpoint_id}.`. Request bodies are validated
before the policy. See the [Keystone service routes], [Keystone endpoint
routes], [Keystone service policy], and [Keystone endpoint policy].

## Bootstrap entries

The [bootstrap](identity.md#bootstrap) stores a service and one `public`
endpoint in `RegionOne` for Identity, Compute, Networking, Image, and Block
Storage, with fixed IDs. Identity also has an `internal` endpoint with the
same path, because [auth_token looks there by
default](identity-tokens.md#services-that-validate-tokens). Their URLs are kept as paths and joined to
`SANDSTACK_PUBLIC_URL` or the request's scheme and host whenever they are
returned, so they follow the address a client uses. The Compute and Block
Storage endpoints keep Keystone's `$(project_id)s` template:

```json
{"endpoint": {
  "id": "8adbd297bb4a4551a7fe5676a5fece03",
  "interface": "public",
  "region": "RegionOne",
  "region_id": "RegionOne",
  "service_id": "f1746a2a9de3473aa728b42dd5da3c7d",
  "url": "http://127.0.0.1:8080/compute/v2.1/$(project_id)s",
  "enabled": true,
  "links": {"self": "http://127.0.0.1:8080/identity/v3/endpoints/8adbd297bb4a4551a7fe5676a5fece03"}
}}
```

Setting `url` on a bootstrap endpoint stores the new URL literally, like
any endpoint created through the API. Changing or deleting a bootstrap
entry changes the catalog only; the SandStack service keeps serving at its
path. A [sandbox reset](reset.md) restores the bootstrap entries.

## Services

`POST` takes `{"service": {...}}` with a required `type` (1 to 255
characters) and optional `name` (1 to 255 characters) and `enabled`
(a JSON boolean). Any other field, such as `description`, is stored and
returned as an extra attribute, with `:` and `-` in its name replaced by
`_`. Defaults are `enabled: true` and `name: ""`. A body without `service`
returns `500`, as Keystone fails on it.

```json
{"service": {
  "id": "<32 hex digits>",
  "type": "object-store",
  "name": "swift",
  "enabled": true,
  "description": "Object storage",
  "links": {"self": "http://127.0.0.1:8080/identity/v3/services/<service_id>"}
}}
```

`PATCH` takes at least one field; an `id` other than the path ID returns
`400` with `Cannot change ID`. `GET /identity/v3/services` filters by
`type` and `name`, exactly or with the `__contains`, `__startswith`, and
`__endswith` comparators and their case-insensitive `__i` forms. Other
query parameters are ignored. Deleting a service deletes its endpoints.

## Endpoints

`POST` takes `{"endpoint": {...}}` with required `interface` (`admin`,
`internal`, or `public`), `service_id`, and `url` (up to 225 characters,
starting with a scheme), and optional `region_id`, `region`, `enabled`,
`name`, and `description`. Other fields are stored as extra attributes. A
given `id` is ignored; the endpoint gets 32 random hexadecimal digits. The
checks run in Keystone's order:

1. A URL substitution of a key other than `tenant_id`, `project_id`,
   `user_id`, `compute_host`, or `public_endpoint`, or a malformed `%`
   sequence, returns `400` with
   `Cannot create an endpoint with an invalid URL: {url}.`
2. `region` without `region_id` becomes `region_id`, and a region of that
   ID is created when it does not exist, as Gophercloud's `Region` option
   relies on. An empty `region` creates a region with an empty ID.
3. An unknown `region_id` or `service_id` returns `400` with
   `Expecting to find endpoint region_id in region table.` or
   `Expecting to find endpoint service_id in service table.`, followed by
   the client error sentence.

Responses add `region`, equal to `region_id`. `PATCH` applies the same
region and service checks before it looks up the endpoint, and does not
check the URL. `GET /identity/v3/endpoints` filters by `interface`,
`service_id`, and `region_id`; an `interface` outside the enumeration
returns `400`.

## Catalog

A token or catalog read lists each enabled service with `id`, `type`,
`name`, and its enabled endpoints. Each endpoint has `id`, `interface`,
`region`, `region_id`, `url`, and its extra attributes. URLs substitute
`$(project_id)s` and `$(tenant_id)s` with the token's project and
`$(user_id)s` with its user. `$(public_endpoint)s` becomes `None`, the default
of Keystone's `[DEFAULT] public_endpoint`. The Python conversions `s`, `r`, and
`a` work with flags, a width, and a precision, so `$(project_id).8s` gives the
first eight characters; numeric conversions make the URL malformed. A domain- or system-scoped token has no
project, so endpoints that need one are left out while their service stays
listed. An endpoint whose URL cannot be substituted, such as one updated to
`$(compute_host)s`, is left out. Keystone logs these cases and builds the
rest of the catalog. A project with associated endpoints receives only
those; see [Endpoint filtering](identity-endpoint-filter.md). See the
[Keystone catalog builder] and the [Keystone URL formatter].

## Services that call SandStack

An OpenStack service outside SandStack finds the bootstrap entries with its
default interface, service type, and service name. [Nova][Nova adapter
defaults] and [Ironic][Ironic adapter defaults] try `internal` and then
`public`. The Nova client of [Cinder][Cinder Nova options], the Nova and
Placement clients of [Neutron][Neutron client options], and the clients of
Octavia and Designate use `public`. `volumev3`, which Nova looks for, is an
alias of `block-storage`, and `image:glance:publicURL`, which [Cinder looks
for][Cinder Image options], matches the bootstrap names.

As with any Keystone, configure these yourself:

- Credentials of a service user in each section that names another service,
  such as `[neutron]` and `[placement]` in `nova.conf`. Give the user the roles
  that the calls need: the [external events](compute-external-events.md) that
  Neutron, Cinder, and Ironic send to Compute need `service` or `admin`.
- An endpoint of your own when an option asks for `internal` or `admin` only.
  Except for Identity, the bootstrap services have only a `public` endpoint, and
  a lookup without a match fails in the client.
- `[service_user] send_service_user_token`, `False` by default in
  [Nova][Nova service user], for calls that outlast the user's token.

[Nova adapter defaults]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conf/utils.py#L45-L51
[Ironic adapter defaults]: https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/keystone.py#L168-L185
[Cinder Nova options]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/compute/nova.py#L35-L48
[Cinder Image options]: https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/image/glance.py#L74-L79
[Neutron client options]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/common.py#L241-L276
[Nova service user]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conf/service_token.py#L28-L45

## List limits

Service, endpoint, [role](identity-roles.md), [policy](identity-policies.md),
and [credential](identity-credentials.md) lists accept `limit`, capped at
1000, and ignore `marker`, as their [drivers and controllers][Keystone list limits]
do. A list cut to `limit` adds `"truncated": true` and a `links.next` with
`marker` and `limit`. Because the marker is ignored, following that link returns
the same page again, so a client that follows `next` links must not send a
`limit` smaller than the collection. A cut page with no entries has no
`links.next`. A `limit` that is not an integer returns `500`.

### Negative limits

Keystone accepts any integer and passes a negative one on, so the result
depends on who applies it. See [Keystone limit hints], [Keystone SQL
limits], and [Keystone list limits].

| Lists | Result |
| --- | --- |
| Users and groups without filters, `limit=-1` | All but the last entry, marked truncated, with a `links.next` |
| Services, endpoints, credentials, registered limits, and limits without filters, `limit=-1` | An empty list marked truncated |
| Policies and a user's projects, any negative `limit` | That many entries dropped from the end, marked truncated |
| Other limited lists, filtered lists above, and other negative values | `500` |

The `500` cases are the ones where Keystone sends a negative `LIMIT` to the
database, which MySQL and PostgreSQL refuse. A domain token filters the user
list, and a project token filters the limit list, so both return `500` there.

Lists are cut after their filters, except `GET /credentials`: it cuts the
stored rows matching `user_id` and `type` and then drops those the caller may
not read, so a page can be short or empty while marked truncated. With a
case-sensitive `user_id__` or `type__` filter it is cut last. Endpoint
group and region lists reject `limit` with `400`.

## Not implemented

- A conversion without a key, such as `%s`, and a width above 65,536 make the
  URL malformed. Keystone accepts them; the first puts the representation of an
  internal object in the URL.
- Exact filters compare case-sensitively; a MySQL-backed Keystone may
  compare `type` case-insensitively.
- Catalog changes send no notifications.

[Keystone list limits]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L972-L1004
[Keystone service routes]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/services.py
[Keystone endpoint routes]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/endpoints.py
[Keystone service policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/service.py
[Keystone endpoint policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/endpoint.py
[Keystone catalog builder]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/catalog/backends/sql.py
[Keystone URL formatter]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/utils.py#L418-L481
[Keystone limit hints]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/driver_hints.py#L40-L69
[Keystone SQL limits]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/sql/core.py#L474-L493
