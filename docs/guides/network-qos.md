# QoS policies in the Networking sandbox

[Networking sandbox](network.md)

The sandbox stores QoS policies with their bandwidth limit, DSCP marking,
minimum bandwidth, minimum packet rate, and packet rate limit rules. Gophercloud
v2.15.0 serves them through the `policies`, `rules`, and `ruletypes` packages
under `openstack/networking/v2/extensions/qos`. It has no calls for the packet
rate rules. The behavior follows the [definition], the [service plugin], and
the [policy rules].

`GET /network/v2.0/extensions` lists the `qos`, `qos-default`,
`qos-bw-limit-direction`, `qos-bw-minimum-ingress`, `qos-rules-alias`,
`qos-rule-type-details`, `qos-rule-type-filter`, `qos-port-network-policy`,
`qos-fip`, `qos-fip-network-policy`, `qos-gateway-ip`, `qos-pps`,
`qos-pps-minimum`, and `qos-pps-minimum-rule-alias` extensions.

| Request | Result |
| --- | --- |
| `GET /network/v2.0/qos/policies` | Lists the visible policies. |
| `POST /network/v2.0/qos/policies` | Creates a policy and returns `201`. |
| `GET /network/v2.0/qos/policies/{id}` | Shows one policy. |
| `PUT /network/v2.0/qos/policies/{id}` | Changes `name`, `description`, `shared`, or `is_default`. |
| `DELETE /network/v2.0/qos/policies/{id}` | Deletes the policy and its rules and returns `204`. |
| `GET`, `POST /network/v2.0/qos/policies/{id}/{type}_rules` | Lists or creates rules of a type. |
| `GET`, `PUT`, `DELETE .../{type}_rules/{rule_id}` | Shows, changes, or deletes a rule. |
| `GET`, `PUT`, `DELETE /network/v2.0/qos/alias-{type}-rules/{rule_id}` | The same rule without its policy ID, with `_` written as `-`. |
| `GET /network/v2.0/qos/rule-types` | Lists the three rule types that OVN applies. |
| `GET /network/v2.0/qos/rule-types/{type}` | Shows one rule type to administrators. |

A policy reports `id`, `name`, `description`, `shared`, `is_default`,
`project_id`, `tenant_id`, `rules`, `tags`, `created_at`, `updated_at`, and
`revision_number`. Each entry of `rules` carries `id`, `qos_policy_id`,
`type`, and the attributes of its type. Bandwidth limit and minimum bandwidth
entries include `direction`. As in [Neutron][tag attributes], a create or
update refuses `tags`; set them through the [tag routes](network-tags.md).
Creating, changing, or deleting a rule raises the policy's revision number.

## Rules

| Type | Attributes besides `id` | Required on create |
| --- | --- | --- |
| `bandwidth_limit` | `max_kbps`, `max_burst_kbps` (default 0), `direction` (`egress`, the default, or `ingress`) | `max_kbps` |
| `dscp_marking` | `dscp_mark`: 0, 8, 10 to 40 in steps of 2, 44, 46, 48, or 56 | `dscp_mark` |
| `minimum_bandwidth` | `min_kbps`, `direction` (`egress`, the default, or `ingress`) | `min_kbps` |
| `minimum_packet_rate` | `min_kpps`, `direction` (`egress`, the default, `ingress`, or `any`) | `min_kpps` |
| `packet_rate_limit` | `max_kpps`, `max_burst_kpps` (default 0), `direction` (`egress`, the default, or `ingress`) | `max_kpps` |

Rates are integers from 0 to 2147483647. A policy holds one rule of
each type and direction.

A create also takes the collection, such as
`{"bandwidth_limit_rules":[{"max_kbps":100}]}`. Every item is validated and
authorized first. The rules are then created one by one, and the earlier ones
are deleted if one fails. As in [Neutron's emulated bulk creation], the items
of the response also carry `qos_policy_id` and `type`.

| Case | Response |
| --- | --- |
| A policy created with an empty `project_id` or `tenant_id` | `400 BadRequest`, [from the QoS plugin] |
| The policy does not exist or is not visible | `404 QosPolicyNotFound` |
| The policy has no such rule | `404 QosRuleNotFound` |
| A second rule of the type and direction | `409 QoSRulesConflict` |
| A minimum bandwidth above the bandwidth limit, or the reverse | `409 QoSRuleParameterConflict` |
| A minimum packet rate in direction `any` beside a directed one, or the reverse | `409 QoSRuleParameterConflict` |
| A minimum bandwidth or packet rate change while a server port uses the policy | `501 NotImplementedError` |

Showing a rule type reports `drivers`, the parameters of the [OVN driver],
which is empty for the two packet rate types. `all_rules` adds those two types
to the list, and `all_supported` returns the same three as no filter. Either
flag counts as set even when false, and `type` does not narrow the list.

An alias route reads and changes rules for administrators only. Another caller
who can see the policy gets `500 PolicyCheckError`, because the rules check
the owner of a parent that the route does not name. A missing rule is
`404 QosRuleNotFound` with an empty policy ID. The alias collections are not
served. `packet_rate_limit` has no alias route.

Showing a rule type returns `403 NotAuthorized` to other callers. It also
answers for `packet_rate_limit` and `minimum_packet_rate`, as the upstream
object does, and returns `500` for an unknown type. See the [rule checks].

## Networks and ports

Network and port bodies report `qos_policy_id`, which is `null` when no policy
is bound. Create and update requests take a policy ID or `null`, and Gophercloud
sends it with the `policies` request extensions. A project binds its own and
shared policies. Binding changes raise the network's or port's revision number
on update. Lists do not filter by `qos_policy_id`, as upstream does not declare
it as a filter. See the [core extension] and the [RBAC checks].

Ports also report `qos_network_policy_id`, the policy of their network or
`null`, whether or not the port has its own policy. Everyone who sees the port
sees it, even without access to the policy, and it follows network policy
changes without raising the port's revision number. It is read-only, and lists
neither filter nor sort by it. See the [port attribute] and the
[network binding].

Floating IPs report the same attribute for the policy of their external
network, on the same terms. See the [floating IP attribute] and the
[floating IP extension].

| Case | Response |
| --- | --- |
| The policy does not exist or is not visible | `404 QosPolicyNotFound` |
| An update replaces a policy the caller cannot see | `403 PolicyRemoveAuthorizationError` |
| Deleting a bound policy | `409 QosPolicyInUse` |
| Unsharing a bound policy, even one bound only by its owner | `409 RbacPolicyInUse` |

## Port support

The OVN driver applies rules to `normal` ports only, so a policy with rules
cannot take effect on a port with another `binding:vnic_type`, and it applies
no packet rate rule to any port. These requests return
`409 QosRuleNotSupported` and name the first such rule type and the port:

- creating such a port with its own or its network's policy;
- changing the policy of such a port;
- changing the policy of a network that has such a port without its own;
- creating or updating a rule of a policy that such a port uses.

Creating or changing a network with a packet rate policy returns
`409 QosRuleNotSupportedByNetwork`. Router interface, DHCP, and floating IP
ports are not checked.

A change of `binding:vnic_type` alone is not checked. Only the VIF type counts
once a port is bound, so a `direct` subport of a trunk, which has the VIF type
`ovs`, takes every rule but the packet rate ones. See the
[driver checks] and the [port checks].

## Resource request

Administrators see `resource_request` on a port. It is `null` unless the port's
policy, or else its network's policy, has minimum bandwidth rules. Then it names
the Placement resources that the [QoS plugin] derives from them:

```json
{"request_groups": [{"id": "...",
  "required": ["CUSTOM_PHYSNET_PUBLIC", "CUSTOM_VNIC_TYPE_NORMAL"],
  "resources": {"NET_BW_EGR_KILOBIT_PER_SEC": 1000}}],
 "same_subtree": ["..."]}
```

A network without a physical network requires
`CUSTOM_NETWORK_TUNNEL_PROVIDER` instead. The attribute is read-only and cannot
filter a list. Compute does not allocate these resources when it creates a
server.

[QoS plugin]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/qos/qos_plugin.py#L125-L278

## Floating IPs and router gateways

A floating IP reports `qos_policy_id`, and create and update requests take a
policy ID or `null`. A router takes `qos_policy_id` inside
`external_gateway_info`. An update without that key keeps the policy, and
removing the gateway removes it. The gateway reports the key when it has a
policy, or as `null` when its external network has one. See the
[floating IP binding] and the [gateway binding].

A policy that the caller cannot see is `404 QosPolicyNotFound`, both when it is
requested and when a gateway change would replace it. A refused gateway change
leaves the router as it was. A bound policy cannot be deleted or unshared, and
`409 QosPolicyInUse` names a `port`, `network`, `fip`, or `router`, in that
order.

## Default policy

`is_default` marks one policy of a project as its default, on create or update.
The [object][policy object] and the [definition of the extension][default definition]
give the behavior.

| Case | Result |
| --- | --- |
| The project already has another default | `409 QoSPolicyDefaultAlreadyExists` |
| A network is created without `qos_policy_id`, or with `null` | It binds the default of the network's project |
| A port is created, or an existing network is updated | The default does not apply |

A default applies only to networks that are created after it is set. Deleting
the default policy is allowed when nothing uses it, and leaves the project
without a default. Setting or clearing the mark raises the policy's revision
number. A create response still reports the revision from before the mark, so
`revision_number` is higher on the next read.

A project that reads another project's shared policy sees `is_default` as
`false`. `admin` and `service` see the stored mark.

Lists accept `is_default` and check that it is a Boolean, but do not filter by
it, as upstream has no column for that filter. A `rules` filter returns
`400 InvalidInput` with `'rules' is not supported for filtering`.

## Sharing

Setting `shared` on a policy adds or removes its wildcard
[RBAC policy](network-rbac.md). `/network/v2.0/rbac-policies` also accepts
`qos_policy` objects with the `access_as_shared` action, and `shared` then
reports whether the caller's project is granted. Removing a grant that bound
networks or ports depend on returns `409 RbacPolicyInUse`. Deleting the policy
deletes its grants.

## Lists

Policy lists accept `id`, `name`, `description`, `shared`, `project_id`,
`tenant_id`, `is_default`, `fields`, `limit`, `marker`, `page_reverse`, and
[sort pairs](network.md#sort-a-list). Rule lists accept the rule attributes
and the same paging parameters. Rule type lists accept `type` and `fields`.
Other parameters return `400`.

## Access

A project sees its own policies and shared ones. `admin` and `service`
see every policy, but `service` replaces or removes a bound policy on a
network or port only when its own project owns or shares it. Creating,
changing, and deleting a policy or a rule needs the `manager` role in
the owning project or `admin`. Only the owner and administrators read
rules on the rule routes; another project gets an empty list there,
although the shared policy body lists them. Listing rule types needs the
`reader` role. See [Networking policy](network-policy.md).

## Not supported

- Applying rules to traffic.

[Neutron's emulated bulk creation]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L402-L436
[tag attributes]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/tagging.py#L60-L69
[driver checks]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/drivers/manager.py#L137-L164
[port checks]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/qos_plugin.py#L425-L437
[OVN driver]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/drivers/ovn/driver.py
[floating IP binding]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_fip_qos.py
[gateway binding]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_gateway_ip_qos.py
[policy object]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/qos/policy.py
[default definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_default.py
[definition]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos.py
[port attribute]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_port_network_policy.py
[floating IP attribute]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_fip_network_policy.py
[floating IP extension]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_fip_qos.py
[network binding]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/qos/models.py#L39-L64
[service plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/qos_plugin.py
[policy rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/qos.py
[core extension]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/core_extensions/qos.py
[rule checks]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/qos/qos_policy_validator.py
[from the QoS plugin]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/qos/qos_plugin.py#L737-L747
[RBAC checks]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/rbac_db.py
