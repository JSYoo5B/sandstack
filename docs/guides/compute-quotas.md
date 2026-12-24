# Quotas in the Compute sandbox

[Compute sandbox](compute.md)

Use an administrator token to change a project's Nova quota limits, and
the project token from the [Identity fixture](identity.md) to read them
and to observe refused creates. This guide follows Nova at commit
`441df858f0e2ac98f571143797c17c40e5bf21a4` with its default
`DbQuotaDriver`, for microversions 2.1 to 2.104.

## Routes

The routes exist under the projectless and the project-scoped Compute
URL. `{project_id}` is the project whose limits are read or changed. See
the [Nova quota set controller] and [Nova quota class controller].

| Route | Result |
|---|---|
| `GET /os-quota-sets/{project_id}` | `200` with the project's limits and `id` |
| `GET /os-quota-sets/{project_id}/detail` | `200` with `limit`, `in_use`, and `reserved` per resource and `id` |
| `GET /os-quota-sets/{project_id}/defaults` | `200` with the default limits and `id` |
| `PUT /os-quota-sets/{project_id}` | `200` with the resulting limits, without `id` |
| `DELETE /os-quota-sets/{project_id}` | `202` with an empty body |
| `GET /os-quota-class-sets/{class}` | `200` with the class limits and `id` |
| `PUT /os-quota-class-sets/{class}` | `200` with the resulting class limits, without `id` |

In Gophercloud v2.15.0, `quotasets.Get`, `GetDetail`, `Update`, and
`Delete` send the quota set requests. `UpdateOpts` omits `force` unless it
is true. See [Gophercloud quota sets].

## Resources and defaults

Keys appear in Nova's sorted resource order. Every `reserved` is `0`.

| Key | Default | From microversion 2.36 | From microversion 2.57 |
|---|---|---|---|
| `cores` | 20 | Present | Present |
| `fixed_ips` | -1 | Absent | Absent |
| `floating_ips` | -1 | Absent | Absent |
| `injected_file_content_bytes` | 10240 | Present | Absent |
| `injected_file_path_bytes` | 255 | Present | Absent |
| `injected_files` | 5 | Present | Absent |
| `instances` | 10 | Present | Present |
| `key_pairs` | 100 | Present | Present |
| `metadata_items` | 128 | Present | Present |
| `ram` | 51200 | Present | Present |
| `security_group_rules` | -1 | Absent | Absent |
| `security_groups` | -1 | Absent | Absent |
| `server_group_members` | 10 | Present | Present |
| `server_groups` | 10 | Present | Present |

The values are the defaults of Nova's `[quota]` options. The four
nova-network resources have no option and default to `-1`. Nova removed
the `networks` key before this commit, so no microversion returns or
accepts it. From 2.57 quota set and quota class responses omit the
`injected_file*` keys, and `PUT` refuses them with the additional
property error. See [Nova quota defaults], [Nova quota resources], and the
[Nova quota set schemas].

Below 2.50, the quota class routes return the four nova-network keys and
omit `server_groups` and `server_group_members`. From 2.50 they return
`server_groups` and `server_group_members` and omit `fixed_ips`,
`floating_ips`, `security_groups`, and `security_group_rules`, and
`PUT /os-quota-class-sets/{class}` refuses those four keys with the
additional property error. See the [Nova quota class controller] and
[Nova quota class schemas].

## Limits and their sources

A limit comes from the first source that sets it:

1. For a `user_id` read, the user's own limit in the project.
2. The project's limit.
3. The `default` quota class.
4. Nova's default from the table above.

`/defaults` returns the `default` class over Nova's defaults and ignores
project and user limits. Another class name only stores and returns its
own limits, falling back to Nova's defaults rather than the `default`
class, and it never applies to a project, because Keystone tokens carry
no quota class. `PUT /os-quota-class-sets/default` therefore changes the
defaults of every project that has no limit of its own. See [Nova quota
lookup].

[Limits](compute-limits.md) read the same project limits.

## Read usage

`/detail` counts `in_use` for the project, or for one user in the project
with `user_id`:

- `instances`, `cores`, and `ram` count servers in every state with
  their current flavor.
- `server_groups` counts the project's or the user's server groups.
- `key_pairs` and `server_group_members` always report `0`, as do the
  resources without a counter.

See [Nova quota usage].

## The user_id query

`user_id` selects one user's limits in the project. `GET` on the quota
set, `PUT`, and `DELETE` use the first non-empty value. `/detail` uses the
last value, and an empty last value selects the project. Other query
parameters are ignored, as Nova's schemas allow below 2.75. From 2.75 they
return `400` on these routes; see [2.75 cleanups](compute-microversion-changes.md#api-cleanups). See the [Nova
quota set controller].

## Change limits

`PUT` takes `{"quota_set":{...}}`. Each value is an integer or a string of
digits with an optional leading `-`, from `-1` (unlimited) to
`2147483647`. `force` takes a boolean or one of Nova's boolean strings.
Errors follow Nova's validator, for example:

| Body | `400` message |
|---|---|
| `{"quota":{}}` | `'quota_set' is a required property` |
| `{"quota_set":{"cores":"abc"}}` | `Invalid input for field/attribute cores. Value: abc. 'abc' does not match '^-?[0-9]+$'` |
| `{"quota_set":{"cores":-2}}` | `Invalid input for field/attribute cores. Value: -2. -2 is less than the minimum of -1` |
| `{"quota_set":{"networks":1}}` | `Invalid input for field/attribute quota_set. Value: {'networks': 1}. Additional properties are not allowed ('networks' was unexpected)` |

From 2.36 the four nova-network keys get the same additional property
error, and from 2.57 the three `injected_file*` keys do too. See the [Nova quota set schemas] and [Nova validator].

Unless `force` is true, every value is checked before any is stored. A
project limit must be at least the larger of the project's usage and the
sum of the user limits stored in the project. A user limit must be at
least the user's usage and at most the project limit minus the other
users' stored limits. `-1` counts as unlimited on either side. Failures
return `400`:

```text
Quota limit 0 for instances must be greater than or equal to already used and reserved 1.
Quota limit 21 for cores must be less than or equal to 20.
```

With `user_id`, `fixed_ips` and `floating_ips` are stored as project
limits, as Nova keeps them per project. See [Nova settable quotas], [Nova
quota limit check], and [Nova per-project quotas].

`PUT /os-quota-class-sets/{class}` takes `{"quota_class_set":{...}}` with
the same values except `force`, stores them without range checks, and
returns `400` `quota_class_name has {n} characters, more than 255.` for a
longer class name. See the [Nova quota class controller].

`DELETE` without `user_id` removes the project's limits and every user
limit in the project. With `user_id` it removes only that user's limits.
See [Nova quota deletion].

## Policy and project checks

| Route | Rule |
|---|---|
| Quota set `GET` and `/detail` | `os_compute_api:os-quota-sets:show`, `:detail`: `project_reader_or_admin` |
| `/defaults` | `os_compute_api:os-quota-sets:defaults`: `@` |
| Quota set `PUT`, `DELETE` | `os_compute_api:os-quota-sets:update`, `:delete`: `context_is_admin` |
| Quota class `GET`, `PUT` | `os_compute_api:os-quota-class-sets:show`, `:update`: `context_is_admin` |

The quota set target is `{project_id}`, so a reader of the project can
read its own limits and gets `403` for another project. The quota class
target is empty. `PUT` checks its rule after the body schema. See [Nova
quota set policies], [Nova quota class policies], and [Compute
policy](compute-policy.md).

After the rule, every quota set route except `DELETE` looks up
`{project_id}` in Keystone with the caller's token. An administrator gets
`400` `Project ID {project_id} is not a valid project.` for an unknown
project. Keystone refuses other tokens a lookup outside their project,
which Nova accepts, so `/defaults` returns `200` for any project ID. See
[Nova project check].

## Enforcement

SandStack checks the stored limits on these paths. Every refusal except
that of `revertResize` returns `403` with
`{"forbidden":{"code":403,"message":...}}`, because Nova converts each of
those over-quota errors to `HTTPForbidden` at this commit.

| Path | Resources | Message |
|---|---|---|
| `POST /servers` | `instances`, `cores`, `ram` | `Quota exceeded for {resources}: Requested {requested}, but already used {used} of {limits} {resources}` |
| `resize` action | added `cores` and `ram` | Same format with the added amount as requested |
| `revertResize` action after a downsize | returned `cores` and `ram` | `500`, see [Confirm or revert](compute-resize.md#confirm-or-revert) |
| `POST /os-keypairs` | `key_pairs` | `Quota exceeded, too many key pairs.` |
| `POST /os-server-groups` | `server_groups` | `Quota exceeded, too many server groups.` |
| `POST /servers` into a server group | `server_group_members` | `Quota exceeded, too many servers in group` |
| Server create, rebuild, and metadata writes | `metadata_items` | `Maximum number of metadata items exceeds {limit}` |
| `createImage` below 2.39 | `metadata_items` | `Image metadata limit exceeded` |

For example, with `instances` set to `1` and the fixture server running,
`POST /servers` returns:

```json
{"forbidden":{"code":403,"message":"Quota exceeded for instances: Requested 1, but already used 1 of 1 instances"}}
```

Multiple exceeded resources are joined with `, ` in sorted order. See the
[Nova instance quota check], [Nova over-quota message], [Nova server
create quota], [Nova resize quota], [Nova resize refusal], [Nova key pair
quota], [Nova key pair refusal], [Nova server group quota], [Nova member
quota], [Nova metadata quota], and [Nova over-quota errors].

The checks follow Nova's project and user rules:

- Server create checks the project's `instances`, `cores`, and `ram`. When
  the user has a limit of its own for any of them, it also checks the
  user's servers against the user's limits, and the message reports the
  user's usage and limits when a user limit is exceeded.
- Resize checks only an increase in vCPUs or RAM. It counts the server's
  project and user and checks both limits.
- Key pairs count the target user's key pairs and check the smaller of
  the project and user limits of the token's project and user. A `-1` on
  either side makes the smaller value `-1`, so it is unlimited.
- Server groups check the project's and the user's group counts.
- Server group members count the user's servers in the group and check
  the smaller of the project and user limits.
- Metadata checks the project and user limits of the token's project and
  reports the project limit.

With Nova's default configuration, quotas never refuse two other actions:

- `unshelve` ignores the limits. Nova checks it only with
  `[quota]count_usage_from_placement`, which defaults to `False`, or the
  unified limits driver. By default a `SHELVED_OFFLOADED` server keeps
  counting toward `instances`, `cores`, and `ram`. See the [Nova unshelve
  quota check], [Nova unshelve recheck], [Nova placement usage option], and
  [Nova quota driver option].
- `restore` checks the quota only after it finds the server `SOFT_DELETED`.
  With the default `reclaim_instance_interval` of `0` no server reaches that
  state, so [`restore`](compute.md#force-delete-and-restore) returns `409`
  first. With [soft deletion](compute-servers.md#soft-deletion) enabled,
  exceeding the quota returns `403`. See the [Nova restore quota check] and [Nova reclaim option].

These two rules follow Nova at commit
`f965b100c43f86fb9a92da68223ce60fce532bcb`.

Concurrent server creates and resizes are admitted one at a time, so
together they stay within the limits.

## Reset

`POST /_sandstack/reset` removes every stored project, user, and class
limit, so all routes return the defaults again. See [Reset](reset.md).

## Omissions

- A resize that exceeds a limit for a resource it does not increase
  returns `500`, as the absent requested amount makes Nova's message
  fail.
- Nova's quota recheck after creating a server or group member is not
  modelled.
- The nova-network limits are stored and returned but not enforced, as Nova
  does not count those resources. The injected file limits apply to
  [personality files](compute-servers.md#personality-files).
- Unified limits, the no-op quota driver, and
  `count_usage_from_placement` are not modelled.

## Verification

Run `go test ./...`. Unit tests in `internal/app/compute` check the limit
sources, the default class, usage counts, the minimum and maximum checks,
`force`, deletion and reset, and the server create, resize, key pair,
server group, and metadata refusals with their messages. Raw HTTP tests
in `internal/api/server` check the exact v2.1 and v2.36 bodies and key
order, the validation messages, policy refusals for members and readers,
the project check, `user_id` handling, quota class bodies, reset, and the
`403` refusals and `/limits` values after a change. They also check that a
shelved server still counts, that it unshelves with every limit at `0`,
and that `restore` returns its state `409` there. A Gophercloud v2.15.0
test reads, updates, and deletes a quota set with an administrator token
from `POST /_sandstack/identity/admin-token` and checks that a member's
server create is refused while the limit is lowered.

[Nova quota set controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L49-L257
[Nova quota class controller]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_classes.py#L48-L152
[Nova quota set schemas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/quota_sets.py#L19-L292
[Nova quota class schemas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/quota_classes.py#L19-L164
[Nova validator]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/validators.py#L258-L346
[Nova quota defaults]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conf/quota.py#L57-L183
[Nova quota resources]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L1417-L1447
[Nova quota lookup]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L58-L144
[Nova quota usage]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L146-L205
[Nova settable quotas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L300-L349
[Nova quota limit check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L64-L79
[Nova per-project quotas]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L152
[Nova quota deletion]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/quotas.py#L148-L170
[Nova quota set policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/quota_sets.py
[Nova quota class policies]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/quota_class_sets.py
[Nova project check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/identity.py#L26-L64
[Nova instance quota check]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L1134-L1230
[Nova over-quota message]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L1233-L1243
[Nova server create quota]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L834-L836
[Nova resize quota]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4093-L4140
[Nova resize refusal]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1178-L1180
[Nova unshelve quota check]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4817-L4851
[Nova unshelve recheck]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L1143-L1155
[Nova placement usage option]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conf/quota.py#L234-L271
[Nova quota driver option]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conf/quota.py#L184-L200
[Nova restore quota check]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2825-L2833
[Nova reclaim option]: https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conf/compute.py#L1155-L1168
[Nova key pair quota]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L7203-L7211
[Nova key pair refusal]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/keypairs.py#L102-L103
[Nova server group quota]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_groups.py#L222-L231
[Nova member quota]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1576-L1587
[Nova metadata quota]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L530-L546
[Nova over-quota errors]: https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/exception.py#L1380-L1428
[Gophercloud quota sets]: https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/quotasets/requests.go
