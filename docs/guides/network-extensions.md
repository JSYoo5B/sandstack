# Extensions in the Networking sandbox

[Networking sandbox](network.md)

Use a valid token from the [Identity fixture](identity.md) to discover
which Neutron extensions SandStack implements. Source revisions are linked
per extension and client flow below.
The writable floating IP router flow follows Neutron
`ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f` as recorded in the
[floating IP guide](network-floating-ips.md#change-the-hosting-router).
An unscoped caller can use a known Networking endpoint as described in
[unscoped discovery](identity-unscoped.md#resource-api-scope).
Resource tag behavior and its source revisions are recorded in the
[tag guide](network-tags.md). Writable MTU behavior is described in
[Set a network MTU](network.md#set-a-network-mtu).

## List extensions

Send `GET /network/v2.0/extensions`. In Gophercloud v2.15.0, call
`extensions.List` from `openstack/networking/v2/extensions` and decode the
page with `extensions.ExtractExtensions`. The response is `200` with an
`extensions` array. Each entry has `name`, `alias`, `description`,
`updated`, and an empty `links` array. See the [Neutron extension
controller] and [Neutron extension translation].

SandStack lists extensions implemented for its supported resources.
Entries follow Neutron's load order, which sorts extension files by name.
See [Neutron extension loading] and [Neutron extension enumeration].

| Alias | Name | Updated | Source |
| --- | --- | --- | --- |
| `address-group` | Address group | `2020-07-15T10:00:00-00:00` | [definition][address-group] |
| `address-scope` | Address scope | `2015-07-26T10:00:00-00:00` | [definition][address-scope] |
| `agent` | agent | `2013-02-03T10:00:00-00:00` | [definition][agent] |
| `agent_sort_key` | Agents Sort Key | `2013-02-03T10:00:00-00:00` | [definition][agent_sort_key] |
| `allowed-address-pairs` | Allowed Address Pairs | `2013-07-23T10:00:00-00:00` | [definition][allowed-address-pairs] |
| `auto-allocated-topology` | Auto Allocated Topology Services | `2016-01-01T00:00:00-00:00` | [definition][auto-allocated-topology] |
| `availability_zone` | Availability Zone | `2015-01-01T10:00:00-00:00` | [definition][availability_zone] |
| `availability_zone_filter` | Availability Zone Filter Extension | `2018-06-22T10:00:00-00:00` | [definition][availability_zone_filter] |
| `default-subnetpools` | Default Subnetpools | `2016-02-18T18:00:00-00:00` | [definition][default-subnetpools] |
| `dhcp_agent_scheduler` | DHCP Agent Scheduler | `2013-02-07T10:00:00-00:00` | [definition][dhcp_agent_scheduler] |
| `dns-integration` | DNS Integration | `2015-08-15T18:00:00-00:00` | [DNS attributes](#send-dns-attributes) |
| `dns-domain-ports` | dns_domain for ports | `2017-04-24T10:00:00-00:00` | [DNS attributes](#send-dns-attributes) |
| `dns-integration-domain-keywords` | DNS domain names with keywords allowed | `2020-06-15T18:00:00-00:00` | [DNS attributes](#send-dns-attributes) |
| `empty-string-filtering` | Empty String Filtering Extension | `2018-05-01T10:00:00-00:00` | [empty filter values](network.md#empty-filter-values) |
| `expose-port-forwarding-in-fip` | Expose Floating IP port forwardings | `2018-06-28T16:00:00-00:00` | [definition][expose-port-forwarding-in-fip] |
| `external-net` | Neutron external network | `2013-01-14T10:00:00-00:00` | [definition][external-net] |
| `extra_dhcp_opt` | Neutron Extra DHCP options | `2013-03-17T12:00:00-00:00` | [definition][extra_dhcp_opt] |
| `extraroute` | Neutron Extra Route | `2013-02-01T10:00:00-00:00` | [definition][extraroute] |
| `extraroute-atomic` | Atomically add/remove extra routes | `2019-07-10T00:00:00+00:00` | [definition][extraroute-atomic] |
| `filter-validation` | Filter parameters validation | `2018-07-04T10:00:00-00:00` | [refused list filters](network.md#refused-list-filters) |
| `floating-ip-port-forwarding-description` | Floating IP Port Forwarding new attribute description | `2019-11-01T10:00:00-00:00` | [definition][floating-ip-port-forwarding-description] |
| `floating-ip-port-forwarding-detail` | Floating IP port forwarding detail | `2022-05-06T10:00:00-00:00` | [definition][floating-ip-port-forwarding-detail] |
| `floating-ip-port-forwarding-port-ranges` | Floating IP Port Forwarding support port ranges | `2020-07-01T10:00:00-00:00` | [definition][floating-ip-port-forwarding-port-ranges] |
| `fip-port-details` | Floating IP Port Details Extension | `2018-04-09T10:00:00-00:00` | [definition][fip-port-details] |
| `flavors` | Neutron Service Flavors | `2015-09-17T10:00:00-00:00` | [flavors](network-flavors.md) |
| `floating-ip-port-forwarding` | Floating IP Port Forwarding | `2018-01-19T10:00:00-00:00` | [definition][floating-ip-port-forwarding] |
| `floatingip-pools` | Floating IP Pools Extension | `2018-03-21T10:00:00-00:00` | [definition][floatingip-pools] |
| `floating-ip-router-writable` | Floating IP Router (writable) | `2026-08-05T00:00:00-00:00` | [definition][floating-ip-router-writable] |
| `ip_allocation` | IP Allocation | `2016-06-10T23:00:00-00:00` | [routed networks](network-segments.md) |
| `ip-substring-filtering` | IP address substring filtering | `2017-11-28T09:00:00-00:00` | [definition][ip-substring-filtering] |
| `l2_adjacency` | L2 Adjacency | `2016-04-12T16:00:00-00:00` | [routed networks](network-segments.md) |
| `router` | Neutron L3 Router | `2012-07-20T10:00:00-00:00` | [definition][router] |
| `l3-agent-scheduler-ha-chassis-priority` | L3 Agent Scheduler HA Chassis Priority | `2026-03-31T00:00:00-00:00` | [gateway agent](network-agents.md#hosts-and-priorities) |
| `enable-default-route-bfd` | Enable Default Route BFD | `2023-02-27T00:00:00-00:00` | [multiple gateways](network-routers.md#multiple-external-gateways) |
| `enable-default-route-ecmp` | Enable Default Route ECMP | `2023-02-27T00:00:00-00:00` | [multiple gateways](network-routers.md#multiple-external-gateways) |
| `ext-gw-mode` | Neutron L3 Configurable external gateway mode | `2013-03-28T10:00:00-00:00` | [definition][ext-gw-mode] |
| `l3-ha` | HA Router extension | `2014-04-26T00:00:00-00:00` | [router HA](network-routers.md#high-availability-flag) |
| `external-gateway-multihoming` | Neutron L3 External Gateway Multihoming | `2023-01-18T00:00:00-00:00` | [multiple gateways](network-routers.md#multiple-external-gateways) |
| `l3-flavors` | Router Flavor Extension | `2016-05-17T00:00:00-00:00` | [router flavors](network-flavors.md#create-a-flavored-router) |
| `l3_agent_scheduler` | L3 Agent Scheduler | `2013-02-07T10:00:00-00:00` | [definition][l3_agent_scheduler] |
| `multi-provider` | Multi Provider Network | `2013-06-27T10:00:00-00:00` | [definition][multi-provider] |
| `net-mtu` | Network MTU | `2015-03-25T10:00:00-00:00` | [definition][net-mtu] |
| `net-mtu-writable` | Network MTU (writable) | `2017-07-12T00:00:00-00:00` | [definition][net-mtu-writable] |
| `network_availability_zone` | Network Availability Zone | `2015-01-01T10:00:00-00:00` | [definition][network_availability_zone] |
| `network-ip-availability` | Network IP Availability | `2015-09-24T00:00:00-00:00` | [definition][network-ip-availability] |
| `network-ip-availability-details` | Network IP Availability Details Extension | `2025-10-31T00:00:00-00:00` | [definition](https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/network_ip_availability_details.py) |
| `pagination` | Pagination support | `2016-06-12T00:00:00-00:00` | [definition][pagination] |
| `port-device-profile` | Port device profile | `2020-12-17T10:00:00-00:00` | [scheduling attributes](#send-numa-and-device-profile-attributes) |
| `port-mac-address-regenerate` | Neutron Port MAC address regenerate | `2018-05-03T10:00:00-00:00` | [chosen MAC addresses](network-port-mac-address.md) |
| `port-numa-affinity-policy` | Port NUMA affinity policy | `2020-07-08T10:00:00-00:00` | [scheduling attributes](#send-numa-and-device-profile-attributes) |
| `port-numa-affinity-policy-socket` | Port NUMA affinity policy "socket" | `2024-02-09T10:00:00-00:00` | [scheduling attributes](#send-numa-and-device-profile-attributes) |
| `port-resource-request` | Port Resource Request | `2018-05-08T10:00:00-00:00` | [resource request](network-qos.md#resource-request) |
| `port-resource-request-groups` | Port Resource Request Groups | `2021-08-02T10:00:00-00:00` | [resource request](network-qos.md#resource-request) |
| `binding` | Port Binding | `2014-02-03T10:00:00-00:00` | [definition][binding] |
| `binding-extended` | Port Bindings Extended | `2017-07-17T10:00:00-00:00` | [several bindings](network-port-binding.md#several-bindings-of-one-port) |
| `port-security` | Port Security | `2012-07-23T10:00:00-00:00` | [definition][port-security] |
| `project-id` | project_id field enabled | `2016-09-09T09:09:09-09:09` | [definition][project-id] |
| `provider` | Provider Network | `2012-09-07T10:00:00-00:00` | [definition][provider] |
| `qinq` | QinQ networks | `2024-12-02T10:00:00-00:00` | [VLAN attributes](network.md#vlan-transparency-and-qinq) |
| `qos` | Quality of Service | `2015-06-08T10:00:00-00:00` | [definition][qos] |
| `qos-bw-limit-direction` | Direction for QoS bandwidth limit rule | `2017-04-10T10:00:00-00:00` | [definition][qos-bw-limit-direction] |
| `qos-bw-minimum-ingress` | Ingress direction for QoS minimum bandwidth rule | `2018-07-09T10:00:00-00:00` | [definition][qos-bw-minimum-ingress] |
| `qos-default` | QoS default policy | `2017-041-06T10:00:00-00:00` | [definition][qos-default] |
| `qos-fip` | Floating IP QoS | `2017-07-20T00:00:00-00:00` | [definition][qos-fip] |
| `qos-fip-network-policy` | QoS floating IP network policy ID | `2021-11-15T10:00:00-00:00` | [definition][qos-fip-network-policy] |
| `qos-gateway-ip` | Router gateway IP QoS | `2018-02-24T00:00:00-00:00` | [definition][qos-gateway-ip] |
| `qos-port-network-policy` | QoS port network policy ID | `2019-11-01T10:00:00-00:00` | [definition][qos-port-network-policy] |
| `qos-pps-minimum` | QoS minimum packet rate rule | `2021-07-14T10:00:00-00:00` | [definition](https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/qos_pps_minimum_rule.py) |
| `qos-pps-minimum-rule-alias` | QoS minimum packet rate rule alias | `2021-10-22T10:00:00-00:00` | [definition](https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/qos_pps_minimum_rule_alias.py) |
| `qos-pps` | QoS Rule Type Packet per Second Extension | `2021-05-12T10:00:00-00:00` | [definition](https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/qos_pps_rule.py) |
| `qos-rule-type-details` | Details of QoS rule types | `2017-06-22T10:00:00-00:00` | [definition][qos-rule-type-details] |
| `qos-rule-type-filter` | Allow to filter the list of QoS rule types | `2022-02-02T10:00:00-00:00` | [definition][qos-rule-type-filter] |
| `qos-rules-alias` | Quality of Service rules alias API | `2018-10-07T10:00:00-00:00` | [definition][qos-rules-alias] |
| `quota-check-limit` | Quota engine limit check | `2021-09-08T16:00:00-00:00` | [definition][quota-check-limit] |
| `quota-check-limit-default` | Quota engine limit check by default | `2024-08-21T16:00:00-00:00` | [definition][quota-check-limit-default] |
| `quotas` | Quota management support | `2012-07-29T10:00:00-00:00` | [extension][quotas] |
| `quota_details` | Quota details management support | `2017-02-10T10:00:00-00:00` | [extension][quota_details] |
| `rbac-policies` | RBAC Policies | `2015-06-17T12:15:12-00:00` | [extension][rbac-policies] |
| `rbac-address-group` | Add address_group type to RBAC | `2021-01-20T00:00:00-00:00` | [definition][rbac-address-group] |
| `rbac-address-scope` | Add address_scope type to RBAC | `2020-02-12T00:00:00-00:00` | [definition][rbac-address-scope] |
| `rbac-security-groups` | Add security_group type to network RBAC | `2019-02-14T00:00:00-00:00` | [definition][rbac-security-groups] |
| `rbac-subnetpool` | Add subnetpool type to RBAC | `2020-02-05T00:00:00-00:00` | [definition][rbac-subnetpool] |
| `revision-if-match` | If-Match constraints based on revision_number | `2016-12-11T00:00:00-00:00` | [conditional writes](network.md#make-a-write-conditional-on-a-revision) |
| `standard-attr-revisions` | Resource revision numbers | `2016-04-11T10:00:00-00:00` | [extension][standard-attr-revisions] |
| `router_availability_zone` | Router Availability Zone | `2015-01-01T10:00:00-00:00` | [definition][router_availability_zone] |
| `router-availability-zone-hints-writable` | Router Availability Zone Hints (writable) | `2026-10-16T00:00:00-00:00` | [definition][router-availability-zone-hints-writable] |
| `router-enable-snat` | Exposes the router "enable_snat" read-only configuration flag | `2025-09-18T18:00:00-00:00` | [definition][router-enable-snat] |
| `security-groups-default-rules` | Default rules for security groups | `2022-12-19T10:00:00-00:00` | [extension][security-groups-default-rules] |
| `security-groups-default-statefulness` | Security Groups Default Statefulness | `2026-04-13T00:00:00-00:00` | [default statefulness](network-security.md#default-statefulness) |
| `security-groups-normalized-cidr` | Normalized CIDR field for security group rules | `2020-07-28T10:00:00-00:00` | [definition][security-groups-normalized-cidr] |
| `port-security-groups-filtering` | Port filtering on security groups | `2018-01-09T09:00:00-00:00` | [definition][port-security-groups-filtering] |
| `security-groups-remote-address-group` | Remote address group id field for security group rules | `2020-08-25T10:00:00-00:00` | [definition][security-groups-remote-address-group] |
| `security-groups-rules-belongs-to-default-sg` | Security group rule belongs to the project's default security group | `2023-05-23T10:00:00-00:00` | [definition][security-groups-rules-belongs-to-default-sg] |
| `security-groups-shared-filtering` | Security group filtering on the shared field | `2021-10-05T09:00:00-00:00` | [definition][security-groups-shared-filtering] |
| `security-group` | security-group | `2012-10-05T10:00:00-00:00` | [extension][security-group] |
| `segment` | Segment | `2016-02-24T17:00:00-00:00` | [routed networks](network-segments.md) |
| `segments-peer-subnet-host-routes` | Segments peer-subnet host routes | `2018-06-12T10:00:00-00:00` | [routed networks](network-segments.md) |
| `service-type` | Neutron Service Type Management | `2013-01-20T00:00:00-00:00` | [service providers](network-flavors.md#service-providers) |
| `sorting` | Sorting support | `2016-06-12T00:00:00-00:00` | [definition][sorting] |
| `standard-attr-segment` | Standard Attribute Segment Extension | `2018-04-09T10:00:00-00:00` | [routed networks](network-segments.md) |
| `standard-attr-description` | standard-attr-description | `2016-02-10T10:00:00-00:00` | [extension][standard-attr-description] |
| `stateful-security-group` | Stateful security group | `2019-11-26T09:00:00-00:00` | [definition][stateful-security-group] |
| `subnet-dns-publish-fixed-ip` | Subnet DNS publish fixed IP | `2019-05-24T10:00:00-00:00` | [definition][subnet-dns-publish-fixed-ip] |
| `subnet-external-network` | Subnet belongs to an external network | `2024-02-05T18:00:00-00:00` | [subnet bodies](network.md#make-a-network-external) |
| `subnet_onboard` | Subnet Onboard | `2018-12-18T09:00:00-00:00` | [onboarding](network-subnet-pools.md#onboard-network-subnets) |
| `subnet-segmentid-writable` | Subnet SegmentID (writable) | `2018-03-12T00:00:00-00:00` | [routed networks](network-segments.md) |
| `subnet-service-types` | Subnet service types | `2016-03-15T18:00:00-00:00` | [definition][subnet-service-types] |
| `subnet_allocation` | Subnet Allocation | `2015-03-30T10:00:00-00:00` | [extension][subnet_allocation] |
| `subnetpool-prefix-ops` | Subnet Pool Prefix Operations | `2019-02-08T10:00:00-00:00` | [definition][subnetpool-prefix-ops] |
| `tag-creation` | Tag creation extension | `2024-23-07T10:00:00-00:00` | [definition][tag-creation] |
| `tag-ports-during-bulk-creation` | Tag Ports During Bulk Creation | `2019-12-29T19:00:00-00:00` | [definition][tag-ports-during-bulk-creation] |
| `standard-attr-tag` | Tag support for resources with standard attribute: network, subnet, subnetpool, port, router, security_group, floatingip, trunk, policy | `2017-01-01T00:00:00-00:00` | [extension][standard-attr-tag] |
| `standard-attr-timestamp` | Resource timestamps | `2016-09-12T10:00:00-00:00` | [extension][standard-attr-timestamp] |
| `trunk` | Trunk Extension | `2016-01-01T10:00:00-00:00` | [definition][trunk] |
| `trunk-details` | Trunk port details | `2016-01-01T10:00:00-00:00` | [definition][trunk-details] |
| `vlan-transparent` | Vlantransparent | `2015-03-23T09:00:00-00:00` | [VLAN attributes](network.md#vlan-transparency-and-qinq) |

Descriptions are copied from the same sources.
The IP substring shim advertises the [supported IPv4 query subset](network-port-ip-substring.md),
with backslash escaping outside its contract.
The `tag-creation` descriptor reports `Allow to create multiple tags for a
resource`. Its `updated` field preserves the upstream literal. Discover it
before [adding tags to an existing resource](network-tags.md#discover-additive-tag-creation).
The `standard-attr-tag` extension's name includes the modeled parent resources. Neutron
constructs this part of the name from its registered models, whose order
depends on imports. SandStack reports its eight supported parents in the order
shown above. See [Neutron tag parent mapping].

## Show an extension

Send `GET /network/v2.0/extensions/{alias}`, or call `extensions.Get` in
Gophercloud. A listed alias returns `200` with the entry wrapped in an
`extension` object:

```json
{"extension":{"name":"Port Security","alias":"port-security","description":"Provides port security","updated":"2012-07-23T10:00:00-00:00","links":[]}}
```

Any other alias returns `404`, including the omitted extensions below. The
extension controller raises a WebOb error that nothing wraps in a Neutron
error, so `Accept` selects an HTML, JSON, or plain text body. With
`Accept: application/json` it is:

```json
{"message":"The resource could not be found.<br /><br />\nExtension with alias uplink-status-propagation does not exist\n\n","code":"404 Not Found","title":"Not Found"}
```

Both reads require a token and ignore query parameters and bodies. `POST` on
the list and `DELETE` on a detail return the same error with
`Resource not found.` Other methods return `404` as a Neutron error. See
[Neutron extension controller] and [WSGI controller dispatch].

Detail lookup decodes the alias URL segment once. Equivalent encoded
aliases return the same metadata and canonical alias text. Double-encoded
aliases retain their literal percent sequence and receive the same
`404` format as any unknown alias. Valid scoped and unscoped tokens can
read this metadata. See [URI equivalence] and [URI decoding].

## Discover extra DHCP option configuration

Discover `extra_dhcp_opt` before configuring DHCP options on a port in
an IPv4 network. The scenario stores option metadata, including options
marked with IP version 4 or 6. See the
[port option lifecycle](network-port-extra-dhcp-options.md) for creation,
updates, and removal. DHCP packet delivery and IPv6 network
provisioning remain outside the scenario.

The discovery metadata follows neutron-lib
`5da6489a724035ee44107a2ef114e157c08bff62`. Neutron
`e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5` loads the
[extra DHCP option descriptor] before `extraroute` in its
[extension file order].

## Discover port filtering by security group

Discover `port-security-groups-filtering` before selecting ports with
`ports.ListOpts.SecurityGroups`. A port matches any requested group and
appears once even if several groups match. Other selectors must also
match. Membership updates affect the next list, and pagination preserves
repeated group query values. See [Find ports by security
group](network-ports.md#find-ports-by-security-group).

This capability is a shim with no new resources or attributes. Its
metadata follows neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`; the implemented membership
filter follows Neutron `0ad890364c4c5d718332c53acf79240f41d1b440`,
verified as the latest default-branch commits. See the [port group
filter implementation].

## Use standard attribute descriptions

Discover `standard-attr-description` before using description metadata.
The capability covers the implemented [networks](network.md#describe-a-network),
[subnets](network-subnets.md#describe-a-subnet),
[ports](network-ports.md#describe-a-port),
[routers](network-routers.md#describe-a-router),
[security groups](network-security.md#describe-a-security-group),
[rules](network-security.md#describe-a-rule-at-creation), and
[floating IPs](network-floating-ips.md#describe-a-floating-ip). Their guides
describe creation, supported updates, exact filters, and validation. Rule
descriptions are set during creation.

An omitted description in an explicit create request defaults to an empty
string. Responses include the field even when it is empty. Generated
interface ports and default rules also include it; default security groups
retain their preset description. See the [description attribute mapping].

This capability follows Neutron
`0ad890364c4c5d718332c53acf79240f41d1b440` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
default-branch commits for the description scenarios.

A port `PUT` may change the addresses of a router interface port. Only the
[ML2/OVS router plugin] refuses that and lists
`l3-port-ip-change-not-allowed`; ML2/OVN does neither, so SandStack follows it.
`GET /v2.0/floatingip_pools`, from
`floatingip-pools`, lists the IPv4 subnets of external networks with the
token's project ID, under the `get_floatingip_pool` rule; it applies no
filters or paging. See the [floating IP pool query].

## Send DNS attributes

Neutron's OVN router plugin always lists `dns-integration`,
`dns-domain-ports`, and `dns-integration-domain-keywords`, so the API accepts
these attributes even though ML2 loads no DNS extension driver by default. See
the [OVN router extension list] and the [default extension drivers].

| Resource | Attribute | Create | Update | Response |
| --- | --- | --- | --- | --- |
| Network | `dns_domain` | Yes | Yes | Absent |
| Port | `dns_name`, `dns_domain` | Yes | Yes | Absent |
| Port | `dns_assignment` | No | No | Absent |
| Floating IP | `dns_name`, `dns_domain` | Yes | No | Always `""` |

SandStack checks accepted values and then drops them, as the default
configuration does. An update that carries only these attributes leaves
`revision_number` unchanged. ML2 stores and reports the network and port values,
and derives `dns_assignment`, only in its [DNS extension driver]. The router
plugin reads the floating IP values only when [ML2 itself lists] a DNS extension
and an [external DNS driver] is configured. That includes the check that
`dns_name` and `dns_domain` come together, so a floating IP with only one of
them is created. No DNS records are published.

Values are lowercased before they are checked. A value that is not a string
returns `400 InvalidInput`; the other refusals return `400 HTTPBadRequest`.

- Every nonempty value needs labels of 1 to 63 letters, digits, or hyphens that
  neither start nor end with a hyphen, and a last label that is not all digits
  when there are several. `<project_id>`, `<project_name>`, `<user_id>`, and
  `<user_name>` also count as labels.
- `dns_domain` must end with a period and hold at most 253 characters.
- A floating IP's `dns_name` must not end with a period and holds at most 252
  characters.
- A port's `dns_name` holds at most 255 characters without a final period. The
  default `dns_domain` option, `openstacklocal`, adds no further check.

Neither attribute filters a list; `GET /network/v2.0/ports?dns_name=web` returns
the [filter refusal](network.md#refused-list-filters). See the [DNS attribute
definitions] and [DNS validators].

In Gophercloud, the option types in `openstack/networking/v2/extensions/dns` send
these attributes, and its result types decode the absent ones as empty values.

## Send NUMA and device profile attributes

Neutron [always lists][ML2 aliases] `port-numa-affinity-policy`,
`port-numa-affinity-policy-socket`, and `port-device-profile`, but stores their
port attributes only with [extension drivers][ML2 extension drivers] that are not
loaded by default. SandStack checks the values and then drops them, so port
responses have neither attribute.

| Attribute | Create | Update | Values |
| --- | --- | --- | --- |
| `numa_affinity_policy` | Yes | Yes | `required`, `preferred`, `legacy`, `socket`, or `null` |
| `device_profile` | Yes | No | `null` or a string of at most 255 characters |

Other values return `400 HTTPBadRequest`. `port-resource-request` and
`port-resource-request-groups` cover the
[resource request](network-qos.md#resource-request) of a port.

[ML2 aliases]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L220-L268
[ML2 extension drivers]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/plugins/ml2/config.py#L41-L47

## Omissions

`uplink-status-propagation`, `uplink-status-propagation-updatable`,
`port-hardware-offload-type`, and `port-trusted-vif` need an ML2 extension
driver that the default configuration does not load.

SandStack leaves out extensions whose resources, attributes, or actions it
implements only in part. List sort and page support is judged under the
`sorting` and `pagination` extensions, not under the extensions that define
the resources. No Neutron plugin advertises
[`sort-key-validation`](https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/sort_key_validation.py),
so SandStack does not either.

ML2/OVN limits the core plugin's extensions to [its own list][OVN extensions].
That list lacks `agent_sort_key`, `availability_zone_filter`, and
`port-security-groups-filtering`. SandStack implements and lists all three, as
Neutron does with other mechanism drivers.

Gophercloud v2.15.0 also has the packages `bgp`, `bgpvpns`, `fwaas_v2`, `taas`,
and `vpnaas`, and `agents` calls for BGP speakers. Neutron defines none of
these resources itself. They come from separate plugin projects that the
default configuration does not load, and SandStack does not serve them.

Neutron refuses to start, or drops a default extension, when an
extension's required extensions are not loaded. SandStack does not apply
that check. See [Neutron required extensions].

## Verification

Run `go test ./...`. An API-layer test checks the listed aliases and their
order, exact detail bodies, and the `404` body. A Gophercloud test lists
the extensions, shows one by alias, and checks the `404` for an omitted
alias. A raw HTTP test checks the exact list entries for
`allowed-address-pairs` and `router`, the detail bodies for `security-group` and
`ext-gw-mode`, the `404` body, and the `401` without a token against the
pinned source. No reference deployment was observed.

The description-capability test uses Gophercloud to discover the alias
and compare detail with its single list entry, then reads descriptions
and filtered lists for all seven resource kinds. Raw HTTP checks exact
discovery metadata and field presence, including external fixtures,
generated interface ports, default groups, default rules, and inline rule
responses. These checks run against SandStack without a reference
OpenStack deployment.

The port-group capability test uses Gophercloud to discover the alias,
compare its detail and single list entry, and select real ports by group
membership. Raw HTTP checks the exact metadata and neighboring aliases
in native descriptor load order. Existing filter tests cover membership
changes, combined selectors, project isolation, literal queries, and
pagination. These checks run against SandStack without a reference
OpenStack deployment.

Encoded-alias regressions list the advertised extensions through
Gophercloud and compare each canonical and encoded detail. They then use
the discovered tag capability. HTTP checks cover exact metadata, unknown
and double-encoded aliases, authentication, scoped and unscoped reads,
and ignored queries. These checks follow Neutron
`0ad890364c4c5d718332c53acf79240f41d1b440` and neutron-lib
`e41f4032161fb41dcef9c751c015592ebe769734`, verified as the latest
upstream commits when added. They run against SandStack without a
reference OpenStack deployment.

The DNS attribute tests use Gophercloud to discover `dns-integration`, send the
attributes on networks, ports, and floating IPs, and check that nothing is
stored. Raw HTTP checks the refusal messages, the absent or blank response
fields, and the refused filters. They follow Neutron
`8b7193b8b7d88f216b6ab89814750d9e8a2ed779` and neutron-lib
`0798dc5c39d7d4642365e76c0df04f93043c3062` and run against SandStack without a
reference OpenStack deployment.

[OVN router extension list]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/common/ovn/extensions.py#L130-L147
[default extension drivers]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/plugins/ml2/config.py#L42-L47
[DNS extension driver]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/extensions/dns_integration.py#L272-L340
[ML2 itself lists]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L147-L155
[external DNS driver]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/dns_db.py#L68-L86
[DNS attribute definitions]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/dns.py#L68-L101
[DNS validators]: https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/validators/dns.py#L23-L208
[URI equivalence]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.3
[URI decoding]: https://www.rfc-editor.org/rfc/rfc3986.html#section-2.4
[Neutron extension controller]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/extensions.py#L110-L147
[WSGI controller dispatch]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/wsgi.py#L504-L544
[Neutron extension translation]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/extensions.py#L116-L124
[Neutron extension loading]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/extensions.py#L454-L492
[OVN extensions]: https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/common/ovn/extensions.py#L162-L251
[Neutron required extensions]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/api/extensions.py#L339-L421
[availability_zone_filter]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/availability_zone_filter.py
[fip-port-details]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/fip_port_details.py
[security-groups-normalized-cidr]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/security_groups_normalized_cidr.py
[security-groups-rules-belongs-to-default-sg]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/security_groups_rules_belongs_to_default_sg.py
[floatingip-pools]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/floatingip_pools.py
[ML2/OVS router plugin]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/l3_router/l3_router_plugin.py#L101-L117
[floating IP pool query]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_fip_pools_db.py
[address-group]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/address_group.py#L17-L25
[address-scope]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/address_scope.py#L29-L35
[external-net]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/external_net.py#L28-L50
[default-subnetpools]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/default_subnetpools.py#L24-L30
[subnet_allocation]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/subnetallocation.py#L22-L45
[subnetpool-prefix-ops]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/subnetpool_prefix_ops.py#L25-L30
[allowed-address-pairs]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/allowedaddresspairs.py#L31-L37
[auto-allocated-topology]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/auto_allocated_topology.py
[availability_zone]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/availability_zone.py#L28-L34
[extra_dhcp_opt]: https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/api/definitions/extra_dhcp_opt.py#L58-L86
[extra DHCP option descriptor]: https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/extensions/extra_dhcp_opt.py#L15-L20
[extension file order]: https://github.com/openstack/neutron/blob/e11d7c9e3d72d53f8eb92b2a9d4c96f1e6e965c5/neutron/api/extensions.py#L454-L492
[extraroute]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/extraroute.py#L27-L33
[extraroute-atomic]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/extraroute_atomic.py#L20-L26
[floating-ip-port-forwarding-description]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/fip_pf_description.py
[expose-port-forwarding-in-fip]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/expose_port_forwarding_in_fip.py
[floating-ip-port-forwarding-detail]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/fip_pf_detail.py
[floating-ip-port-forwarding-port-ranges]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/fip_pf_port_range.py
[floating-ip-port-forwarding]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/floating_ip_port_forwarding.py
[floating-ip-router-writable]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/floatingip_router_writable.py#L21-L61
[ext-gw-mode]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/l3_ext_gw_mode.py#L28-L35
[multi-provider]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/multiprovidernet.py#L56-L79
[network_availability_zone]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/network_availability_zone.py#L22-L28
[port-security]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/port_security.py#L31-L56
[project-id]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/project_id.py#L20-L26
[dhcp_agent_scheduler]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/dhcpagentscheduler.py
[l3_agent_scheduler]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/l3agentscheduler.py
[agent]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/agent.py
[agent_sort_key]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/agent_sort_key.py
[qos]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos.py#L32-L40
[qos-default]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_default.py
[provider]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/provider_net.py#L21-L85
[router_availability_zone]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/router_availability_zone.py#L23-L29
[security-group]: https://github.com/openstack/neutron/blob/b30db8579b9d89d961c5c76e61026dea7a60c576/neutron/extensions/securitygroup.py#L304-L318
[stateful-security-group]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/stateful_security_group.py#L25-L38
[router]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/api/definitions/l3.py#L20-L47
[standard-attr-tag]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/tagging.py#L323-L341
[tag-ports-during-bulk-creation]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/tag_ports_during_bulk_creation.py#L23-L32
[tag-creation]: https://github.com/openstack/neutron-lib/blob/cca43bd8ff1609f6310487d1f8f9c9bc4640fa6e/neutron_lib/api/definitions/tag_creation.py#L23-L34
[Neutron tag parent mapping]: https://github.com/openstack/neutron-lib/blob/e80ebb3510605e7f703abffad23f2b7a8d0a9c1b/neutron_lib/db/standard_attr.py#L235-L248

[standard-attr-timestamp]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/timestamp.py
[standard-attr-revisions]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/revisions.py
[standard-attr-description]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L30-L54
[description attribute mapping]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/stdattrs_common.py#L21-L31
[Neutron extension enumeration]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/extensions.py#L126-L130
[security-groups-remote-address-group]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/security_groups_remote_address_group.py#L19-L37
[quota-check-limit]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/quota_check_limit.py
[quota-check-limit-default]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/quota_check_limit_default.py
[quota_details]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/quotasv2_detail.py
[quotas]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/quotasv2.py
[rbac-policies]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/rbac.py#L122-L142
[rbac-address-group]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/rbac_address_groups.py
[rbac-address-scope]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/rbac_address_scope.py
[rbac-subnetpool]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/rbac_subnetpool.py
[security-groups-shared-filtering]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/security_groups_shared_filtering.py
[rbac-security-groups]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/rbac_security_groups.py
[port-security-groups-filtering]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/security_groups_port_filtering.py#L19-L41
[port group filter implementation]: https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/plugins/ml2/plugin.py#L2603-L2621
[ip-substring-filtering]: https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/ip_substring_port_filtering.py#L20-L63
[net-mtu]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/network_mtu.py#L23-L76
[net-mtu-writable]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/network_mtu_writable.py#L25-L82
[trunk]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/trunk.py#L17-L35
[trunk-details]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/trunk_details.py#L17-L42
[binding]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/portbindings.py#L171-L241
[qos-bw-limit-direction]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_bw_limit_direction.py
[qos-bw-minimum-ingress]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_bw_minimum_ingress.py
[qos-rule-type-details]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_rule_type_details.py
[qos-rule-type-filter]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_rule_type_filter.py
[qos-rules-alias]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_rules_alias.py
[qos-port-network-policy]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_port_network_policy.py
[qos-fip-network-policy]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_fip_network_policy.py
[qos-fip]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_fip.py
[qos-gateway-ip]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_gateway_ip.py
[router-enable-snat]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/router_enable_snat.py
[router-availability-zone-hints-writable]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/router_availability_zone_hints_writable.py
[pagination]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/pagination.py
[sorting]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/sorting.py
[network-ip-availability]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/network_ip_availability.py
[security-groups-default-rules]: https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/security_groups_default_rules.py
[subnet-dns-publish-fixed-ip]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/subnet_dns_publish_fixed_ip.py
[subnet-service-types]: https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/subnet_service_types.py
