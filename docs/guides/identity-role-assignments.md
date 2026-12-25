# Role assignments in the Identity sandbox

[Identity sandbox](identity.md)

Use role assignment listing to test a client that audits who holds which
role where, resolves the roles a user receives through groups, inheritance,
and implied roles, or lists the assignments in a project tree. Assignments
come from the [grants](identity-grants.md) stored on that server instance.
Obtain an administrator token from
[Administrator tokens](identity.md#administrator-tokens); fixture users hold
only a project `member` role, which Keystone's default policy does not admit
to this route.

Behavior follows Keystone `f6ee80e153b7309b04bca598846431fe9c4a7249` under
the default policy. See the [Keystone role assignment handler], the
[Keystone assignment manager], the [Keystone role assignment query schema],
and the [Keystone role assignment policies].

## Route

| Request | Success | Gophercloud v2.15.0 |
| --- | --- | --- |
| `GET /identity/v3/role_assignments` | `200` with `role_assignments` and collection `links` | `roles.ListAssignments` |

`HEAD` returns the same status and headers without a body. The collection
`links` hold `self`, the request URL with its query, and `null` `previous`
and `next`; the list is not paginated.

| Query parameter | Effect |
| --- | --- |
| `user.id`, `group.id` | Only assignments of that user or group. |
| `role.id` | Only assignments of that role. In effective mode the filter applies after implied roles are added. |
| `scope.project.id`, `scope.domain.id` | Only assignments on that project or domain. |
| `scope.system` | With the value `all`, only system assignments. Any other value is ignored. |
| `scope.OS-INHERIT:inherited_to` | With the value `projects`, only inherited assignments; with any other value, only direct ones. System assignments are listed regardless. |
| `effective` | Expands group assignments to each member, inherited assignments to each project they reach, and adds implied roles. Domain-specific roles and system assignments are left out. |
| `include_names` | Adds the names of the user or group, the project or domain, the role, and their domains. |
| `include_subtree` | With `scope.project.id`, also lists assignments on every project below it, under the separate `identity:list_role_assignments_for_tree` policy. |

`effective`, `include_names`, and `include_subtree` are true when present
with any value other than `0`, including an empty value and `false`, as in
Keystone. Without filters the list holds direct project and domain
assignments followed by system assignments, in grant order; Keystone
returns them in database order.

## Assignment bodies

Each assignment names one actor, one scope, and one role by ID, and links
to the grant route that created it:

```json
{"role_assignments": [{
  "scope": {"project": {"id": "{project_id}"}},
  "user": {"id": "{user_id}"},
  "role": {"id": "{role_id}"},
  "links": {"assignment": "http://127.0.0.1:8080/identity/v3/projects/{project_id}/users/{user_id}/roles/{role_id}"}
}],
 "links": {"self": "http://127.0.0.1:8080/identity/v3/role_assignments?user.id={user_id}",
           "previous": null, "next": null}}
```

- A system assignment has `"scope": {"system": {"all": true}}` and links to
  `/system/{users,groups}/{id}/roles/{role_id}`.
- An inherited assignment adds `"OS-INHERIT:inherited_to": "projects"` to
  its scope and links to the `OS-INHERIT` grant route.
- In effective mode, an assignment reached through a group shows the user,
  links its `assignment` to the group grant, and adds
  `links.membership` with `/groups/{group_id}/users/{user_id}`.
- In effective mode, an assignment reached through inheritance shows the
  project it reaches, marks the scope inherited, and links to the
  `OS-INHERIT` grant on the domain or parent project.
- In effective mode, an implied role links its `assignment` to the grant
  of the prior role and adds `links.prior_role` with
  `/prior_role/{implied_role_id}/implies/{prior_role_id}`. Keystone builds
  that path with the IDs in this order, and SandStack keeps it.
- With `include_names`, the user or group gains `name` and
  `domain` (`id`, `name`), a project gains `name` and `domain`, a domain
  gains `name`, and a role gains `name`, plus `domain` for a
  domain-specific role.

## Validation, policy, and lookups

The query is checked in Keystone's order:

1. The query schema runs before authentication, so an invalid query returns
   `400` even without a token. `group.id`, `role.id`, `scope.domain.id`,
   and `scope.project.id` must be 1 to 64 letters, digits, or hyphens, for
   example `Invalid input for field/attribute scope.project.id. Value:
   bad!. 'bad!' does not match '^[a-zA-Z0-9-]+$'`. `include_subtree`
   without `scope.project.id` returns `'scope.project.id' is a dependency
   of 'include_subtree'`. `user.id` together with `group.id` returns
   Keystone's schema message, such as `ImmutableMultiDict([('user.id',
   'a'), ('group.id', 'b')]) is valid under each of {'required':
   ['group.id']}, {'required': ['user.id']}`.
2. Without a valid token the request returns `401`.
3. With `include_subtree`, the project is looked up first, so an unknown
   project returns `404` with `Could not find project: {project_id}.` to
   every caller. Then `identity:list_role_assignments_for_tree` is
   enforced against the project and its domain. Otherwise
   `identity:list_role_assignments` is enforced. A failure returns `403`
   with the action in the Keystone ForbiddenAction message.
4. Filter combinations are checked after the policy, so a member receives
   `403` for them. Each returns `400`: `Specify a domain or project, not
   both`, `Specify system or domain, not both`, `Specify system or project,
   not both`, `Combining effective and group filter will always result in
   an empty list.`, and `Combining effective, domain and inherited filters
   will always result in an empty list.`.
5. In effective mode, `scope.project.id` naming an unknown project returns
   `404` unless only direct assignments are requested. `user.id` naming an
   unknown user also returns `404`, as the [effective listing] reads the
   user's groups. Outside effective mode an unknown ID yields an empty list.

The policy admits administrators and system readers. A domain-scoped token
with `reader` on a domain also lists, but the result keeps only
assignments on that domain or on its projects; system assignments are
left out. With `include_subtree`, such a token is admitted for a project
in its domain and sees the whole subtree.

## Deleted users and groups

Deleting a user or group removes all of its project, domain, inherited,
and system assignments, so the listing no longer shows them.

## Verification

Run `go test ./...` for the application, raw HTTP, and Gophercloud checks.
Application tests cover every filter on direct assignments, effective
expansion through groups, inheritance, and implied roles, subtree listing
and its policy, the validation order, domain reader filtering, names, and
the removal of assignments with deleted users and groups. Raw HTTP tests
check exact bodies and links for direct, inherited, system, and effective
assignments with names, every validation and lookup error body, and domain
reader listing. A Gophercloud test lists system assignments with names and
effective assignments.

The `identity-role-assignments` scenario in the
[conformance harness](../contributing/conformance.md) creates a run-named
domain with projects, a user, and a group, grants roles through the grant
routes, lists assignments as a project administrator, a system
administrator, and a domain reader, checks the error statuses, and removes
everything at the end. It has run only with SandStack on both sides. These
checks follow the Keystone source; no reference OpenStack deployment was
run for role assignments.

[Keystone role assignment handler]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/role_assignments.py
[Keystone assignment manager]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/assignment/core.py
[Keystone role assignment query schema]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/assignment/schema.py
[Keystone role assignment policies]: https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/common/policies/role_assignment.py

[effective listing]: https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/assignment/core.py#L961-L965
