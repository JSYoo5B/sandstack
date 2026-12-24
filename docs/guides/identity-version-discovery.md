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
These are direct responses, without trailing-slash redirects. Every other
Identity path also drops its trailing slashes before routing and before
[access rules](identity-application-credentials.md#enforcement-by-the-services)
are matched, as [Keystone's URL normalization] does.

[Keystone's URL normalization]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/server/flask/request_processing/middleware/url_normalize.py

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

## JSON Home

When the `Accept` header prefers `application/json-home`, all four
discovery paths return `200` with `Content-Type: application/json-home`
and a `resources` object keyed by relation URL. Each resource has an
`href`, or an `href-template` with `href-vars` naming its parameter
relations. Experimental resources carry `hints.status`. Versioned paths
use hrefs relative to `/v3`, such as `/auth/tokens`. Unversioned paths
prefix them with `/v3` and send no `Location`. Neither form includes the
deployment's `/identity` prefix, which matches Keystone behind a path
prefix.

Negotiation follows Keystone's [media type selection][mime], which uses
Werkzeug's best-match rules to choose between `application/json` and
`application/json-home`. A missing or unmatched `Accept` header, a tie in
quality and specificity, or a wildcard such as `*/*` selects standard JSON.
JSON Home wins only with a higher quality or a more specific match, for
example `application/json-home, application/json;q=0.5`.

The document lists the relations in Keystone's [expected JSON Home
resources][json-home] that SandStack serves. It omits relations for the
SAML2 and WebSSO authentication routes, which only refuse requests, and for
the federated `identity_providers/{idp_id}/protocols/{protocol_id}/auth`
route, which SandStack does not serve. Resource
order is not part of the contract.

## Verification

Real Gophercloud authentication through unversioned endpoints is followed
by project and catalog reads and compared with the explicit v3 flow. Raw
HTTP checks cover metadata, self links, Location, public origin, methods,
unauthenticated access, body-check ordering, and JSON Home negotiation.
Unit tests check that every advertised JSON Home href matches a registered
route. The conformance scenario is `identity-version-discovery`.

Expectations follow the [native discovery blueprint][discovery] and
[URL normalization][normalization]. These checks run against SandStack;
comparing two SandStack targets does not establish agreement with a
reference OpenStack deployment.

[discovery]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/discovery.py
[normalization]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/request_processing/middleware/url_normalize.py
[mime]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/discovery.py#L42-L54
[json-home]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/tests/unit/test_versions.py#L179-L792
