# Grants in the Identity sandbox

[Identity sandbox](identity.md)

Use grants to test a client that gives users and groups roles on projects,
domains, or the system, or that relies on inherited grants and domain or
system scoped tokens. Grants live in memory for that server instance. Obtain
an administrator token from
[Administrator tokens](identity.md#administrator-tokens); fixture users hold
only a project `member` role, which Keystone's default policy does not admit
to these routes.

Behavior follows Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249` under
the default policy. See the [Keystone project grant handlers], the
[Keystone domain grant handlers], the [Keystone OS-INHERIT handlers], the
[Keystone system grant handlers], the [Keystone assignment manager], and the
[Keystone grant policies].

## Routes

| Request | Success | Gophercloud v2.15.0 |
| --- | --- | --- |
| `GET /identity/v3/projects/{project_id}/users/{user_id}/roles` | `200` with `roles` and collection `links` | `roles.ListAssignmentsOnResource` |
| `GET /identity/v3/projects/{project_id}/users/{user_id}/roles/{role_id}` | `204` when the grant exists | `roles.Validate` (`HEAD`) |
| `PUT /identity/v3/projects/{project_id}/users/{user_id}/roles/{role_id}` | `204`, also when the grant exists | `roles.Assign` |
| `DELETE /identity/v3/projects/{project_id}/users/{user_id}/roles/{role_id}` | `204` | `roles.Unassign` |
| `/identity/v3/projects/{project_id}/groups/{group_id}/roles[/{role_id}]` | as above, for a group | as above with `GroupID` |
| `/identity/v3/domains/{domain_id}/users/{user_id}/roles[/{role_id}]` | as above, on a domain | as above with `DomainID` |
| `/identity/v3/domains/{domain_id}/groups/{group_id}/roles[/{role_id}]` | as above | as above |
| `/identity/v3/system/users/{user_id}/roles[/{role_id}]` | as above, on the system | as above with `System: true` |
| `/identity/v3/system/groups/{group_id}/roles[/{role_id}]` | as above | as above |
| `GET`, `PUT`, `DELETE /identity/v3/OS-INHERIT/domains/{domain_id}/{users,groups}/{id}/roles/{role_id}/inherited_to_projects` | `204` | none |
| `GET`, `PUT`, `DELETE /identity/v3/OS-INHERIT/projects/{project_id}/{users,groups}/{id}/roles/{role_id}/inherited_to_projects` | `204` | none |
| `GET /identity/v3/OS-INHERIT/domains/{domain_id}/{users,groups}/{id}/roles/inherited_to_projects` | `200` with `roles` and collection `links` | none |

Every `GET` route also accepts `HEAD`, which returns the same status and
headers without a body. A list returns the roles granted to that actor on
that target with the same inheritance, in role creation order:

```json
{"roles": [{
  "id": "8a8ab9a8e9d04a6a9f2c38e1b7d0c5f4",
  "name": "reader",
  "domain_id": null,
  "description": null,
  "options": {"immutable": true},
  "links": {"self": "http://127.0.0.1:8080/identity/v3/roles/8a8ab9a8e9d04a6a9f2c38e1b7d0c5f4"}
}],
 "links": {"self": "http://127.0.0.1:8080/identity/v3/projects/{project_id}/users/{user_id}/roles",
           "previous": null, "next": null}}
```

The direct lists do not include inherited grants, and the `OS-INHERIT` list
includes only inherited ones. A project has no `OS-INHERIT` list route.

## Lookups, policy, and errors

Without a valid token every route returns `401`. Policy failures return
`403` with the action in the Keystone ForbiddenAction message, such as
`You are not authorized to perform the requested action:
identity:create_grant.`.

- Project grants look up the role, then the user or group, then the project
  before the policy check. Domain grants look up the domain, then the role,
  then the user or group. System grants look up the role, then the user or
  group. An unknown resource returns `404` with `Could not find role:
  {role_id}.` or the user, group, project, or domain equivalent, to every
  caller. `DELETE` tolerates an unknown user or group and reports the
  missing grant instead.
- `OS-INHERIT` routes check the policy first with whatever they found, so a
  member receives `403` for unknown IDs. An allowed caller then receives
  `404` for an unknown role, domain, or project. Keystone does not look up
  the user or group there, so an inherited grant for an unknown actor is
  stored.
- A check or revoke of a grant that does not exist returns `404` with
  `Could not find role assignment with role: {role_id}, user or group:
  {actor_id}, project, domain, or system: {target_id}.`, where the target is
  `system` for system grants.
- A domain-specific role can be granted only on its own domain or on a
  project in it. Otherwise `PUT` returns `403` with `Project {project_id}
  must be in the same domain as the role {role_id} being assigned.` or the
  `Domain {domain_id}` equivalent. On the system it returns `400` with
  `Role {role_id} is a domain-specific role. Unable to use a domain-specific
  role in a system assignment.`.

The policy admits administrators for every route and system readers for
lists and checks. A domain-scoped token with `reader` on a domain lists and
checks grants whose user or group and project or domain belong to that
domain, for global roles or roles of that domain. A domain-scoped `manager`
grants and revokes `manager`, `member`, and `reader` there, which is
Keystone's `domain_managed_target_role` rule; other roles return `403`.

## Inherited grants

An inherited domain grant gives its role on every project in the domain but
not on the domain itself. An inherited project grant gives its role on every
project below that project but not on the project itself. Group grants
reach every member of the group.

## System grants

A system grant lets the user, or the group's members, request a
system-scoped token with `{"scope": {"system": {"all": true}}}`.
`GET /identity/v3/auth/system` returns `{"system": [{"all": true}], ...}`
only for a user with a direct system grant, because Keystone reads groups
there from federated tokens only.

## Domain-scoped tokens

A grant on a domain, direct or through a group, lets the user request a
token with `{"scope": {"domain": {"id": "{domain_id}"}}}`, and
`GET /identity/v3/auth/domains` lists that domain. Without a role on the
domain the request returns `401`.

## Token invalidation

Tokens carry the roles their user holds at the time of each request.
Revoking a grant removes its role from the user's tokens on that scope, and
a token left without a role on its scope stops working: requests with it
return `401` and inspecting it returns `404`. Revoking a grant keeps the user's
application credentials; they authenticate again once the role is granted
back.

## Verification

Run `go test ./...` for the application, raw HTTP, and Gophercloud checks.
Application tests cover user and group grants on projects, domains, and the
system, the lookup and policy order of each route family, domain manager
delegation, domain-specific role checks, inherited grants on domains and
project subtrees, domain and system scoped tokens, and token invalidation.
Raw HTTP tests check list bodies, `404` and `403` bodies, group grants
through created groups, `OS-INHERIT` routes, system grants with
`/auth/system`, and domain-scoped tokens with manager delegation. A
Gophercloud test assigns, validates, lists, and unassigns grants on a
project, a domain, and the system.

The `identity-grants`, `identity-inherited-grants`, `identity-system-grants`,
and `identity-domain-scope` scenarios in the
[conformance harness](../contributing/conformance.md) create a run-named domain
with users, projects, and groups in it and remove them at the end.
They have run only with SandStack on both sides. These checks follow the
Keystone source; no reference OpenStack deployment was run for grants.

[Keystone project grant handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/projects.py
[Keystone domain grant handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/domains.py
[Keystone OS-INHERIT handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/os_inherit.py
[Keystone system grant handlers]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/system.py
[Keystone assignment manager]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/assignment/core.py
[Keystone grant policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/grant.py
