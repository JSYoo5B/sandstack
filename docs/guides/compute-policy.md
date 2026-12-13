# Compute policy

[Compute sandbox](compute.md)

Compute authorizes every implemented route with Nova's default policy
rules, evaluated against the roles and scope of the Keystone token. This
guide follows Nova at commit `441df858f0e2ac98f571143797c17c40e5bf21a4`
and oslo.policy at commit `1ba12b667f931073317b6cc5f1b62ef7e6c7af3e`.
Custom policy files are not supported.

## Credentials and defaults

Each request carries the token's user, project, domain or system scope,
and effective roles, including implied roles. Role names match without
regard to case. Nova sets `is_admin` from the `context_is_admin` rule,
which accepts the `admin` role in any scope. See [Nova context admin],
[Nova policy authorize], and [Nova is_admin check].

oslo.policy enables `enforce_new_defaults`, so deprecated rule aliases are
not evaluated, and always checks a rule's `scope_types`. Every Compute
route rule allows only project-scoped tokens. See [oslo.policy new
defaults] and [oslo.policy scope check].

The base rules are:

| Rule | Check |
|---|---|
| `context_is_admin` | `role:admin` |
| `project_member_api` | `role:member and project_id:%(project_id)s` |
| `project_reader_api` | `role:reader and project_id:%(project_id)s` |
| `project_member_or_admin` | `rule:project_member_api or rule:context_is_admin` |
| `project_reader_or_admin` | `rule:project_reader_api or rule:context_is_admin` |

See [Nova base rules].

## Route rules

Reads use `project_reader_or_admin` and changes use
`project_member_or_admin`, except where the table says otherwise.

| Routes | Rules | Source |
|---|---|---|
| `GET /servers`, `GET /servers/detail`, `GET /servers/{id}` | `os_compute_api:servers:index`, `:detail`, `:show` | [Nova server policies] |
| `POST /servers` | `os_compute_api:servers:create`, plus `:create:attach_volume` with block devices and `:create:attach_network` with networks | [Nova server policies] |
| `PUT` and `DELETE /servers/{id}` | `os_compute_api:servers:update`, `:delete` | [Nova server policies] |
| Actions `os-start`, `os-stop`, `reboot`, `resize`, `confirmResize`, `revertResize`, `rebuild`, `createImage` | `os_compute_api:servers:start`, `:stop`, `:reboot`, `:resize`, `:confirm_resize`, `:revert_resize`, `:rebuild`, `:create_image` | [Nova server policies] |
| Actions `pause`, `unpause`, `suspend`, `resume`, `lock`, `unlock` | `os_compute_api:os-pause-server:*`, `os_compute_api:os-suspend-server:*`, `os_compute_api:os-lock-server:lock` and `:unlock` | [Nova pause policies], [Nova suspend policies], [Nova lock policies] |
| Actions `shelve`, `unshelve` | `os_compute_api:os-shelve:shelve`, `:unshelve` | [Nova shelve policies] |
| Action `shelveOffload` | `os_compute_api:os-shelve:shelve_offload`: `context_is_admin` | [Nova shelve policies] |
| Actions `rescue`, `unrescue` | `os_compute_api:os-rescue`, `os_compute_api:os-unrescue` | [Nova rescue policies] |
| Action `os-getConsoleOutput` | `os_compute_api:os-console-output`: `project_member_or_admin` | [Nova console output policy] |
| Actions `addSecurityGroup`, `removeSecurityGroup`; `GET /servers/{id}/os-security-groups` | `os_compute_api:os-security-groups:add`, `:remove`, `:list` | [Nova security group policies] |
| `/servers/{id}/metadata` and `/metadata/{key}` | `os_compute_api:server-metadata:index`, `:show`, `:create` (`POST`), `:update_all` (`PUT` collection), `:update`, `:delete` | [Nova metadata policies] |
| `/servers/{id}/ips` and `/ips/{label}` | `os_compute_api:ips:index`, `:show` | [Nova IP policies] |
| `/servers/{id}/os-instance-actions` | `os_compute_api:os-instance-actions:list`, `:show` | [Nova instance action policies] |
| `/servers/{id}/os-interface` | `os_compute_api:os-attach-interfaces:list`, `:show`, `:create`, `:delete` | [Nova interface policies] |
| `/servers/{id}/os-volume_attachments` | `os_compute_api:os-volumes-attachments:index`, `:show`, `:create`, `:delete` | [Nova volume attachment policies] |
| `/os-keypairs` | `os_compute_api:os-keypairs:index`, `:create`, `:show`, `:delete`: `(rule:context_is_admin) or user_id:%(user_id)s` | [Nova key pair policies] |
| `/os-server-groups` | `os_compute_api:os-server-groups:index`, `:show`, `:create`, `:delete` | [Nova server group policies] |
| `GET /flavors/{id}/os-extra_specs` and `/os-extra_specs/{key}` | `os_compute_api:os-flavor-extra-specs:index`, `:show` | [Nova extra spec policies] |
| `POST /flavors/{id}/os-extra_specs`; `PUT` and `DELETE /os-extra_specs/{key}` | `os_compute_api:os-flavor-extra-specs:create`, `:update`, `:delete`: `context_is_admin` | [Nova extra spec policies] |
| `POST /flavors`; `PUT` and `DELETE /flavors/{id}` | `os_compute_api:os-flavor-manage:create`, `:update`, `:delete`: `context_is_admin` | [Nova flavor manage policies] |
| `GET /flavors/{id}/os-flavor-access` | `os_compute_api:os-flavor-access`: `context_is_admin` | [Nova flavor access policies] |
| Flavor actions `addTenantAccess`, `removeTenantAccess` | `os_compute_api:os-flavor-access:add_tenant_access`, `:remove_tenant_access`: `context_is_admin` | [Nova flavor access policies] |
| `GET /limits` | `os_compute_api:limits`: `@`; with `tenant_id`, also `os_compute_api:limits:other_project`: `context_is_admin` | [Nova limits policies] |
| `GET /os-availability-zone`, `/detail` | `os_compute_api:os-availability-zone:list`: `@`; `:detail`: `context_is_admin` | [Nova availability zone policies] |

Flavor show and list have no policy rule in Nova and accept any token.
A token without `is_admin` sees only public flavors and private flavors
granted to its project. See [Private flavor
visibility](compute-flavors.md#private-flavor-visibility).

## Order and targets

Nova validates the request body and query, loads the target, and then
checks the rule:

- Server routes load the server first. A token without `is_admin` sees
  only its own project's servers, so another project's server returns
  `404`, as an unknown ID does. The rule target is the server's
  `project_id` and `user_id`. See [Nova instance lookup] and [Nova
  user context].
- Server group `show` and `delete` load the group the same way, so a
  non-admin token gets `404` for another project's group. See [Nova
  server group query].
- Lists, server and server group creates, and flavor extra spec reads use
  the token's project as the target. Server create checks its rule after
  the body schema and before it checks block devices, `imageRef`, and
  networks. See [Nova server create].
- Key pair rules use the token's user as the target.
- Flavor create, update, delete, access changes, and extra spec writes
  use an empty target, and the flavor access list uses the token's
  project. Create, the access actions, and extra spec create and update
  check their rule after the body schema. Delete, the access list, and
  extra spec delete check it first. Update below microversion 2.55
  returns `404` before any check. See the [Nova flavor manage
  controller] and [Nova flavor access controller].
- `GET /limits` with `tenant_id` checks `other_project` with the token's
  project and user as the target and then reads the named project's
  limits. See [Nova limits handler].

A denied rule returns `403`:

```json
{"forbidden":{"code":403,"message":"Policy doesn't allow os_compute_api:servers:stop to be performed."}}
```

A token outside the rule's scope gets the same response. See [Nova
policy error].

## Roles in practice

A `reader`-only token in the project can read its servers, metadata,
addresses, actions, interfaces, attachments, server groups, extra specs,
limits, and zones, and gets `403` for every change, including creates.
Key pair rules depend on the user rather than the role, so it can still
manage its own key pairs.

The primary [Identity fixture](identity.md) user has `member`, which
implies `reader`, and keeps full access to its project. Admin-only rules
refuse it with `403`.

A project-scoped token with `admin`, such as one from
[Administrator tokens](identity.md#administrator-tokens), passes every
rule and can read and change another project's servers and server
groups. Instance actions it starts record the admin's project and user.
The operation otherwise runs in the server's project: images that
`createImage` and `shelve` create, and the networks, ports, volumes, and
images an action looks up, belong to the server's project.

## Locks

Nova records whether the owner project or an administrator from another
project set a lock. The owner's repeated `lock` does nothing, while an
administrator's `lock` replaces the owner's lock. `unlock` by a caller
other than the one recorded also needs
`os_compute_api:os-lock-server:unlock:unlock_override`, which only
`context_is_admin` passes, so the owner cannot unlock an administrator's
lock. See [Nova lock handler] and [Nova lock API].

## Admin-only routes

- `shelveOffload` by an administrator checks Nova's `SHELVED` state.
  SandStack offloads shelved servers at once, so the request returns
  `409` with `Cannot 'shelveOffload' instance {id} while it is in
  vm_state {state}`. See [Shelve](compute-shelve.md#offload-a-shelved-server).
- `GET /limits?tenant_id=` by an administrator returns the named
  project's limits and usage. See [Limits](compute-limits.md).
- `GET /os-availability-zone/detail` is not implemented. SandStack
  returns the `os_compute_api:os-availability-zone:detail` refusal to
  every token, including administrators. See [Availability
  zones](compute-availability-zones.md#list-zones-with-hosts).
- Flavor create, description update, delete, access lists and changes,
  and extra spec writes by an administrator. See [Flavor
  management](compute-flavors.md).

## Omissions

- Domain- and system-scoped tokens are refused before policy with `403`
  `A project-scoped token is required.` on project routes, where Nova's
  scope check would return the policy message above.
- Nova lets `is_admin` callers act on locked servers. SandStack applies
  the lock check to every caller.
- `all_tenants`, `all_projects`, and the key pair `user_id` parameter are
  not supported, so the rules that guard them are not evaluated.
- Responses do not add the admin-only fields that rules such as
  `os_compute_api:servers:show:host_status` and
  `os_compute_api:os-instance-actions:events` expose.
- `network:attach_external_network` is not evaluated. Server create and
  interface attach keep their external network check described in
  [Choose networks](compute-servers.md#choose-networks).

## Verification

Run `go test ./...`. Unit tests in `internal/app/compute` evaluate the
rules for reader, member, manager, admin, domain-, and system-scoped
credentials, including the admin-only flavor rules. Raw HTTP tests in `internal/api/server` check reader-only
refusals with the exact body, the lookup order, admin access to another
project's server, the `unlock_override` rule, and the admin-only limits
and `shelveOffload` paths, and member refusals for each flavor management
rule.

[Nova base rules]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/base.py#L84-L144
[Nova context admin]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/context.py#L171-L172
[Nova policy authorize]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policy.py#L149-L206
[Nova is_admin check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policy.py#L213-L238
[oslo.policy new defaults]: https://github.com/openstack/oslo.policy/blob/1ba12b667f931073317b6cc5f1b62ef7e6c7af3e/oslo_policy/opts.py#L27-L43
[oslo.policy scope check]: https://github.com/openstack/oslo.policy/blob/1ba12b667f931073317b6cc5f1b62ef7e6c7af3e/oslo_policy/policy.py#L1121-L1147
[Nova server policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/servers.py
[Nova pause policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/pause_server.py
[Nova suspend policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/suspend_server.py
[Nova lock policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/lock_server.py
[Nova shelve policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/shelve.py
[Nova rescue policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/rescue.py
[Nova console output policy]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/console_output.py
[Nova security group policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/security_groups.py
[Nova metadata policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/server_metadata.py
[Nova IP policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/ips.py
[Nova instance action policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/instance_actions.py
[Nova interface policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/attach_interfaces.py
[Nova volume attachment policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/volumes_attachments.py
[Nova key pair policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/keypairs.py
[Nova server group policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/server_groups.py
[Nova extra spec policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/flavor_extra_specs.py
[Nova flavor manage policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/flavor_manage.py
[Nova flavor access policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/flavor_access.py
[Nova flavor manage controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavors.py#L40-L139
[Nova flavor access controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/flavor_access.py#L41-L127
[Nova limits policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/limits.py
[Nova availability zone policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/availability_zone.py
[Nova instance lookup]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L463-L471
[Nova user context]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/context.py#L342-L350
[Nova server group query]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/instance_group.py#L42-L50
[Nova server create]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L773-L808
[Nova limits handler]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/limits.py#L64-L76
[Nova policy error]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/exception.py#L204-L205
[Nova lock handler]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/lock_server.py#L57-L67
[Nova lock API]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5170-L5218
