# Identity version discovery

[Identity sandbox](identity.md)

Gophercloud v2.15.0 can authenticate using an unversioned Identity endpoint
such as `http://127.0.0.1:8080/identity`. It first reads the version list,
selects the stable v3 self link, then sends the normal authentication
request. Explicit `/identity/v3` endpoints remain supported.

## Default JSON documents

`GET /identity` and `GET /identity/` return `300 Multiple Choices` with
`versions.values` containing the supported v3 version. `Location` points
to the same version's self link. `GET /identity/v3` and
`GET /identity/v3/` return `200` with that record in a `version` member.
These are direct responses, without trailing-slash redirects.

The metadata follows Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249`:

- `id`: `v3.14`
- `status`: `stable`
- `updated`: `2020-04-07T00:00:00Z`
- A `self` link ending in `/identity/v3/`, using the request origin or
  configured public origin.
- The JSON media type and `application/vnd.openstack.identity-v3+json`
  vendor media type.

Discovery does not require authentication and ignores an invalid
`X-Auth-Token`. HEAD preserves the corresponding GET status and headers
with no body. OPTIONS returns `200`, an empty HTML response, and an Allow
set containing GET, HEAD, and OPTIONS. Other methods return `405` with
Keystone's default HTML method error and that Allow set.

The common [JSON precheck](identity.md#request-bodies) runs before discovery
and method handling. It also applies to unknown paths under `/identity/`;
paths outside that service boundary retain their own handling.

This unit serves standard JSON discovery. The JSON Home relationship graph
and its Accept negotiation are not implemented: requests that prefer
`application/json-home` still receive standard JSON. No JSON Home
compatibility is claimed.

## Verification

Real Gophercloud authentication through unversioned endpoints is followed
by project and catalog reads and compared with the explicit v3 flow. Raw
HTTP checks cover metadata, self links, Location, public origin, methods,
unauthenticated access, and body-check ordering. The conformance scenario
is `identity-version-discovery`.

Expectations follow the [native discovery blueprint][discovery] and
[URL normalization][normalization]. These checks run against SandStack;
comparing two SandStack targets does not establish agreement with a
reference OpenStack deployment.

[discovery]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/discovery.py
[normalization]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/request_processing/middleware/url_normalize.py
