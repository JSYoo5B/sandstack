# Identity sandbox

Use the Identity sandbox to test how a client reacts when a previously valid
token stops working. The normal path obtains a project-scoped token, uses it
to read the service catalog, and then repeats the request after SandStack
invalidates the issued tokens.

## Configuration

Start the server with the fixture variables shown in the
[README](../../README.md#run-the-sandbox). Use disposable credentials and a
separate admin token. Tokens expire after one hour and live in memory for
that server instance.

Get a project token with the fixture password. The response carries it in
`X-Subject-Token`:

```sh
TOKEN=$(curl --fail -s -D - -o /dev/null -X POST -H "Content-Type: application/json" \
  -d '{"auth": {
    "identity": {"methods": ["password"], "password": {"user": {
      "name": "fixture-user", "domain": {"id": "default"}, "password": "fixture-password"}}},
    "scope": {"project": {"name": "fixture-project", "domain": {"id": "default"}}}}}' \
  http://127.0.0.1:8080/identity/v3/auth/tokens |
  awk 'tolower($1) == "x-subject-token:" {print $2}' | tr -d '\r')
curl --fail -H "X-Auth-Token: $TOKEN" http://127.0.0.1:8080/identity/v3/auth/catalog
```

## First steps

With the [`openstack` CLI set up](../../README.md#use-the-openstack-cli)
as the administrator, create a project and a user who may use it:

```sh
openstack project create demo
openstack user create --password demo-password demo
openstack role add --project demo --user demo member
```

Act as that user, then invalidate its tokens:

```sh
export OS_USERNAME=demo OS_PASSWORD=demo-password OS_PROJECT_NAME=demo
TOKEN=$(openstack token issue -f value -c id)
curl -sS -o /dev/null -w '%{http_code}\n' -H "X-Auth-Token: $TOKEN" http://127.0.0.1:8080/identity/v3/auth/catalog
curl --fail -X POST -H "X-SandStack-Admin-Token: $SANDSTACK_ADMIN_TOKEN" http://127.0.0.1:8080/_sandstack/identity/invalidate-tokens
curl -sS -o /dev/null -w '%{http_code}\n' -H "X-Auth-Token: $TOKEN" http://127.0.0.1:8080/identity/v3/auth/catalog
```

The first read returns `200` and the second `401`. A new command signs in again.
As the administrator, delete both:

```sh
export OS_USERNAME=admin OS_PASSWORD="$SANDSTACK_ADMIN_PASSWORD" OS_PROJECT_NAME=admin
openstack user delete demo
openstack project delete demo
```

## Bootstrap

At startup and on every [sandbox reset](reset.md), SandStack runs the
equivalent of `keystone-manage bootstrap` through the Identity service, as
recorded in [ADR 0013](../decisions/0013-keystone-data-service.md). It
creates, with fixed IDs:

- the `Default` domain (`default`);
- the roles `admin`, `manager`, `member`, `reader`, and `service`, where
  `admin` implies `manager`, `manager` implies `member`, and `member`
  implies `reader`;
- the `admin` project and the `admin` user in the `default` domain, with
  `admin` on that project and on the system;
- `RegionOne` and a catalog entry with public endpoints for Identity,
  Compute, Networking, Image, and Block Storage, and an internal endpoint for
  Identity.

The bootstrap then creates the primary fixture from the configuration as
ordinary resources: a project and a user in the `default` domain and a
`member` grant on that project. Project-scoped fixture tokens therefore list
`member` and the implied `reader`. The fixture user name and project name
must differ from `admin`.

Set `SANDSTACK_ADMIN_PASSWORD` to give the bootstrap `admin` user a password,
for clients that must authenticate by password. It must differ from
`SANDSTACK_ADMIN_TOKEN`. Without it the `admin` user has no password and is
reached only through the [administrator token control](#administrator-tokens).

Other services still derive only the token's project and user. They treat an
`admin` token as a member of the `admin` project.

## Administrator tokens

`POST /_sandstack/identity/admin-token` issues a Keystone token for the
bootstrap `admin` user. It requires `X-SandStack-Admin-Token`. An empty body
or `{"scope": "project"}` scopes the token to the `admin` project, and
`{"scope": "system"}` scopes it to the system:

```sh
curl --fail -X POST \
  -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" \
  http://127.0.0.1:8080/_sandstack/identity/admin-token
```

The server returns `201` with the token in `X-Subject-Token` and a summary
body:

```json
{"token": {
  "id": "<token>",
  "expires_at": "2026-12-05T05:00:00.000000Z",
  "user": {"id": "7f3c2a1b9d8e4f6a8b0c1d2e3f4a5b6c", "name": "admin",
           "domain": {"id": "default", "name": "Default"}},
  "project": {"id": "d0c1b2a39e8f4c7d8b6a5f4e3d2c1b0a", "name": "admin",
              "domain": {"id": "default", "name": "Default"}},
  "roles": [{"id": "5e2a9c7b3d1f4e8a0b6c4d2e9f7a1b3c", "name": "admin"}, ...]
}}
```

A system token has `"system": {"all": true}` instead of `project`. The token
is an ordinary Keystone token: `GET /identity/v3/auth/tokens` describes it,
and the invalidation controls and a reset revoke it. Any other body returns
`400`. A missing, incorrect, or repeated `X-SandStack-Admin-Token` header
returns `401`.

## Additional identities

Scenarios that cross a project boundary create more projects, users, and
grants through the Keystone API with an administrator token. The same test
code runs against a real cloud with an administrator's credentials:

```sh
admin=$(curl --fail -s -D - -o /dev/null -X POST \
  -H "X-SandStack-Admin-Token: ${SANDSTACK_ADMIN_TOKEN}" \
  http://127.0.0.1:8080/_sandstack/identity/admin-token |
  awk 'tolower($1) == "x-subject-token:" {print $2}' | tr -d '\r')
identity=http://127.0.0.1:8080/identity/v3

project=$(curl --fail -s -X POST -H "X-Auth-Token: $admin" \
  -H "Content-Type: application/json" \
  -d '{"project": {"name": "second-project", "domain_id": "default"}}' \
  "$identity/projects" | jq -r .project.id)
user=$(curl --fail -s -X POST -H "X-Auth-Token: $admin" \
  -H "Content-Type: application/json" \
  -d '{"user": {"name": "second-user", "domain_id": "default", "password": "second-password"}}' \
  "$identity/users" | jq -r .user.id)
curl --fail -X PUT -H "X-Auth-Token: $admin" \
  "$identity/projects/$project/users/$user/roles/4fdb10632d69421daf2048a40930eccb"
```

`4fdb10632d69421daf2048a40930eccb` is the bootstrap `member` role. Created
projects and users get new random IDs of 32 hexadecimal digits, including
when they reuse the names of deleted ones. See [Projects, users, and
grants](#projects-users-and-grants) for the validation and errors.

Removing the grant, the user, or the project revokes the tokens that depend
on it. Deleting a user also deletes its application credentials and
[EC2 credentials](identity-ec2-credentials.md). Deleting a project deletes
the EC2 credentials bound to it. Removing a grant keeps the user's
application credentials, which authenticate again once the role is granted
back. Resources the project created
stay in their services without an owner that can sign in: no token can scope
to the deleted project, and a project created later with the same name has a
different ID and does not see them. The [sandbox reset](reset.md) discards
every created identity and its resources and reruns the bootstrap.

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
Compute and Block Storage catalog endpoints have no project ID, as DevStack
registers them. Keystone substitutes `$(project_id)s` in an endpoint URL that
contains it. See the [Keystone catalog substitution] and
[ADR 0020](../decisions/0020-project-free-catalog-urls.md).

Services keep the primary project as the only project with seeded resources:

- Block Storage records the owning project on each volume, snapshot,
  backup, and transfer. Another project sees the shared volume types and
  availability zone and its own resources, and can create volumes,
  snapshots, backups, and transfers and accept transfers. The fixture
  volume returns `404` unless it is transferred to that project. See
  [Block Storage projects](volume.md#projects).
- `fixture-image` is public, like the images that [DevStack
  uploads][DevStack image upload], so every project lists it, downloads it,
  and boots from it. It belongs to the `admin` project, so only an
  administrator changes it. See [Change the fixture
  image](image.md#change-the-fixture-image).
- Compute records the owning project on each server. Another project
  lists the public flavors and boots, operates, and deletes its own
  servers. It starts with no available network, so a server it boots
  without `networks` has no ports until it creates a network with a
  subnet. The fixture server returns `404`. Key pairs belong to the user
  and server groups to the project. See [Compute
  projects](compute.md#projects).
- Image records the owning project on each image. Another project can
  create, upload, update, and delete its own images and read the images
  other projects share with it. The fixture image is `public`, so a change
  returns `403`. See [Image visibility across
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

The ordinary token endpoint supports [MFA rules and auth receipts](identity-mfa.md)
for combinations of the existing authentication methods.

| Request | Behavior |
| --- | --- |
| `GET /identity/v3/OS-REVOKE/events` | Lists source-defined revocation events with strict `since` filtering for administrator and service-role callers. See [Revocation events](identity-revocation-events.md). |
| `GET /identity/v3/auth/tokens/OS-PKI/revoked`, `GET /identity/v3/OS-SIMPLE-CERT/ca`, `GET /identity/v3/OS-SIMPLE-CERT/certificates` | Retired PKI routes without policy enforcement. The revoked-token list returns `403` with Keystone's generic forbidden message, matching the default `[token] revoke_by_id = true` ([Keystone PKI revocation handler]). Both certificate routes return `410` stating that PKI token support was removed ([Keystone simple certificate handlers]). `HEAD` returns the same status with an empty body. |
| `GET /identity/v3/OS-FEDERATION/saml2/metadata` | Without policy enforcement, returns `500` with Keystone's generic unexpected-error message. SandStack has no IdP metadata file, and Keystone [answers this way][Keystone SAML2 metadata handler] when it cannot read the file at `[saml] idp_metadata_path`, because [`MetadataFileError`][Keystone metadata file error] hides its detail unless `insecure_debug` is enabled. `HEAD` returns the same status with an empty body. |
| `POST /identity/v3/auth/OS-FEDERATION/saml2` and `saml2/ecp` | Checks the request body, the service provider, and the token as Keystone's [SAML assertion builder] does: a disabled provider and a token without a project return `403`. SandStack has no signing key, so a request that passes returns Keystone's generic `500`. |
| `GET` and `POST` of the [WebSSO routes] under `/identity/v3/auth/OS-FEDERATION` | SandStack has no federation proxy and reads no identity from request headers, so sign-in returns `401`. The identity provider route first returns `400` without an `origin` query parameter. |
| `GET /identity[/]` and `GET /identity/v3[/]` | Lists the stable Identity version or reads its metadata for unversioned client authentication, or returns the JSON Home resource document when `application/json-home` is preferred. See [Version discovery](identity-version-discovery.md). |
| `POST /identity/v3/auth/tokens` | Password, token proof, or application credential authentication for any stored user, selected by ID or by name with its domain ID or name. Success returns `201` and `X-Subject-Token`. Password and token proof support project, domain, and system scope where the user holds a role, or [unscoped discovery](identity-unscoped.md). Wrong passwords and another fixture's project return `401`. The `nocatalog` parameter omits the catalog. See [Token proof authentication](identity-token-auth.md). Signed [OAuth1 proofs](identity-oauth1.md) authenticate the access token's stored user and project. |
| `GET /identity/v3/auth/catalog` | Returns the catalog built from the stored services and endpoints for a valid project-scoped `X-Auth-Token`, with `$(project_id)s` substituted by the token's project. See [Services and endpoints](identity-catalog.md#catalog). Unscoped tokens receive `403`. Missing, expired, and invalidated tokens receive `401`. |
| `HEAD /identity/v3/auth/catalog` | Returns the catalog request status and headers with an empty body. |
| `GET /identity/v3/auth/projects` | Lists the projects the token's user has a role on, which is that fixture's own project. See [Project discovery](#project-discovery). |
| `GET /identity/v3/users/{user_id}/projects` | Lists a user's projects with the `domain_id`, `enabled`, and `name` filters. An administrator, a system reader, a reader of the user's domain, and the user itself may list them. Other callers receive `403`. See [Project discovery](#project-discovery). |
| `GET /identity/v3/auth/tokens` | Inspects a token belonging to the same user, or any token for an administrator, a system reader, or the `service` role. `HEAD` validates it, without the `service` role exception. See [Token inspection](identity-tokens.md). |
| `DELETE /identity/v3/auth/tokens` | Revokes a live token belonging to the same user, or any live token for an administrator. See [Token revocation](identity-tokens.md#revoke-one-token). |
| `GET /identity/v3/projects/{project_id}` | Returns the token's project, or any project for an administrator, a system reader, or a reader of the project's domain. Other callers receive `403`. See [Project and domain reads](#project-and-domain-reads). |
| `GET /identity/v3/auth/domains` | Lists the domains the token's user has a role on, which is none for a fixture user. See [Project and domain reads](#project-and-domain-reads). |
| `GET /identity/v3/domains/{domain_id}` | Returns the domain of the token or of its project, or any domain for an administrator or a system reader. Other callers receive `403`. See [Project and domain reads](#project-and-domain-reads). |
| `/identity/v3/domains` | Creates, lists with the `name` and `enabled` filters, reads, updates, and deletes domains under Keystone's policy. Disabling a domain invalidates its tokens; deleting a disabled domain deletes its projects, users, and groups. See [Domains](identity-domains.md). |
| `/identity/v3/users/{user_id}/application_credentials`, `/identity/v3/users/{user_id}/access_rules` | Creates, lists, reads, and deletes application credentials with access rules, and lists, reads, and deletes access rules under Keystone's policy. See [Application credentials](identity-application-credentials.md). |
| `/identity/v3/users/{user_id}/credentials/OS-EC2` | Creates, lists, reads, and deletes EC2 credentials under Keystone's policy. See [EC2 credentials](identity-ec2-credentials.md). |
| `/identity/v3/credentials` | Creates, lists, reads, updates, and deletes credentials of any type under Keystone's policy, with EC2 ID derivation and blob checks. See [Credentials](identity-credentials.md). |
| `GET /identity/v3/auth/system` | Lists the system scope when the token's user holds a direct system grant. See [Member reads](#member-reads) and [Grants](identity-grants.md#system-grants). |
| `/identity/v3/regions` | Lists and reads regions for any token, and creates (including with a chosen ID through `PUT`), updates, and deletes region hierarchies under Keystone's policy. See [Regions](identity-regions.md). |
| `/identity/v3/services`, `/identity/v3/endpoints` | Creates, lists, reads, updates, and deletes services and endpoints under Keystone's policy; the token catalog follows them. See [Services and endpoints](identity-catalog.md). |
| `GET /identity/v3/users/{user_id}/groups` | Lists a user's groups with the `name` filter under Keystone's policy. See [Groups](identity-groups.md#list-a-users-groups). |
| `GET /identity/v3/projects/{project_id}/tags` | Lists the token project's tags, which is none. See [Member reads](#member-reads). |
| `/identity/v3/projects` | Creates, lists with Keystone's exact, inexact, and tag filters, reads with the `parents_as_*` and `subtree_as_*` views, updates, and deletes projects, and lists, replaces, adds, checks, and removes project tags under Keystone's policy. A project with children cannot be deleted. See [Projects and project tags](identity-projects.md). |
| `/identity/v3/users` | Lists, creates, reads, updates, and deletes users, revokes a user's tokens, and changes stored users' passwords under Keystone's policy. See [Users](identity-users.md). |
| `/identity/v3/{projects,domains}/{id}/{users,groups}/{id}/roles`, `/identity/v3/OS-INHERIT/...`, `/identity/v3/system/{users,groups}/{id}/roles` | Lists, checks, grants, and revokes project, domain, inherited, and system role grants for users and groups under Keystone's policy, including grants delegated by domain managers. See [Grants](identity-grants.md). |
| `/identity/v3/groups` | Creates, lists, reads, updates, and deletes groups, and adds, checks, lists, and removes members under Keystone's policy. See [Groups](identity-groups.md). |
| `/identity/v3/roles`, `/identity/v3/role_inferences` | Creates, lists, reads, updates, and deletes global and domain-specific roles, and creates, checks, lists, and deletes implied roles under Keystone's policy. See [Roles and implied roles](identity-roles.md). |
| `GET /identity/v3/role_assignments` | Lists direct or effective role assignments with Keystone's filters, names, and subtree listing under Keystone's policy. See [Role assignments](identity-role-assignments.md). |
| `/identity/v3/OS-EP-FILTER` | Associates endpoints and endpoint groups with projects, manages endpoint groups, and limits an associated project's token catalog to its endpoints under Keystone's policy. See [Endpoint filtering](identity-endpoint-filter.md). |
| `/identity/v3/policies`, `OS-ENDPOINT-POLICY` | Creates, lists, reads, updates, and deletes stored policy blobs, associates them with endpoints, services, and service regions, and resolves an endpoint's policy under Keystone's policy. See [Policies](identity-policies.md). |
| `/identity/v3/OS-TRUST/trusts` | Creates, lists, reads, and deletes trusts and reads their roles under Keystone's policy, with impersonation, redelegation, `remaining_uses`, and expiry, and issues trust-scoped tokens. See [Trusts](identity-trusts.md). |
| `/identity/v3/registered_limits` | Bulk creates, lists, reads, updates and deletes service resource defaults under Keystone policy. See [Registered limits](identity-registered-limits.md). |
| `/identity/v3/limits` | Bulk creates, lists, reads, updates and deletes project/domain overrides and reads the flat model. See [Project and domain limits](identity-limits.md). |
| `/identity/v3/domains/{id}/config` | Stores whitelisted identity/LDAP documents, filters sensitive options and reads baseline defaults. See [Domain configuration documents](identity-domain-config.md). |
| `/identity/v3/OS-OAUTH1/consumers` | Creates, lists, reads, updates and deletes OAuth1 registrations with secrets returned only on creation. See [OAuth1 consumers](identity-oauth1-consumers.md). |
| `/identity/v3/OS-OAUTH1/request_token`, `/authorize/{id}`, `/access_token` and user access-token routes | Signed OAuth1 delegation, role authorization, token exchange and Identity authentication. See [OAuth1 delegated authorization](identity-oauth1.md). |
| `POST /identity/v3/ec2tokens` | Exchanges signed EC2 requests for project-scoped Identity tokens under the administrator or service-role policy. See [EC2 token exchange](identity-ec2-token-exchange.md). |
| `POST /identity/v3/s3tokens` | Validates signed S3 requests and returns the owner's Identity token details without a token ID header. See [S3 token validation](identity-s3-token-exchange.md). |
| `POST /identity/v3/OS-OAUTH2/token` | Exchanges application credentials for an Identity token through the OAuth2 client credentials grant. See [OAuth2 client credentials](identity-oauth2.md). |
| `/identity/v3/OS-FEDERATION/mappings` | Stores complete Federation mapping schemas 1.0, 2.0 and 3.0 with replacement updates. See [Federation mapping documents](identity-federation-mappings.md). |
| `/identity/v3/OS-FEDERATION/identity_providers` and nested `/protocols` | Stores providers, remote IDs, associated domains and protocol mapping references. See [Federation identity providers and protocols](identity-federation-providers.md). |
| `/identity/v3/OS-FEDERATION/service_providers` | Stores Federation endpoint metadata and exposes enabled providers in token discovery. See [Federation service providers](identity-federation-service-providers.md). |
| `POST /_sandstack/identity/invalidate-tokens` | Requires `X-SandStack-Admin-Token`. Invalidates all tokens issued by that server, for every fixture, and returns `204`. Application credentials remain. Fresh authentication issues a usable token. |
| `POST /_sandstack/identity/admin-token` | Requires `X-SandStack-Admin-Token`. Issues a token for the bootstrap `admin` user. See [Administrator tokens](#administrator-tokens). |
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
scope. `GET /identity/v3/OS-FEDERATION/projects` and
`/identity/v3/OS-FEDERATION/domains` are aliases of the two `auth` lists with
the same policy and a self link naming the alias. See the [Keystone auth
projects handler], its [alias registration] and the [Keystone auth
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
[Keystone boolean parsing] do. Inexact filters such as `name__contains`
follow [Projects and project tags](identity-projects.md#project-discovery),
and other query parameters are ignored. `/v3/auth/projects` takes no filters
upstream and ignores the query string. Both lists include projects reached
through group membership and inherited assignments.

Missing, expired, and invalidated tokens receive `401` with the body used by
the other Identity endpoints. Gophercloud clients use
`projects.ListAvailable` and `users.ListProjects`.

User-project path handling, policy, and links were verified at Keystone
`f6ee80e153b7309b04bca598846431fe9c4a7249`, the latest upstream commit at
verification. Unchanged authentication-project discovery retains its
recorded source pin.

[alias registration]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/auth.py#L473-L508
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

[SAML assertion builder]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/_shared/saml.py#L26-L50
[WebSSO routes]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/auth.py#L360-L417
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

## Domain, system, and trust scopes

Keystone accepts project, domain, system, and trust scopes. A token takes
the scope only when the user holds a role on it: the bootstrap `admin` user
holds `admin` on the system, so it can request the system scope. Fixture
users hold only a project role, so after the password or proof token is
accepted a domain scope (by ID or name) or the system scope returns `401`
with `The request you have made requires authentication.`, the same
response as another project. A trust scope for an unknown trust returns the
same `401`; see [Trusts](identity-trusts.md) for trust-scoped tokens. The
scope shape is checked first:

| Scope | Response |
| --- | --- |
| `{}`, an unknown key, or two keys | `400` with `Expecting to find system, project, domain, OS-TRUST:trust or unscoped in scope.` and Keystone's validation suffix. |
| `{"project":{}}` or `{"domain":{}}` | `400` with `Invalid input for field scope/project: id or name must be present.` or the `scope/domain` equivalent. |
| A string naming one kind other than `system` or `unscoped`, such as `"project"` | `400` with `string indices must be integers, not 'str'`, Keystone's rendering of the [scope lookup]'s `TypeError`. |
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

- `GET /identity/v3/auth/system` returns `{"system": [], "links": {"self": ...}}`
  for a user without a direct system grant. See
  [Grants](identity-grants.md#system-grants).
- `GET /identity/v3/regions` returns `RegionOne` with an empty description,
  `parent_region_id: null`, and a self link, inside the collection links
  used by project discovery. `GET /identity/v3/regions/RegionOne` returns it
  as `region`; any other region ID returns `404` with
  `Could not find region: {region_id}.`.
- `GET /identity/v3/users/{user_id}/groups` returns the token user's groups,
  which is none until an administrator adds the user to a group. Another or
  unknown user ID returns `403` with the `identity:list_groups_for_user`
  action. See [Groups](identity-groups.md#list-a-users-groups).
- `GET /identity/v3/projects/{project_id}/tags` returns
  `{"links": {"self": "<identity v3 URL>"}, "tags": []}` for the token's
  project. Another or unknown project ID returns `403` with the
  `identity:list_project_tags` action.

Gophercloud clients use `regions.List`, `regions.Get`, `users.ListGroups`, and
`projects.ListTags`.

## Credentials

Keystone stores an EC2 credential as an Identity credential of type `ec2`
whose ID is the SHA-256 hex digest of the access key, and whose `blob` is the
JSON string `{"access": "...", "secret": "...", "trust_id": null}`.
`/identity/v3/credentials` lists, reads, and deletes those credentials and
stores credentials of any other type. See [Credentials](identity-credentials.md).

## Projects, users, and grants

These operations follow the Keystone handlers and the default policy at
Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249`. An administrator token,
such as one from the [administrator token control](#administrator-tokens),
passes the policy. A member receives `403` with the action in the
[Keystone ForbiddenAction message].

- `POST /identity/v3/projects` takes `project` with `name` and optional
  `domain_id`, `parent_id`, `description`, `enabled`, `is_domain`, `tags`,
  and `options`. Without `domain_id` the project goes to the domain of a
  domain-scoped token, otherwise to `default`. It returns `201` with the project body shown in
  [Project discovery](#project-discovery). A name already used in the
  domain returns `409`, and an unknown domain or parent returns `400`.
- `POST /identity/v3/users` takes `user` with `name` and optional
  `domain_id`, `password`, `default_project_id`, `enabled`, `description`,
  and `options`. It returns `201` with the user body described in
  [User reads](identity-users.md). A name already used in the domain returns
  `409`, and an unknown domain returns `404`.
- `PUT /identity/v3/projects/{project_id}/users/{user_id}/roles/{role_id}`
  returns `204`. [Grants](identity-grants.md) describes this route and the
  other grant routes, their lookup order, and their errors.
- `DELETE /identity/v3/projects/{project_id}` and
  `DELETE /identity/v3/users/{user_id}` return `204`. A project with
  children returns `403`.

## Request bodies

The [Keystone JSON precheck] runs before authentication, policy, target
lookup, and method or route dispatch for every nonempty request body under
`/identity`. It accepts an absent or empty Content-Type, `application/json`, and
`application/*+json`. Other media types return `400` with `Expecting to
find application/json in Content-Type header.` and the standard client-error
suffix. Malformed JSON and roots other than objects return `400` with
`Expecting to find valid JSON in request body.` and that suffix. These
checks also apply to GET, HEAD, DELETE, OPTIONS, and unknown Identity paths.
HEAD error responses have no body.

A zero-byte body skips this precheck and reaches the route's normal
handling. Paths under `/identity/v3/OS-OAUTH2/` also skip it so that
[OAuth2 token exchange](identity-oauth2.md) can consume form data. Once an
object passes the precheck, each resource retains its own policy, schema,
and lookup order. Schema failures use the resource's source-derived
validation diagnostic.

UTF-8, UTF-16, and UTF-32 byte encodings, including their BOM forms, are
accepted. SandStack's shared Go decoder replaces lone Unicode surrogates
with U+FFFD and rejects nonstandard NaN/Infinity literals; Python's decoder
retains those values. Those inputs remain compatibility limits.

Query parameters are decoded as [Werkzeug's `request.args`][query-decoding]
decodes them: a malformed percent escape and a semicolon stay in the value, so
`name=%my%name%` filters on that literal name.

A body or query string that breaks its schema in several places is answered
with one error: the first in the order of Keystone's schema. Keywords are
checked in the order the schema lists them, a nested value where its
`properties` or `items` keyword stands, properties in schema order and
`required` names in list order. Token, policy, password, consumer, and project tag
requests keep their own message format. Keystone raises the first error in both its [request validator][first-error] and its
[older validator][older-first-error].

[query-decoding]: https://github.com/pallets/werkzeug/blob/6604c3b8784ecc7cf5ac0b7412d916989b4c7d45/src/werkzeug/sansio/request.py#L157-L177
[first-error]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/validation/validators.py#L175-L215
[older-first-error]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/validation/validators.py#L103-L123

## Unknown URLs and methods

An unknown URL under `/identity` returns Flask's HTML `404` page. A known URL
with an unregistered method returns `405` with
`{"message": "The method is not allowed for the requested URL."}` and an
`Allow` header. `OPTIONS` on a known URL returns `200` with that header and
an empty body without a token. `Allow` lists the methods SandStack
registers; upstream orders them arbitrarily. See the [Keystone application].

[Keystone application]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py

[Keystone JSON precheck]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/request_processing/json_body.py

[scope lookup]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/core.py#L311-L319
[Keystone security errors]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/exception.py#L254-L317

## Verification

The `identity-json-body-validation` conformance scenario and raw HTTP tests
check the common JSON precheck, including early errors on unknown routes,
media types, HEAD, and policy ordering. Expectations follow the pinned
Keystone checker. These checks do not add a reference deployment result.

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
client authenticates as a user created through the Keystone API with an
administrator token and receives a distinct token, project, and catalog, an
empty view of the primary project's resources, and its own application
credentials. Another Gophercloud client authenticates as a created user,
lists its project through `projects.ListAvailable`, receives a catalog for
that project, and creates a volume the primary project cannot read. After
the user and project are deleted, the client's token receives `404` from
Identity and `401` from the other services, and
authentication fails; revoking only the grant also invalidates the token.
Raw HTTP tests check the administrator token control's `201`, `400`, and
`401` responses and its project and system scopes, the bootstrap `admin`
password setting, the removed fixture control, and that reset discards
created identities and reruns the bootstrap. Raw HTTP tests also check the
JSON body and schema errors of project and user creation, the `409` for a
duplicate project, and the `404` lookups before the grant policy.
Application tests check the bootstrap resources and admin scopes, the
policy refusals for members, duplicate and unknown-domain errors, and token
invalidation when a grant or user is removed. These checks follow the Keystone source at
`f6ee80e153b7309b04bca598846431fe9c4a7249`; no reference OpenStack
deployment was run for project, user, and grant management or for the
bootstrap admin. Each fixture lists only its own project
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
[Keystone PKI revocation handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/auth.py#L262-L275
[Keystone simple certificate handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/os_simple_cert.py#L29-L48
[Keystone SAML2 metadata handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/os_federation.py#L498-L514
[Keystone metadata file error]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/exception.py#L629-L676
[DevStack image upload]: https://opendev.org/openstack/devstack/src/commit/42fbe37595cf9f2a2f8d16b4ec02cd44e54c1f61/functions#L128
