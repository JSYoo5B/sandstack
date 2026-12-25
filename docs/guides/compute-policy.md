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
route rule allows only project-scoped tokens. Domain- and system-scoped
tokens reach the routes and fail at that scope check. See [oslo.policy
new defaults], [oslo.policy scope check], and [Domain- and system-scoped
tokens](#domain--and-system-scoped-tokens).

The base rules are:

| Rule | Check |
|---|---|
| `context_is_admin` | `role:admin` |
| `project_member_api` | `role:member and project_id:%(project_id)s` |
| `project_reader_api` | `role:reader and project_id:%(project_id)s` |
| `project_member_or_admin` | `rule:project_member_api or rule:context_is_admin` |
| `project_reader_or_admin` | `rule:project_reader_api or rule:context_is_admin` |
| `service_api` | `role:service` |
| `service_or_admin` | `rule:service_api or rule:context_is_admin` |

See [Nova base rules].

## Route rules

Reads use `project_reader_or_admin` and changes use
`project_member_or_admin`, except where the table says otherwise.

| Routes | Rules | Source |
|---|---|---|
| `GET /servers`, `GET /servers/detail`, `GET /servers/{id}` | `os_compute_api:servers:index`, `:detail`, `:show` | [Nova server policies] |
| `GET /servers` and `/servers/detail` with `all_tenants` | `os_compute_api:servers:index:get_all_tenants`, `:detail:get_all_tenants`: `context_is_admin` | [Nova server policies] |
| `GET /servers` and `/servers/detail` with `project_id` or `tenant_id` | `os_compute_api:servers:allow_all_filters`: `context_is_admin` | [Nova server policies] |
| `OS-EXT-SRV-ATTR:host` in `GET /servers/{id}` and `/servers/detail` | `os_compute_api:os-extended-server-attributes`: `context_is_admin` | [Nova extended attribute policy] |
| `extra_specs` in the embedded flavor from 2.47 | `os_compute_api:servers:show:flavor-extra-specs` | [Nova server policies] |
| `POST /servers` | `os_compute_api:servers:create`, plus `:create:attach_volume` with block devices, `:create:attach_network` with networks, and `:create:trusted_certs` with `trusted_image_certificates` from 2.63; `compute:servers:create:requested_destination`, `context_is_admin`, with `host` or `hypervisor_hostname` from 2.74; `os_compute_api:servers:create:forced_host`, `context_is_admin`, with a host or node in `availability_zone` | [Nova server policies] |
| `PUT` and `DELETE /servers/{id}` | `os_compute_api:servers:update`, `:delete` | [Nova server policies] |
| Actions `os-start`, `os-stop`, `reboot`, `resize`, `confirmResize`, `revertResize`, `rebuild`, `createImage` | `os_compute_api:servers:start`, `:stop`, `:reboot`, `:resize`, `:confirm_resize`, `:revert_resize`, `:rebuild`, `:create_image` | [Nova server policies] |
| `rebuild` with `trusted_image_certificates` from 2.63 | `os_compute_api:servers:rebuild:trusted_certs` | [Nova server policies] |
| Actions `pause`, `unpause`, `suspend`, `resume`, `lock`, `unlock` | `os_compute_api:os-pause-server:*`, `os_compute_api:os-suspend-server:*`, `os_compute_api:os-lock-server:lock` and `:unlock` | [Nova pause policies], [Nova suspend policies], [Nova lock policies] |
| Actions `shelve`, `unshelve` | `os_compute_api:os-shelve:shelve`, `:unshelve` | [Nova shelve policies] |
| Action `unshelve` with `host` | `os_compute_api:os-shelve:unshelve_to_host`: `context_is_admin` | [Nova shelve policies] |
| Action `shelveOffload` | `os_compute_api:os-shelve:shelve_offload`: `context_is_admin` | [Nova shelve policies] |
| Actions `rescue`, `unrescue` | `os_compute_api:os-rescue`, `os_compute_api:os-unrescue` | [Nova rescue policies] |
| Action `os-getConsoleOutput` | `os_compute_api:os-console-output`: `project_member_or_admin` | [Nova console output policy] |
| Actions `addSecurityGroup`, `removeSecurityGroup`; `GET /servers/{id}/os-security-groups` | `os_compute_api:os-security-groups:add`, `:remove`, `:list` | [Nova security group policies] |
| `/servers/{id}/metadata` and `/metadata/{key}` | `os_compute_api:server-metadata:index`, `:show`, `:create` (`POST`), `:update_all` (`PUT` collection), `:update`, `:delete` | [Nova metadata policies] |
| `/servers/{id}/ips` and `/ips/{label}` | `os_compute_api:ips:index`, `:show` | [Nova IP policies] |
| `/servers/{id}/os-instance-actions` | `os_compute_api:os-instance-actions:list`, `:show`; the `events` fields check `:events` and `:events:details`, `context_is_admin` | [Nova instance action policies] |
| `/servers/{id}/tags` and `/tags/{tag}` | `os_compute_api:os-server-tags:index`, `:show`, `:update_all` (`PUT` collection), `:update`, `:delete_all` (`DELETE` collection), `:delete` | [Nova server tag policies] |
| `/servers/{id}/topology` | `compute:server:topology:index`; `compute:server:topology:host:index`, `context_is_admin`, adds the host NUMA details | [Nova server topology policies] |
| `/servers/{id}/os-interface` | `os_compute_api:os-attach-interfaces:list`, `:show`, `:create`, `:delete` | [Nova interface policies] |
| `/servers/{id}/os-volume_attachments` | `os_compute_api:os-volumes-attachments:index`, `:show`, `:create`, `:delete`; `PUT` checks `:update`, or `:swap`, `service_or_admin`, below 2.85 or for another `volumeId` | [Nova volume attachment policies] |
| `/os-keypairs` | `os_compute_api:os-keypairs:index`, `:create`, `:show`, `:delete`: `(rule:context_is_admin) or user_id:%(user_id)s` | [Nova key pair policies] |
| `/os-server-groups` | `os_compute_api:os-server-groups:index`, `:show`, `:create`, `:delete`; `all_projects` from an administrator also `:index:all_projects` | [Nova server group policies] |
| `GET /flavors/{id}/os-extra_specs` and `/os-extra_specs/{key}` | `os_compute_api:os-flavor-extra-specs:index`, `:show` | [Nova extra spec policies] |
| `extra_specs` in flavor views from 2.61 | `os_compute_api:os-flavor-extra-specs:index` | [Nova extra spec policies] |
| `POST /flavors/{id}/os-extra_specs`; `PUT` and `DELETE /os-extra_specs/{key}` | `os_compute_api:os-flavor-extra-specs:create`, `:update`, `:delete`: `context_is_admin` | [Nova extra spec policies] |
| `POST /flavors`; `PUT` and `DELETE /flavors/{id}` | `os_compute_api:os-flavor-manage:create`, `:update`, `:delete`: `context_is_admin` | [Nova flavor manage policies] |
| `GET /flavors/{id}/os-flavor-access` | `os_compute_api:os-flavor-access`: `context_is_admin` | [Nova flavor access policies] |
| Flavor actions `addTenantAccess`, `removeTenantAccess` | `os_compute_api:os-flavor-access:add_tenant_access`, `:remove_tenant_access`: `context_is_admin` | [Nova flavor access policies] |
| `GET /limits` | `os_compute_api:limits`: `@`; with `tenant_id`, also `os_compute_api:limits:other_project`: `context_is_admin` | [Nova limits policies] |
| `GET /os-quota-sets/{project_id}`, `/detail` | `os_compute_api:os-quota-sets:show`, `:detail` | [Nova quota set policies] |
| `GET /os-quota-sets/{project_id}/defaults` | `os_compute_api:os-quota-sets:defaults`: `@` | [Nova quota set policies] |
| `PUT` and `DELETE /os-quota-sets/{project_id}` | `os_compute_api:os-quota-sets:update`, `:delete`: `context_is_admin` | [Nova quota set policies] |
| `GET` and `PUT /os-quota-class-sets/{class}` | `os_compute_api:os-quota-class-sets:show`, `:update`: `context_is_admin` | [Nova quota class policies] |
| `POST /os-server-external-events` | `os_compute_api:os-server-external-events:create`: `service_or_admin` | [Nova external event policies] |
| `GET /os-services`; `PUT /os-services/{action}` and `/os-services/{service_id}` | `os_compute_api:os-services:list`, `:update`: `context_is_admin` | [Nova service policies] |
| `GET /os-availability-zone`, `/detail` | `os_compute_api:os-availability-zone:list`: `@`; `:detail`: `context_is_admin` | [Nova availability zone policies] |
| `GET /os-hypervisors`, `/detail`, `/{id}`, `/statistics`, `/{pattern}/search`, `/{pattern}/servers`, `/{id}/uptime` | `os_compute_api:os-hypervisors:list`, `:list-detail`, `:show`, `:statistics`, `:search`, `:servers`, `:uptime`: `context_is_admin` | [Nova hypervisor policies] |
| `GET /os-migrations` | `os_compute_api:os-migrations:index`: `project_manager_or_admin`; `:index:all_projects` unless `project_id` is the token's project and `:index:host` for host fields: `context_is_admin` | [Nova migration policies] |
| `GET /servers/{id}/migrations`, `/{migration_id}` | `os_compute_api:servers:migrations:index`: `project_manager_or_admin`; `:show`: `context_is_admin` | [Nova server migration policies] |

Flavor show and list have no policy rule in Nova and accept any token.
A token without `is_admin` sees only public flavors and private flavors
granted to its project. See [Private flavor
visibility](compute-flavors.md#private-flavor-visibility).

## Order and targets

Nova validates the request body and query, loads the target, and then
checks the rule:

- Server routes load the server first. A token without `is_admin` sees
  only its own project's servers, so another project's server returns
  `404`, as an unknown ID does. A server [held in
  `BUILD`](compute-servers.md#wait-for-the-server) is
  different: Nova reads it from its build request for any token, so the
  rule refuses with `403`. An administrator's
  `os-resetState` ends this, because a server that can be reset is in its cell.
  The rule target is the server's `project_id`
  and `user_id`. See [Nova instance lookup] and [Nova user context].
- Server tag routes look up the server's project mapping instead, so
  their rule targets the owning project and another project's server
  returns the policy `403` to a non-admin token. See [Server
  tags](compute-microversion-changes.md#server-tags).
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
- Quota set rules target the `{project_id}` in the path, so a reader can
  read its own project's quotas and gets `403` for another project.
  Quota class rules use an empty target. Quota set and class `PUT` check
  their rule after the body schema. See [Compute
  quotas](compute-quotas.md#policy-and-project-checks).
- Server external events check their rule with an empty target after the
  body schema and then look up each event's server. See [Server external
  events](compute-external-events.md).

A denied rule returns `403`:

```json
{"forbidden":{"code":403,"message":"Policy doesn't allow os_compute_api:servers:stop to be performed."}}
```

A token outside the rule's scope gets the same response. See [Nova
policy error].

## Roles in practice

A `reader`-only token in the project can read its servers, metadata,
addresses, actions, interfaces, attachments, server groups, extra specs,
limits, quotas, and zones, and gets `403` for every change, including creates.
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

## List servers in all projects

`GET /servers` and `GET /servers/detail` accept `all_tenants`,
`project_id`, and `tenant_id`. In Gophercloud v2.15.0, set
`servers.ListOpts.AllTenants` and `TenantID` and use an administrator
token, such as one from [Administrator tokens](identity.md#administrator-tokens).

Nova handles the parameters in this order:

1. The `index` or `detail` rule.
2. `allow_all_filters`. A token that fails it has `project_id` and
   `tenant_id` removed without an error.
3. A `status` that names no Nova server status returns
   `{"servers":[]}`.
4. `all_tenants`. An empty value enables it. Otherwise the value, with
   surrounding whitespace removed and case ignored, must be one of `1`,
   `t`, `true`, `on`, `y`, `yes`, `0`, `f`, `false`, `off`, `n`, or `no`.
   Any other value returns `400`:

   ```json
   {"badRequest":{"code":400,"message":"Unrecognized value 'maybe', acceptable values are: '0', '1', 'f', 'false', 'n', 'no', 'off', 'on', 't', 'true', 'y', 'yes'"}}
   ```

5. With a true `all_tenants`, `index:get_all_tenants` or
   `detail:get_all_tenants`. A token without `admin` gets the policy
   refusal above, so `all_tenants` is refused rather than ignored.
6. The `limit` checks described in [Pagination](compute-pagination.md).

With a true `all_tenants`, the list covers every project. `project_id`
or `tenant_id` then selects one project, and when both are given the
later one in the query wins. Without `all_tenants`, both are ignored and
the list covers the token's project. Pagination, `changes-since`, and the
`name`, `status`, `image`, `flavor`, and `ip` filters work the same
across projects, and `servers_links` keeps `all_tenants` in the query.
See the [Nova server list], [Nova all_tenants parser], [oslo.utils
boolean parser], and [Nova list filter mapping].

## Domain- and system-scoped tokens

Nova accepts tokens scoped to a domain or to the system and gives them no
project. Every route rule then fails its scope check and returns the
policy refusal above, for example `os_compute_api:servers:index` for a
server list. Where Nova loads a resource before the rule, the lookup
decides first:

- An unknown server ID returns `404`.
- An existing server returns `403` with `{"forbidden":{"code":403,"message":"Forbidden"}}`
  for a token without `admin`, because Nova's database refuses a
  context that has neither a project nor `is_admin`. A token with `admin`
  loads the server and gets the policy refusal.
- A server group, which Nova filters by project, returns `404` for a
  token without `admin`.

Flavor lists have no rule and return public flavors. A flavor read has no
rule either, but Nova's database refuses it with the same `Forbidden` body
for a token without `admin`. Requests
under a project-qualified URL return `400` because the URL project does
not match the token. See [Nova instance lookup], [Nova database context
check], and [Nova policy authorize].

### Unscoped tokens

An [unscoped token](identity-unscoped.md) passes the scope check as a project
scope without a project or a role. The rules open to any user therefore
pass: extensions, availability zones, floating IP pools, default quotas, and,
for the token's own user, key pairs. Key pairs are listed, shown, and
deleted. Creating one, and reading limits, returns `403` `Forbidden`, because
Nova's quota query needs a project. Every other request is refused as for a
domain token without `admin`, with the rule's refusal where no lookup comes
first. See the [Nova key pair rules] and [Nova flavor lookup].

[Nova key pair rules]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/policies/keypairs.py#L24-L69
[Nova flavor lookup]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/flavor.py#L314-L326

## Locks

Nova skips the lock check for callers with `is_admin`, so a token with
`admin` can stop, start, reboot, pause, unpause, suspend, resume, rescue,
unrescue, resize, confirm or revert a resize, rebuild, shelve, unshelve,
and delete a locked server, change its metadata, and attach or detach its
volumes and interfaces. Other callers get `409` `Instance {id} is
locked`. See [Nova lock check].

Nova records whether the owner project or an administrator from another
project set a lock. The owner's repeated `lock` does nothing, while an
administrator's `lock` replaces the owner's lock. `unlock` by a caller
other than the one recorded also needs
`os_compute_api:os-lock-server:unlock:unlock_override`, which only
`context_is_admin` passes, so the owner cannot unlock an administrator's
lock. See [Nova lock handler] and [Nova lock API].

## Admin-only fields

At microversion 2.1, `GET /servers/{id}` and `GET /servers/detail` add
`OS-EXT-SRV-ATTR:host`, `OS-EXT-SRV-ATTR:hypervisor_hostname`, and
`OS-EXT-SRV-ATTR:instance_name` for a token that passes
`os_compute_api:os-extended-server-attributes`. The host and the
hypervisor host name are `sandstack` for a scheduled server and `null` for
a server that was never scheduled or is offloaded. The instance name is
`instance-` followed by a number in eight hexadecimal digits, such as
`instance-00000001` for the fixture server. Rename and rebuild responses do not add them.
See the [Nova server view].

## Admin-only routes

- `shelveOffload` by an administrator checks Nova's `SHELVED` state.
  SandStack offloads shelved servers at once, so unless Cinder [refused a
  volume](compute-shelve.md#volumes-that-cinder-refuses) the request returns
  `409` with `Cannot 'shelveOffload' instance {id} while it is in
  vm_state {state}`. See [Shelve](compute-shelve.md#offload-a-shelved-server).
- `GET /limits?tenant_id=` by an administrator returns the named
  project's limits and usage. See [Limits](compute-limits.md).
- Quota set changes and deletions, and quota class reads and changes.
  See [Compute quotas](compute-quotas.md).
- `GET /os-availability-zone/detail` lists zones with their hosts. See
  [Availability zones](compute-availability-zones.md#list-zones-with-hosts).
- Flavor create, description update, delete, access lists and changes,
  and extra spec writes by an administrator. See [Flavor
  management](compute-flavors.md).

## Omissions

- `host_status` needs microversion 2.16 and the key pair `user_id`
  parameter needs 2.10. Below them the key pair rules are evaluated only
  for the token's own user. See [Host status](compute-microversion-changes.md#host-status)
  and [Key pairs of other users](compute-microversion-changes.md#key-pairs-of-other-users).
- The `traceback` that `os_compute_api:os-instance-actions:events` exposes
  is always `null`. See [Action events](compute-actions.md#action-events).
- `os_compute_api:servers:create_image:allow_volume_backed`, which Nova also
  checks for a volume-backed server, has the default of `:create_image`, so
  SandStack does not look it up.
- `network:attach_external_network` and
  `os_compute_api:servers:create:zero_disk_flavor` are applied as their
  `admin` defaults, not looked up as rules. The external network check is
  described in
  [Choose networks](compute-servers.md#choose-networks).

## Verification

Run `go test ./...`. Unit tests in `internal/app/compute` evaluate the
rules for reader, member, manager, admin, domain-, and system-scoped
credentials, including the admin-only flavor, cross-project list, and
extended attribute rules, list servers across projects with filters, and
let an administrator act on a locked server. Raw HTTP tests in
`internal/api/server` check reader-only refusals with the exact body, the
lookup order, admin access to another project's server, the
`unlock_override` rule, the admin-only limits, quota, and `shelveOffload` paths,
member refusals for each flavor management rule, `all_tenants` parsing,
refusals, filters, and paging, `OS-EXT-SRV-ATTR:host`, admin actions on a
locked server, and domain- and system-scoped tokens. A Gophercloud
v2.15.0 test lists servers with `AllTenants` and `TenantID` using an
administrator token.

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
[Nova external event policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/server_external_events.py
[Nova service policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/services.py
[Nova shelve policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/shelve.py
[Nova rescue policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/rescue.py
[Nova console output policy]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/console_output.py
[Nova security group policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/security_groups.py
[Nova metadata policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/server_metadata.py
[Nova IP policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/ips.py
[Nova instance action policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/instance_actions.py
[Nova server topology policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/server_topology.py#L21-L46
[Nova server tag policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/server_tags.py#L20-L93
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
[Nova quota set policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/quota_sets.py
[Nova quota class policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/quota_class_sets.py
[Nova migration policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/migrations.py
[Nova server migration policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/servers_migrations.py
[Nova hypervisor policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/hypervisors.py
[Nova availability zone policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/availability_zone.py
[Nova instance lookup]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L463-L471
[Nova user context]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/context.py#L342-L350
[Nova server group query]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/instance_group.py#L42-L50
[Nova server create]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L773-L808
[Nova limits handler]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/limits.py#L64-L76
[Nova policy error]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/exception.py#L204-L205
[Nova lock handler]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/lock_server.py#L57-L67
[Nova lock API]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5170-L5218
[Nova extended attribute policy]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/extended_server_attributes.py#L23-L70
[Nova server list]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L192-L366
[Nova all_tenants parser]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L504-L519
[oslo.utils boolean parser]: https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/strutils.py#L187-L226
[Nova list filter mapping]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3264-L3270
[Nova database context check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1397-L1402
[Nova lock check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L246-L252
[Nova server view]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L355-L388
