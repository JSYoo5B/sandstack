# Identity sandbox

Use the Identity sandbox to test how a client reacts when a previously valid
token stops working. The normal path obtains a project-scoped token, uses it
to read the service catalog, and then repeats the request after SandStack
invalidates the issued tokens.

## Configuration

Start the server with the fixture variables shown in the
[README](../../README.md#run-the-sandbox). The server provides one
user and one project in the `Default` domain (`default`), with one member
role. The server defines the roles `keystone-manage bootstrap` creates:
`admin`, `manager`, `member`, `reader`, and `service`, where `admin` implies
`manager`, `manager` implies `member`, and `member` implies `reader`.
Fixture users are assigned only `member`, so project-scoped tokens list
`member` and `reader`. Use disposable credentials and a
separate admin token. Tokens expire after one hour and live in memory for
that server instance.

## Additional fixtures

Scenarios that cross a project boundary create more fixtures while the
server runs, with the administrator token. Each fixture is one user with the
`member` role on its own project in the `Default` domain, and so the
implied `reader` role. Fixtures have no other domains, roles, role
assignments, or project hierarchy. The decision is
recorded in [ADR 0012](../decisions/0012-runtime-fixture-identities.md).

### Manage fixtures at runtime

Create a fixture with the administrator token:

```sh
curl --fail -X POST \
  -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" \
  -H "Content-Type: application/json" \
  -d '{"fixture": {"username": "second-user", "password": "second-password", "project_name": "second-project"}}' \
  http://127.0.0.1:8080/_sandstack/identity/fixtures
```

The server returns `201` with the new user and project IDs:

```json
{"fixture": {
  "user_id": "5c0b6f1e2d3a4b8c9d7e6f5a4b3c2d1e",
  "username": "second-user",
  "project_id": "a1b2c3d4e5f60718293a4b5c6d7e8f90",
  "project_name": "second-project",
  "domain_id": "default"
}}
```

The request body needs exactly `username`, `password`, and `project_name`
inside `fixture`. The user name and project name must not be blank, the
password must not be empty or equal the admin token, and both names must
differ from every existing fixture, including the primary one. A malformed
body, a missing or unknown field, or a rejected value returns `400`. A user
name or project name already in use returns `409`. Each created fixture gets
new random IDs of 32 hexadecimal digits, including when it reuses the names
of a removed fixture.

`GET /_sandstack/identity/fixtures` lists every fixture as `fixtures`, with
the primary fixture first and the created ones in creation order. Passwords
are not returned.

`DELETE /_sandstack/identity/fixtures/{user_id}` removes a created fixture
and returns `204`. Its tokens stop working at once, its application
credentials and [EC2 credentials](identity-ec2-credentials.md) are deleted,
and it can no longer authenticate. Resources its
project created stay in their services without an owner that can sign in:
no token can scope to the removed project, and a fixture created later with
the same project name has a different project ID and does not see them.
The [sandbox reset](reset.md) removes them with the created fixtures.
The primary fixture cannot be removed and returns `409`. An unknown user ID
returns `404`. The user ID is decoded once, like the
[resource controls](resource-controls.md).

Missing, incorrect, or repeated `X-SandStack-Admin-Token` headers receive
`401` before any fixture changes. The reset removes every created fixture
and invalidates its tokens; only the primary fixture remains, so a scenario
that needs another project after a reset creates it again.

A fixture user authenticates unscoped or with its own project scope. Scoping to
another fixture's project with a correct password returns `401` with the
message `The request you have made requires authentication.`, which is the
error Keystone returns when it cannot mint a project-scoped token for a user
without a role on the project. See the [Keystone project scope check], the
[Keystone Unauthorized message], and the [Keystone error rendering]. Wrong
credentials and unknown projects keep the `401` described below.

The token's user, project, and roles name the authenticated fixture. The
roles are `member` and the `reader` role it implies, following the
[Keystone bootstrap implications] and the [Keystone effective roles]. Token
`issued_at` and `expires_at` are truncated to the second and written with
six zero fraction digits, such as `2026-12-04T03:47:11.000000Z`, as the
[Keystone token time format] does. Every Identity response carries
`Vary: X-Auth-Token`, as the [Keystone Vary hook] adds, and an
`X-Openstack-Request-Id` of `req-` followed by a UUID4, which the request
ID middleware in Keystone's pipeline adds. The
[request journal](requests.md) records it as `request_id`. The
Compute and Block Storage catalog endpoints end with the token's project ID,
as Keystone substitutes `$(project_id)s` in endpoint URLs. See the
[Keystone catalog substitution].

Services keep the primary project as the only project with seeded resources:

- Block Storage records the owning project on each volume, snapshot,
  backup, and transfer. Another project sees the shared volume types and
  availability zone and its own resources, and can create volumes,
  snapshots, backups, and transfers and accept transfers. The fixture
  volume returns `404` unless it is transferred to that project. See
  [Block Storage projects](volume.md#projects).
- Compute records the owning project on each server. Another project
  lists the public flavors and boots, operates, and deletes its own
  servers. It starts with no available network, so a server it boots
  without `networks` has no ports until it creates a network with a
  subnet. The fixture server returns `404`. Key pairs belong to the user
  and server groups to the project. See [Compute
  projects](compute.md#projects).
- Image records the owning project on each image. Another project can
  create, upload, update, and delete its own images and read the images
  other projects share with it. The fixture image is `private` and returns
  `404`. See [Image visibility across
  projects](image.md#image-visibility-across-projects) and [Image
  members](image-members.md).
- Networking records the owning project on each resource. Another project
  sees the external `public` network and its own resources and can create
  networks, subnets, ports, routers, and floating IPs. It gets its own
  `default` security group on first use. See [Discover the default security
  group](network-security.md#discover-the-default-security-group).

`SANDSTACK_LISTEN_ADDR` overrides the loopback listen address. Set
`SANDSTACK_PUBLIC_URL` to an externally reachable HTTP or HTTPS origin when
using a proxy or when the client-facing authority differs from the request
host. The catalog otherwise uses the request's host and HTTP scheme or TLS
state. `GET /_sandstack/health` and `GET /_sandstack/ready` return `204` when
the server is running.

## Supported operations

| Request | Behavior |
| --- | --- |
| `POST /identity/v3/auth/tokens` | Password, token proof, or application credential authentication for any fixture user. Success returns `201` and `X-Subject-Token`. Password and token proof support project scope or [unscoped discovery](identity-unscoped.md). Wrong passwords and another fixture's project return `401`. The `nocatalog` parameter omits the catalog. See [Token proof authentication](identity-token-auth.md). |
| `GET /identity/v3/auth/catalog` | Returns the public endpoints of the implemented services in `RegionOne` for a valid project-scoped `X-Auth-Token`, with project-specific endpoints for the token's project. Unscoped tokens receive `403`. Missing, expired, and invalidated tokens receive `401`. |
| `HEAD /identity/v3/auth/catalog` | Returns the catalog request status and headers with an empty body. |
| `GET /identity/v3/auth/projects` | Lists the projects the token's user has a role on, which is that fixture's own project. See [Project discovery](#project-discovery). |
| `GET /identity/v3/users/{user_id}/projects` | Lists the token user's own projects with the `domain_id`, `enabled`, and `name` filters. Any other user ID returns `403`. See [Project discovery](#project-discovery). |
| `GET /identity/v3/users/{user_id}` | Reads the token owner's user. Accepts `HEAD` too. See [User reads](identity-users.md). |
| `GET /identity/v3/auth/tokens` | Inspects a token belonging to the same user. `HEAD` validates it. See [Token inspection](identity-tokens.md). |
| `DELETE /identity/v3/auth/tokens` | Revokes a live token belonging to the same user. See [Token revocation](identity-tokens.md#revoke-one-token). |
| `POST /identity/v3/users/{user_id}/password` | Changes a fixture user's password with its original password as proof. See [Password changes](identity-passwords.md). |
| `GET /identity/v3/projects/{project_id}` | Returns the token's project. Any other project ID returns `403`. See [Project and domain reads](#project-and-domain-reads). |
| `GET /identity/v3/auth/domains` | Lists the domains the token's user has a role on, which is none for a fixture user. See [Project and domain reads](#project-and-domain-reads). |
| `GET /identity/v3/domains/{domain_id}` | Returns the `default` domain, which owns the token's project. Any other domain ID returns `403`. See [Project and domain reads](#project-and-domain-reads). |
| `/identity/v3/users/{user_id}/application_credentials` | Creates, lists, reads, and deletes the token user's application credentials. See [Application credentials](identity-application-credentials.md). |
| `/identity/v3/users/{user_id}/credentials/OS-EC2` | Creates, lists, reads, and deletes the token user's EC2 credentials. See [EC2 credentials](identity-ec2-credentials.md). |
| `/identity/v3/credentials` | Lists, reads, and deletes the token user's EC2 credentials as Identity credentials. See [Credentials](#credentials). |
| `GET /identity/v3/auth/system` | Lists the system scopes the token's user holds, which is none. See [Member reads](#member-reads). |
| `GET /identity/v3/regions` | Lists `RegionOne`, the region of every catalog endpoint, and reads it by ID. See [Member reads](#member-reads). |
| `GET /identity/v3/users/{user_id}/groups` | Lists the token user's groups, which is none. See [Member reads](#member-reads). |
| `GET /identity/v3/projects/{project_id}/tags` | Lists the token project's tags, which is none. See [Member reads](#member-reads). |
| Administrative reads | Return `403` for every fixture user. See [Administrative operations](#administrative-operations). |
| `POST /_sandstack/identity/invalidate-tokens` | Requires `X-SandStack-Admin-Token`. Invalidates all tokens issued by that server, for every fixture, and returns `204`. Application credentials remain. Fresh authentication issues a usable token. |
| `/_sandstack/identity/fixtures` | Requires `X-SandStack-Admin-Token`. `POST` creates a fixture, `GET` lists fixtures, and `DELETE` with a user ID removes a created fixture. See [Manage fixtures at runtime](#manage-fixtures-at-runtime). |
| `POST /_sandstack/identity/invalidate-token` | Requires `X-SandStack-Admin-Token` and one nonempty `X-Subject-Token` header. Invalidates the selected token and returns `204`, including when the token is already absent. |

Use a versioned Identity URL. Each fixture has membership in its own project.
Use [unscoped discovery](identity-unscoped.md) to find that project before
requesting its scope.

After a successful catalog read, invalidate the sandbox's tokens to exercise
the client's recovery path.

```sh
curl --fail -X POST \
  -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" \
  http://127.0.0.1:8080/_sandstack/identity/invalidate-tokens
```

To exercise one client's recovery while keeping another session active, pass
the selected client's current token as `X-Subject-Token`.

```sh
curl --fail -X POST \
  -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" \
  -H "X-Subject-Token: ${SUBJECT_TOKEN}" \
  http://127.0.0.1:8080/_sandstack/identity/invalidate-token
```

Gophercloud clients with `AllowReauth` enabled obtain a fresh token and retry
the catalog request after receiving `401`. The other session keeps its
original token. See [Gophercloud's request handling].

## Project discovery

A client can discover the projects it may scope to with
`GET /identity/v3/auth/projects` or
`GET /identity/v3/users/{user_id}/projects`. Both accept `HEAD`. Each
fixture user has the `member` role on exactly one project, so both lists
contain only the token user's own project:

```json
{
  "projects": [{
    "id": "b61cd510a075482f8b00e527107a6496",
    "name": "fixture-project",
    "domain_id": "default",
    "description": "",
    "enabled": true,
    "parent_id": "default",
    "is_domain": false,
    "tags": [],
    "options": {},
    "links": {"self": "http://127.0.0.1:8080/identity/v3/projects/b61cd510a075482f8b00e527107a6496"}
  }],
  "links": {
    "self": "http://127.0.0.1:8080/identity/v3/auth/projects",
    "previous": null,
    "next": null
  }
}
```

The fields follow the [Keystone project model] with the defaults Keystone
applies when it [creates a project]: an empty description, enabled, not a
domain, and the `default` domain as the parent of a top-level project. Each
project links to `/identity/v3/projects/{project_id}`, and the collection
links to the request URL, including its query string, as in the [Keystone
collection wrapper] and [Keystone URL helpers]. The linked project resource
is described in [Project and domain reads](#project-and-domain-reads).

Upstream, `/v3/auth/projects` has an empty policy and lists the projects of
the token's user, from user and group role assignments, whatever the token's
scope. See the [Keystone auth projects handler] and the [Keystone auth
policy]. Each SandStack fixture user has one project and no groups, so
the list is the token user's fixture project with either a scoped or
unscoped token.

`/v3/users/{user_id}/projects` follows the [Keystone user projects handler]
and the `identity:list_user_projects` rule in the [Keystone project policy].
The rule allows an administrator, a system reader, a domain reader of the
user's domain, or the user itself. A fixture token holds the `member` role
on a project scope, so only the token's own user ID passes. Keystone builds
the policy target before it looks up the user and leaves the target empty
when the user does not exist, as in the [Keystone user target builder]. An
unknown user ID therefore fails the same policy check as another fixture's
user ID. Both return `403` with the [Keystone ForbiddenAction message]:

```json
{"error": {
  "code": 403,
  "title": "Forbidden",
  "message": "You are not authorized to perform the requested action: identity:list_user_projects."
}}
```

The user ID in `/users/{user_id}/projects` is decoded once. Escaping an
unreserved character addresses the same user; double-escaped or foreign
user IDs receive `403`. An unscoped token may list its own user's projects.
Project links use the stored ID, and the collection self link uses the
decoded request path and original query string.

The user projects list accepts the exact `domain_id`, `enabled`, and `name`
filters. Repeated parameters must all match. `enabled` treats `0`, `f`,
`false`, `n`, `no`, and `off`, ignoring case and surrounding spaces, as
false and any other value as true, as the [Keystone filter matching] and
[Keystone boolean parsing] do. Fixture projects are always enabled.
SandStack ignores inexact filters such as `name__contains` and other query
parameters. `/v3/auth/projects` takes no filters upstream and ignores the
query string.

Missing, expired, and invalidated tokens receive `401` with the body used by
the other Identity endpoints. Gophercloud clients use
`projects.ListAvailable` and `users.ListProjects`.

User-project path handling, policy, and links were verified at Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249`, the latest upstream commit at
verification. Unchanged authentication-project discovery retains its
recorded source pin.

[Keystone auth projects handler]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/auth.py#L119-L150
[Keystone auth policy]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/auth.py#L27-L37
[Keystone user projects handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L385-L401
[Keystone user target builder]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L152-L168
[Keystone project policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/project.py#L177-L184
[Keystone ForbiddenAction message]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/exception.py#L387-L398
[Keystone project model]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/backends/sql_model.py#L22-L67
[creates a project]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/core.py#L229-L242
[Keystone collection wrapper]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L701-L785
[Keystone URL helpers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L1109-L1139
[Keystone filter matching]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L787-L850
[Keystone boolean parsing]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/utils.py#L122-L131

## Project and domain reads

`GET /identity/v3/projects/{project_id}` returns the token's project with the
fields of [Project discovery](#project-discovery):

```json
{"project": {
  "id": "b61cd510a075482f8b00e527107a6496",
  "name": "fixture-project",
  "domain_id": "default",
  "description": "",
  "enabled": true,
  "parent_id": "default",
  "is_domain": false,
  "tags": [],
  "options": {},
  "links": {"self": "http://127.0.0.1:8080/identity/v3/projects/b61cd510a075482f8b00e527107a6496"}
}}
```

The [Keystone project handler] enforces `identity:get_project` before it
looks up the project. The [Keystone project target builder] leaves the target
empty when the project does not exist. The [Keystone get project policy]
allows an administrator, a system reader, a reader of a domain-scoped token
for the project's domain, or a token scoped to the project. A fixture token is
scoped to its own project, so another fixture's project and an unknown project
ID both fail the policy and return `403` with the `identity:get_project`
action in the [Keystone ForbiddenAction message].

`GET /identity/v3/auth/domains` lists the domains the token's user or groups
have a role on, as in the [Keystone auth domains handler]. Its
`identity:get_auth_domains` rule is empty, as in the [Keystone auth domains
policy]. Fixture users have only a project role and no groups, so the list is
empty:

```json
{
  "domains": [],
  "links": {
    "self": "http://127.0.0.1:8080/identity/v3/auth/domains",
    "previous": null,
    "next": null
  }
}
```

`GET /identity/v3/domains/{domain_id}` follows the [Keystone domain handler]
and the [Keystone domain target builder], which also enforce the policy before
the lookup. The [Keystone get domain policy] allows a project-scoped token for
the domain that owns its project. Every fixture project belongs to the
`default` domain, which the token can read. Other domain IDs return `403`
with the `identity:get_domain` action. The body has the fields Keystone
[keeps for a domain], with the name and description Keystone gives the
[bootstrapped default domain]:

```json
{"domain": {
  "id": "default",
  "name": "Default",
  "description": "The default domain",
  "enabled": true,
  "tags": [],
  "options": {},
  "links": {"self": "http://127.0.0.1:8080/identity/v3/domains/default"}
}}
```

Project and domain IDs in their resource URLs are decoded once. Escaped
unreserved characters address the same resource; double-escaped IDs fail
the policy with `403`. An unscoped token cannot read project or domain
detail and receives `403`.

All three accept `HEAD`. Missing, expired, and invalidated tokens receive
`401` with the body used by the other Identity endpoints. Gophercloud clients
use `projects.Get`, `domains.ListAvailable`, and `domains.Get`.

Project and domain detail paths and policies were verified at Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249`. Unchanged authentication-domain
discovery retains its recorded source pin.

[Keystone project handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/projects.py#L105-L118
[Keystone project target builder]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/projects.py#L36-L47
[Keystone get project policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/project.py#L160-L168
[Keystone auth domains handler]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/auth.py#L153-L184
[Keystone auth domains policy]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/auth.py#L38-L48
[Keystone domain handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/domains.py#L87-L99
[Keystone domain target builder]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/domains.py#L36-L47
[Keystone get domain policy]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/domain.py#L64-L74
[keeps for a domain]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/resource/core.py#L831-L858
[bootstrapped default domain]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/cmd/bootstrap.py#L81-L87

## Scopes fixture users do not hold

Keystone accepts project, domain, system, and trust scopes. Fixture users
hold only a project role, so after the password or proof token is accepted a
domain scope (by ID or name), the system scope, or a trust scope returns
`401` with `The request you have made requires authentication.`, the same
response as another fixture's project. The scope shape is checked first:

| Scope | Response |
| --- | --- |
| `{}`, an unknown key, or two keys | `400` with `Expecting to find system, project, domain, OS-TRUST:trust or unscoped in scope.` and Keystone's validation suffix. |
| `{"project":{}}` or `{"domain":{}}` | `400` with `Invalid input for field scope/project: id or name must be present.` or the `scope/domain` equivalent. |
| `{"OS-TRUST:trust":{}}` | `400` with `Expecting to find trust_id in trust.` and Keystone's validation suffix. |

Application credentials cannot request any scope and return `401` with
`Error authenticating with application credential: Application credentials
cannot request a scope.` and an empty `identity` object, as Keystone does.
Every other Identity `401` uses `The request you have made requires
authentication.`, and the unscoped catalog `403` uses `You are not
authorized to perform the requested action.`: Keystone replaces the detail
of its security errors with these messages unless `insecure_debug` is set.
See the [Keystone security errors].

## Member reads

Keystone's default policy lets a project member read these resources about
itself. They accept `HEAD`, and missing, expired, and invalidated tokens
receive `401`.

- `GET /identity/v3/auth/system` returns `{"system": [], "links": {"self": ...}}`.
- `GET /identity/v3/regions` returns `RegionOne` with an empty description,
  `parent_region_id: null`, and a self link, inside the collection links
  used by project discovery. `GET /identity/v3/regions/RegionOne` returns it
  as `region`; any other region ID returns `404` with
  `Could not find region: {region_id}.`.
- `GET /identity/v3/users/{user_id}/groups` returns an empty `groups` list for
  the token's user. Another or unknown user ID returns `403` with the
  `identity:list_groups_for_user` action.
- `GET /identity/v3/projects/{project_id}/tags` returns
  `{"links": {"self": "<identity v3 URL>"}, "tags": []}` for the token's
  project. Another or unknown project ID returns `403` with the
  `identity:list_project_tags` action.

Gophercloud clients use `regions.List`, `regions.Get`, `users.ListGroups`, and
`projects.ListTags`.

## Credentials

Keystone stores an EC2 credential as an Identity credential of type `ec2`
whose ID is the SHA-256 hex digest of the access key, and whose `blob` is the
JSON string `{"access": "...", "secret": "...", "trust_id": null}`. SandStack
exposes the [EC2 credentials](identity-ec2-credentials.md) of the token's user
the same way:

- `GET /identity/v3/credentials` lists them with `id`, `user_id`,
  `project_id`, `type`, `blob`, and a self link. The exact `user_id` and
  `type` filters apply. Other users' credentials are never listed, and a
  token from an application credential lists none.
- `GET /identity/v3/credentials/{credential_id}` reads one.
  `DELETE` removes it and the EC2 credential with it, returning `204`.
  Another user's credential and an unknown ID return `403` with the
  `identity:get_credential` or `identity:delete_credential` action, because
  Keystone checks ownership before existence.

Creating and updating other credential types is not implemented. Gophercloud
clients use `credentials.List`, `credentials.Get`, and `credentials.Delete`.

## Administrative operations

Keystone's default policy reserves listing roles, role inference rules, role
assignments, domains, projects, users, groups, services, endpoints, and
policies, reading a role, group, service, or endpoint, and creating a project
for administrators and readers with system scope. No fixture user holds
such a role, so these requests return `403` with the action in the
[Keystone ForbiddenAction message], such as
`You are not authorized to perform the requested action: identity:list_roles.`.
`GET /identity/v3/roles/{role_id}` returns `404` with
`Could not find role: {role_id}.` for an ID that no bootstrap role has, as
Keystone looks the role up before the policy check. Without a valid token
these requests return `401`. Other administrative operations are not routed.

[Keystone security errors]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/exception.py#L254-L317

## Verification

### Reference run

The `identity-token-catalog`, `identity-application-credentials`,
`identity-ec2-credentials`, `identity-errors`, `identity-token-scopes`,
`identity-member-policy`, and `identity-credentials` scenarios in the
[conformance harness](../contributing/conformance.md) were run against
DevStack `42fbe375` with Keystone `f6ee80e1` (Fernet tokens, uWSGI under
`/identity`) on 2026-12-04, using the `demo` and `alt_demo` member
identities. They cover password and application credential token issuance,
the catalog, token inspection, validation, and revocation, user, project,
and membership reads, application and EC2 credential lifecycles, and the
`401`, `403`, `404`, and `409` refusals. After the fixes recorded here no
unallowed difference remained. The allowed differences are DevStack's
extra catalog entries (Placement, `nova_legacy`), its extra `anotherrole`
role and `invisible_to_admin` project for `demo`, and the `email` it sets
on the `demo` user. Observations used for the expectations:

- Every response, including `401` and `404` errors and `HEAD`, has
  `Vary: X-Auth-Token` and one `x-openstack-request-id: req-<uuid>`.
- `issued_at` and `expires_at` end in `.000000Z`. An application
  credential token's `expires_at` is the credential expiry truncated to the
  second.
- A `member` token lists `member` and `reader`. A credential created with
  `member` lists both roles, one created with `reader` lists only `reader`,
  and its token lists only `reader`.
- A wrong password and a foreign project scope return `401` with
  `The request you have made requires authentication.` A revoked subject
  token returns `404` with `Failed to validate token`.
- Domain (by ID or name), system, and trust scopes for `demo`, by password
  or by token proof, return `401` with the same message. `{}`, two scope
  keys, an empty project or domain selector, and a trust without an ID return
  `400` with the messages listed above.
- An unscoped token reads its user, lists projects, `auth/domains`, and
  `auth/system`, and receives `403` for its project and the catalog. A token
  rescoped from it lists `methods` as `token`, `password` on issue and on
  inspection with `nocatalog` and `allow_expired`.
- `demo` lists `RegionOne`, its empty groups, and its project's empty tags,
  and receives `403` for `alt_demo`'s groups and tags. Listing roles, role
  assignments, role inferences, domains, projects, users, groups, services,
  endpoints, and policies, reading a held role, group, or service, and
  creating a project return `403` with the policy action. An unknown role ID
  returns `404`.
- Keystone's bootstrap created `admin`, `manager`, `member`, `reader`, and
  `service`, with `admin` implying `manager`, `manager` implying `member`,
  and `member` implying `reader`. An application credential naming
  `admin`, `manager`, or `service` returns `400`, and an undefined role name
  `404`.
- An EC2 credential appears in `GET /v3/credentials` with the SHA-256 of its
  access key as ID and the blob shown above. `alt_demo` lists none and
  receives `403` reading or deleting it, as for an unknown ID. Deleting it
  through `/v3/credentials` removes the EC2 credential.

Encoded discovery-path tests compare SDK user-project lists and project
and domain detail for both fixtures with their canonical reads. Raw
GET/HEAD checks cover authentication, project scope, single decoding,
canonical resource links, and literal list filters. These checks run against
SandStack using the source pins above; no reference OpenStack deployment
was run for this scenario.

Run `go test ./...` to exercise the assembled server with raw HTTP and
Gophercloud v2.15.0. The client scenario authenticates, selects the catalog
endpoint, observes the failure after invalidation, and authenticates again.
The scoped control check also exercises automatic reauthentication and verifies
that the other client's original token still works. A second Gophercloud
client authenticates as a fixture created through the control and receives a
distinct token, project, and catalog, an empty view of the primary project's
resources, and its own application credentials. Another Gophercloud client
authenticates as a created fixture, lists its project through
`projects.ListAvailable`, receives a catalog for that project, and creates a
volume the primary project cannot read. After the control removes the
fixture, the client's token receives `401` and authentication fails. Raw
HTTP tests check the control's `201`, `204`, `400`, `401`, `404`, and `409`
responses, the list body, single decoding of the user ID, the refusal to
remove the primary fixture, and that reset removes created fixtures. Each fixture lists only its own project
through `projects.ListAvailable` and `users.ListProjects`, and the primary
client is refused the second user's project list. Each fixture reads its own
project, an empty domain scope list, and the `default` domain through
`projects.Get`, `domains.ListAvailable`, and `domains.Get`, and is refused
the other fixture's project. Raw HTTP tests check the
project list bodies, filters, and the `401` and `403` bodies, and the project,
domain list, and domain bodies with their `401` and `403` bodies. Raw HTTP tests check the additional
fixture's token body and the `401` body and `WWW-Authenticate` header for
each cross-project scope. Application tests check authentication by ID and
by name, the cross-project refusal, credential ownership, project discovery
and its filters, project and domain reads, and token invalidation across fixtures. The wire checks use the
[Identity v3 API reference] and the
[Keystone catalog handler] as sources. The catalog flow follows the
[Keystone default policy] for project-scoped tokens. The Keystone links are
pinned to commit `ffeba71ada0492f95c0e370b65d324005130000b`, the latest
`openstack/keystone` commit when additional fixtures were added.

[Identity v3 API reference]: https://docs.openstack.org/api-ref/identity/v3/
[Keystone catalog handler]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/api/auth.py#L236-L259
[Keystone default policy]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/common/policies/auth.py#L17-L26
[Keystone project scope check]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/models/token_model.py#L543-L550
[Keystone Unauthorized message]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/exception.py#L298-L317
[Keystone error rendering]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/server/flask/application.py#L150-L172
[Keystone catalog substitution]: https://github.com/openstack/keystone/blob/ffeba71ada0492f95c0e370b65d324005130000b/keystone/catalog/backends/sql.py#L276-L325
[Gophercloud's request handling]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/provider_client.go
[Keystone bootstrap implications]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/cmd/bootstrap.py#L182-L199
[Keystone effective roles]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/assignment/core.py#L701-L750
[Keystone token time format]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/utils.py#L317-L358
[Keystone Vary hook]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/application.py#L106-L110
