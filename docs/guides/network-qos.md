# QoS policies in the Networking sandbox

[Networking sandbox](network.md)

The sandbox stores QoS policies and their bandwidth limit rules. Gophercloud
v2.15.0 serves them through the `policies`, `rules`, and `ruletypes` packages
under `openstack/networking/v2/extensions/qos`. The behavior follows the
[definition], the [service plugin], and the [policy rules].

The `qos` extension is not listed by `GET /network/v2.0/extensions`, because
the DSCP marking and minimum bandwidth rule routes it defines are missing.

| Request | Result |
| --- | --- |
| `GET /network/v2.0/qos/policies` | Lists the visible policies. |
| `POST /network/v2.0/qos/policies` | Creates a policy and returns `201`. |
| `GET /network/v2.0/qos/policies/{id}` | Shows one policy. |
| `PUT /network/v2.0/qos/policies/{id}` | Changes `name`, `description`, or `shared`. |
| `DELETE /network/v2.0/qos/policies/{id}` | Deletes the policy and its rules and returns `204`. |
| `GET`, `POST /network/v2.0/qos/policies/{id}/bandwidth_limit_rules` | Lists or creates rules. |
| `GET`, `PUT`, `DELETE .../bandwidth_limit_rules/{rule_id}` | Shows, changes, or deletes a rule. |
| `GET /network/v2.0/qos/rule-types` | Lists `bandwidth_limit`. |

A policy reports `id`, `name`, `description`, `shared`, `project_id`,
`tenant_id`, `rules`, `tags`, `created_at`, `updated_at`, and
`revision_number`. Each entry of `rules` carries `id`, `qos_policy_id`,
`max_kbps`, `max_burst_kbps`, `direction` (always `egress`), and `type`.
Creating, changing, or deleting a rule raises the policy's revision number.

## Bandwidth limit rules

A rule reports `id`, `max_kbps`, and `max_burst_kbps`. Both rates are integers
from 0 to 2147483647. `max_kbps` is required on create and `max_burst_kbps`
defaults to 0. A policy holds one bandwidth limit rule; creating another
returns `409 QoSRulesConflict`.

| Case | Response |
| --- | --- |
| The policy does not exist or is not visible | `404 QosPolicyNotFound` |
| The policy has no such rule | `404 QosRuleNotFound` |

## Networks and ports

Network and port bodies report `qos_policy_id`, which is `null` when no policy
is bound. Create and update requests take a policy ID or `null`, and Gophercloud
sends it with the `policies` request extensions. A project binds its own and
shared policies. Binding changes raise the network's or port's revision number
on update. Lists do not filter by `qos_policy_id`, as upstream does not declare
it as a filter. See the [core extension] and the [RBAC checks].

| Case | Response |
| --- | --- |
| The policy does not exist or is not visible | `404 QosPolicyNotFound` |
| An update replaces a policy the caller cannot see | `403 PolicyRemoveAuthorizationError` |
| Deleting a bound policy | `409 QosPolicyInUse` |
| Unsharing a bound policy, even one bound only by its owner | `409 RbacPolicyInUse` |

## Lists

Policy lists accept `id`, `name`, `description`, `shared`, `project_id`,
`tenant_id`, `fields`, `limit`, `marker`, `page_reverse`, and
[sort pairs](network.md#sort-a-list). Rule lists accept the rule attributes
and the same paging parameters. Rule type lists accept `type` and `fields`.
Other parameters return `400`.

## Access

A project sees its own policies and shared ones. `admin` and `service` see
every policy. Creating, changing, and deleting a policy or a rule needs the
`manager` role in the owning project or `admin`. Only the owner and
administrators read rules on the rule routes; another project gets an empty
list there, although the shared policy body lists them. Listing rule types
needs the `reader` role. See [Networking policy](network-policy.md).

## Not supported

- `qos_policy_id` on routers and floating IPs, and `qos_network_policy_id` on
  ports.
- Applying rules to traffic.
- DSCP marking, minimum bandwidth, and packet rate rules, and the rule
  direction attribute.
- Default policies (`is_default`), rule type details, policy tag routes, and
  tags on create.
- RBAC policies for `qos_policy` objects.

[definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos.py
[service plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/qos_plugin.py
[policy rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/qos.py
[core extension]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/core_extensions/qos.py
[RBAC checks]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/rbac_db.py
