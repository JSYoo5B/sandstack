# Store policies and associate them with endpoints

Create, read, list, update, and delete Keystone policy blobs, and
associate them with endpoints, services, and service regions through
`OS-ENDPOINT-POLICY`, with an
[administrator token](identity.md#administrator-tokens). SandStack stores
the blobs and never enforces them, as Keystone does not. In Gophercloud
v2.15.0, use `openstack/identity/v3/policies`; endpoint policy associations
have no Gophercloud client.

| Request | Result |
| --- | --- |
| `GET /identity/v3/policies` | `200` with the policies, in creation order. |
| `POST /identity/v3/policies` | `201` with the created policy. |
| `GET /identity/v3/policies/{policy_id}` | `200` with the policy. |
| `PATCH /identity/v3/policies/{policy_id}` | `200` with the updated policy. |
| `DELETE /identity/v3/policies/{policy_id}` | `204`. |
| `GET /identity/v3/policies/{policy_id}/OS-ENDPOINT-POLICY/endpoints` | `200` with the endpoints the policy's associations select. |
| `GET`, `PUT`, `DELETE /identity/v3/policies/{policy_id}/OS-ENDPOINT-POLICY/endpoints/{endpoint_id}` | `204`: checks, sets, or removes an endpoint association. |
| `GET`, `PUT`, `DELETE /identity/v3/policies/{policy_id}/OS-ENDPOINT-POLICY/services/{service_id}` | `204`: checks, sets, or removes a service association. |
| `GET`, `PUT`, `DELETE /identity/v3/policies/{policy_id}/OS-ENDPOINT-POLICY/services/{service_id}/regions/{region_id}` | `204`: checks, sets, or removes a service and region association. |
| `GET /identity/v3/endpoints/{endpoint_id}/OS-ENDPOINT-POLICY/policy` | `200` with the policy that applies to the endpoint. |

Every `GET` route accepts `HEAD` too. The policy list applies `limit` as
described in [List limits](identity-catalog.md#list-limits).

## Policy

Reads admit the `admin` role or a system-scoped `reader`; changes require
the `admin` role. Every route checks the policy first, so a member
receives `403` with the route's action, such as
`You are not authorized to perform the requested action: identity:list_policies.`,
before any body validation or lookup. See the [Keystone policy routes],
[Keystone policy policy], and [Keystone policy association policy].

## Policies

`POST` takes `{"policy": {...}}` with required string `blob` and `type` (up
to 255 characters). Other fields are stored and returned as extra
attributes, with `:` and `-` in their names replaced by `_`; a given `id` is
replaced by 32 random hexadecimal digits. `PATCH` takes at least one field
and merges it into the stored policy; an `id` other than the path ID, even
`null`, returns `400` with `Cannot change policy ID`.

```json
{"policy": {
  "id": "<32 hex digits>",
  "type": "application/json",
  "blob": "{\"default\": \"\"}",
  "description": "rules",
  "links": {"self": "http://127.0.0.1:8080/identity/v3/policies/<policy_id>"}
}}
```

Keystone validates policy bodies with its older JSON Schema messages, after
the policy check, and SandStack reproduces them. For example, a body
without `blob` returns `400` with:

```text
'blob' is a required property

Failed validating 'required' in schema:
    {'type': 'object',
     'properties': {'blob': {'type': 'string'},
                    'type': {'type': 'string', 'maxLength': 255}},
     'required': ['blob', 'type'],
     'additionalProperties': True}

On instance:
    {'type': 't'}
```

A field error starts with `Invalid input for field 'blob': ` and names the
field's schema, such as `schema['properties']['blob']`. `GET
/identity/v3/policies` filters by `type`, exactly or with Keystone's
comparators. An unknown policy returns `404` with
`Could not find policy: {policy_id}.`.

## Endpoint policy associations

Association routes look up the policy, then the endpoint, or the service
and then the region, and return their `404` messages. `PUT` sets the
association for that endpoint, service, or service and region, replacing
the policy of an existing one. `GET` returns `404` with
`Could not find policy association.` unless this policy holds it. `DELETE`
returns `204` whether or not the association exists.

The policy endpoints list includes, for each association, the endpoint
itself, every endpoint of the service, or every endpoint of the service in
the region and its descendant regions. Its endpoints have no `region`
member, unlike `GET /identity/v3/endpoints`.

`GET /identity/v3/endpoints/{endpoint_id}/OS-ENDPOINT-POLICY/policy` looks
up the endpoint and returns the policy associated with it, else the policy
associated with its service in its region or the nearest ancestor region,
else the policy associated with its service. Without one it returns `404`
with `No policy is associated with endpoint {endpoint_id}.`. As in
Keystone, the policy's `self` link reads
`/identity/v3/endpoints/{policy_id}`.

Associations are not removed when their policy, endpoint, service, or
region is deleted. A stale endpoint association makes the policy endpoints
list return `404` for that endpoint, and a stale policy makes the endpoint
policy read return `404` for that policy, as in Keystone.

## Not implemented

- Changes send no notifications.

[Keystone policy routes]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/policy.py
[Keystone policy policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/policy.py
[Keystone policy association policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/policy_association.py
