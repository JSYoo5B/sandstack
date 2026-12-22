# QoS policies in the Networking sandbox

[Networking sandbox](network.md)

The sandbox stores QoS policies and their bandwidth limit rules. Gophercloud
v2.15.0 serves them through the `policies`, `rules`, and `ruletypes` packages
under `openstack/networking/v2/extensions/qos`. The behavior follows the
[definition], the [service plugin], and the [policy rules].

The `qos` extension is not listed by `GET /network/v2.0/extensions`, because
networks and ports do not accept `qos_policy_id`.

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

## Lists

Policy lists accept `id`, `name`, `description`, `shared`, `project_id`,
`tenant_id`, `fields`, `limit`, `marker`, `page_reverse`, and one `sort_key`
of `id`, `name`, `project_id`, or `tenant_id` with `sort_dir=asc` or
`desc`. Rule lists accept the rule attributes and the same paging parameters.
Rule type lists accept `type` and `fields`. Other parameters return `400`.

## Access

A project sees its own policies and shared ones. `admin` and `service` see
every policy. Creating, changing, and deleting a policy or a rule needs the
`manager` role in the owning project or `admin`. Only the owner and
administrators read rules on the rule routes; another project gets an empty
list there, although the shared policy body lists them. Listing rule types
needs the `reader` role. See [Networking policy](network-policy.md).

## Not supported

- `qos_policy_id` on networks, ports, routers, and floating IPs, so no policy
  is ever in use.
- DSCP marking, minimum bandwidth, and packet rate rules, and the rule
  direction attribute.
- Default policies (`is_default`), rule type details, policy tag routes, and
  tags on create.
- RBAC policies for `qos_policy` objects.
- Bulk create.

[definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos.py
[service plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/qos_plugin.py
[policy rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/qos.py
