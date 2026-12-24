package network

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

type extension struct {
	name        string
	alias       string
	description string
	updated     string
}

var implementedExtensions = []extension{
	{
		name:        "Address group",
		alias:       "address-group",
		description: "Support address group",
		updated:     "2020-07-15T10:00:00-00:00",
	},
	{
		name:        "Address scope",
		alias:       "address-scope",
		description: "Address scopes extension.",
		updated:     "2015-07-26T10:00:00-00:00",
	},
	{
		name:        "agent",
		alias:       "agent",
		description: "The agent management extension.",
		updated:     "2013-02-03T10:00:00-00:00",
	},
	{
		name:        "Agents Sort Key",
		alias:       "agent_sort_key",
		description: "Enabling the keyword sort_key for sorting in agents.",
		updated:     "2013-02-03T10:00:00-00:00",
	},
	{
		name:        "Allowed Address Pairs",
		alias:       "allowed-address-pairs",
		description: "Provides allowed address pairs",
		updated:     "2013-07-23T10:00:00-00:00",
	},
	{
		name:        "Auto Allocated Topology Services",
		alias:       "auto-allocated-topology",
		description: "Auto Allocated Topology Services.",
		updated:     "2016-01-01T00:00:00-00:00",
	},
	{
		name:        "Availability Zone",
		alias:       "availability_zone",
		description: "The availability zone extension.",
		updated:     "2015-01-01T10:00:00-00:00",
	},
	{
		name:        "Availability Zone Filter Extension",
		alias:       "availability_zone_filter",
		description: "Add filter parameters to AvailabilityZone resource",
		updated:     "2018-06-22T10:00:00-00:00",
	},
	{
		name:        "Default Subnetpools",
		alias:       "default-subnetpools",
		description: "Provides ability to mark and use a subnetpool as the default.",
		updated:     "2016-02-18T18:00:00-00:00",
	},
	{
		name:        "DHCP Agent Scheduler",
		alias:       "dhcp_agent_scheduler",
		description: "Schedule networks among dhcp agents",
		updated:     "2013-02-07T10:00:00-00:00",
	},
	{
		name:        "DNS Integration",
		alias:       "dns-integration",
		description: "Provides integration with DNS.",
		updated:     "2015-08-15T18:00:00-00:00",
	},
	{
		name:        "dns_domain for ports",
		alias:       "dns-domain-ports",
		description: "Allows the DNS domain to be specified for a network port.",
		updated:     "2017-04-24T10:00:00-00:00",
	},
	{
		name:  "DNS domain names with keywords allowed",
		alias: "dns-integration-domain-keywords",
		description: "Allows to use keywords like <project_id>, <project_name>, " +
			"<user_id> and <user_name> as DNS domain name",
		updated: "2020-06-15T18:00:00-00:00",
	},
	{
		name:        "Empty String Filtering Extension",
		alias:       "empty-string-filtering",
		description: "Allow filtering by attributes with empty string value",
		updated:     "2018-05-01T10:00:00-00:00",
	},
	{
		name:        "Expose Floating IP port forwardings",
		alias:       "expose-port-forwarding-in-fip",
		description: "Expose port forwarding fields in floating IP response",
		updated:     "2018-06-28T16:00:00-00:00",
	},
	{
		name:        "Neutron external network",
		alias:       "external-net",
		description: "Adds external network attribute to network resource.",
		updated:     "2013-01-14T10:00:00-00:00",
	},
	{
		name:  "Neutron Extra DHCP options",
		alias: "extra_dhcp_opt",
		description: "Extra options configuration for DHCP. " +
			"For example PXE boot options to DHCP clients can " +
			"be specified (e.g. tftp-server, server-ip-address, bootfile-name)",
		updated: "2013-03-17T12:00:00-00:00",
	},
	{
		name:        "Neutron Extra Route",
		alias:       "extraroute",
		description: "Extra routes configuration for L3 router",
		updated:     "2013-02-01T10:00:00-00:00",
	},
	{
		name:        "Atomically add/remove extra routes",
		alias:       "extraroute-atomic",
		description: "Edit extra routes of a router on server side by atomically adding/removing extra routes",
		updated:     "2019-07-10T00:00:00+00:00",
	},
	{
		name:        "Filter parameters validation",
		alias:       "filter-validation",
		description: "Provides validation on filter parameters.",
		updated:     "2018-07-04T10:00:00-00:00",
	},
	{
		name:        "Floating IP Port Forwarding new attribute description",
		alias:       "floating-ip-port-forwarding-description",
		description: "Add a description field to Port Forwarding rules",
		updated:     "2019-11-01T10:00:00-00:00",
	},
	{
		name:        "Floating IP port forwarding detail",
		alias:       "floating-ip-port-forwarding-detail",
		description: "Allow list floating ip return more port forwarding data, include'id' and 'internal_port_id'",
		updated:     "2022-05-06T10:00:00-00:00",
	},
	{
		name:        "Floating IP Port Forwarding support port ranges",
		alias:       "floating-ip-port-forwarding-port-ranges",
		description: "Add support to port ranges",
		updated:     "2020-07-01T10:00:00-00:00",
	},
	{
		name:        "Floating IP Port Details Extension",
		alias:       "fip-port-details",
		description: "Add port_details attribute to Floating IP resource",
		updated:     "2018-04-09T10:00:00-00:00",
	},
	{
		name:        "Neutron Service Flavors",
		alias:       "flavors",
		description: "Flavor specification for Neutron advanced services.",
		updated:     "2015-09-17T10:00:00-00:00",
	},
	{
		name:        "Floating IP Port Forwarding",
		alias:       "floating-ip-port-forwarding",
		description: "Allow port forwarding from floating IP port to an internal port",
		updated:     "2018-01-19T10:00:00-00:00",
	},
	{
		name:        "Floating IP Pools Extension",
		alias:       "floatingip-pools",
		description: "Provides a floating IP pools API.",
		updated:     "2018-03-21T10:00:00-00:00",
	},
	{
		name:        "Floating IP Router (writable)",
		alias:       "floating-ip-router-writable",
		description: "Provides a writable router_id attribute for a floating IP resource.",
		updated:     "2026-08-05T00:00:00-00:00",
	},
	{
		name:        "IP Allocation",
		alias:       "ip_allocation",
		description: "IP allocation extension.",
		updated:     "2016-06-10T23:00:00-00:00",
	},
	{
		name:        "IP address substring filtering",
		alias:       "ip-substring-filtering",
		description: "Provides IP address substring filtering when listing ports",
		updated:     "2017-11-28T09:00:00-00:00",
	},
	{
		name:        "L2 Adjacency",
		alias:       "l2_adjacency",
		description: "Display L2 Adjacency for Neutron Networks.",
		updated:     "2016-04-12T16:00:00-00:00",
	},
	{
		name:        "Neutron L3 Router",
		alias:       "router",
		description: "Router abstraction for basic L3 forwarding between L2 Neutron networks and access to external networks via a NAT gateway.",
		updated:     "2012-07-20T10:00:00-00:00",
	},
	{
		name:  "L3 Agent Scheduler HA Chassis Priority",
		alias: "l3-agent-scheduler-ha-chassis-priority",
		description: "Exposes the HA_Chassis priority in the L3 Agent Scheduler API responses and allows " +
			"setting priority when scheduling a router to a chassis.",
		updated: "2026-03-31T00:00:00-00:00",
	},
	{
		name:        "Enable Default Route BFD",
		alias:       "enable-default-route-bfd",
		description: "Enables configurable BFD behavior for default routes",
		updated:     "2023-02-27T00:00:00-00:00",
	},
	{
		name:        "Enable Default Route ECMP",
		alias:       "enable-default-route-ecmp",
		description: "Enables configurable ECMP behavior for default routes",
		updated:     "2023-02-27T00:00:00-00:00",
	},
	{
		name:        "Neutron L3 Configurable external gateway mode",
		alias:       "ext-gw-mode",
		description: "Extension of the router abstraction for specifying whether SNAT should occur on the external gateway",
		updated:     "2013-03-28T10:00:00-00:00",
	},
	{
		name:        "HA Router extension",
		alias:       "l3-ha",
		description: "Adds HA capability to routers.",
		updated:     "2014-04-26T00:00:00-00:00",
	},
	{
		name:        "Neutron L3 External Gateway Multihoming",
		alias:       "external-gateway-multihoming",
		description: "Allow multiple external gateway ports per router",
		updated:     "2023-01-18T00:00:00-00:00",
	},
	{
		name:        "Router Flavor Extension",
		alias:       "l3-flavors",
		description: "Flavor support for routers.",
		updated:     "2016-05-17T00:00:00-00:00",
	},
	{
		name:        "L3 Agent Scheduler",
		alias:       "l3_agent_scheduler",
		description: "Schedule routers among l3 agents",
		updated:     "2013-02-07T10:00:00-00:00",
	},
	{
		name:        "Multi Provider Network",
		alias:       "multi-provider",
		description: "Expose mapping of virtual networks to multiple physical networks",
		updated:     "2013-06-27T10:00:00-00:00",
	},
	{
		name:        "Network MTU",
		alias:       "net-mtu",
		description: "Provides MTU attribute for a network resource.",
		updated:     "2015-03-25T10:00:00-00:00",
	},
	{
		name:        "Network MTU (writable)",
		alias:       "net-mtu-writable",
		description: "Provides a writable MTU attribute for a network resource.",
		updated:     "2017-07-12T00:00:00-00:00",
	},
	{
		name:        "Network Availability Zone",
		alias:       "network_availability_zone",
		description: "Availability zone support for network.",
		updated:     "2015-01-01T10:00:00-00:00",
	},
	{
		name:        "Network IP Availability",
		alias:       "network-ip-availability",
		description: "Provides IP availability data for each network and subnet.",
		updated:     "2015-09-24T00:00:00-00:00",
	},
	{
		name:        "Network IP Availability Details Extension",
		alias:       "network-ip-availability-details",
		description: "Add ip_availability_details attribute to network-ip-availabilities resource.",
		updated:     "2025-10-31T00:00:00-00:00",
	},
	{
		name:        "Pagination support",
		alias:       "pagination",
		description: "Extension that indicates that pagination is enabled.",
		updated:     "2016-06-12T00:00:00-00:00",
	},
	{
		name:        "Port device profile",
		alias:       "port-device-profile",
		description: "Expose the port device profile (Cyborg)",
		updated:     "2020-12-17T10:00:00-00:00",
	},
	{
		name:        "Neutron Port MAC address regenerate",
		alias:       "port-mac-address-regenerate",
		description: "Network port MAC address regenerate",
		updated:     "2018-05-03T10:00:00-00:00",
	},
	{
		name:        "Port NUMA affinity policy",
		alias:       "port-numa-affinity-policy",
		description: "Expose the port NUMA affinity policy",
		updated:     "2020-07-08T10:00:00-00:00",
	},
	{
		name:        `Port NUMA affinity policy "socket"`,
		alias:       "port-numa-affinity-policy-socket",
		description: `Adds "socket" to the supported port NUMA affinity policies`,
		updated:     "2024-02-09T10:00:00-00:00",
	},
	{
		name:        "Port Resource Request",
		alias:       "port-resource-request",
		description: "Expose resource request to Port",
		updated:     "2018-05-08T10:00:00-00:00",
	},
	{
		name:        "Port Resource Request Groups",
		alias:       "port-resource-request-groups",
		description: "Support requesting multiple groups of resources and traits from the same RP subtree in resource_request",
		updated:     "2021-08-02T10:00:00-00:00",
	},
	{
		name:        "Port Binding",
		alias:       "binding",
		description: "Expose port bindings of a virtual port to external application",
		updated:     "2014-02-03T10:00:00-00:00",
	},
	{
		name:        "Port Bindings Extended",
		alias:       "binding-extended",
		description: "Expose port bindings of a virtual port to external application",
		updated:     "2017-07-17T10:00:00-00:00",
	},
	{
		name:        "Port Security",
		alias:       "port-security",
		description: "Provides port security",
		updated:     "2012-07-23T10:00:00-00:00",
	},
	{
		name:        "project_id field enabled",
		alias:       "project-id",
		description: "Extension that indicates that project_id field is enabled.",
		updated:     "2016-09-09T09:09:09-09:09",
	},
	{
		name:        "Provider Network",
		alias:       "provider",
		description: "Expose mapping of virtual networks to physical networks",
		updated:     "2012-09-07T10:00:00-00:00",
	},
	{
		name:        "QinQ networks",
		alias:       "qinq",
		description: "Expose network 'qinq' attribute in the API. This allows to configure network to allow vlan in vlan configuration using 0x88a8 ethertype (QinQ).",
		updated:     "2024-12-02T10:00:00-00:00",
	},
	{
		name:        "Quality of Service",
		alias:       "qos",
		description: "The Quality of Service extension.",
		updated:     "2015-06-08T10:00:00-00:00",
	},
	{
		name:        "Direction for QoS bandwidth limit rule",
		alias:       "qos-bw-limit-direction",
		description: "Allow to configure QoS bandwidth limit rule with specific direction: ingress or egress",
		updated:     "2017-04-10T10:00:00-00:00",
	},
	{
		name:        "Ingress direction for QoS minimum bandwidth rule",
		alias:       "qos-bw-minimum-ingress",
		description: "Allow to configure QoS minumum bandwidth rule with ingress direction.",
		updated:     "2018-07-09T10:00:00-00:00",
	},
	{
		name:        "QoS default policy",
		alias:       "qos-default",
		description: "Expose the QoS default policy per project",
		updated:     "2017-041-06T10:00:00-00:00",
	},
	{
		name:        "Floating IP QoS",
		alias:       "qos-fip",
		description: "The floating IP Quality of Service extension",
		updated:     "2017-07-20T00:00:00-00:00",
	},
	{
		name:        "QoS floating IP network policy ID",
		alias:       "qos-fip-network-policy",
		description: "Adds a the QoS network ID to the floating IP definition",
		updated:     "2021-11-15T10:00:00-00:00",
	},
	{
		name:        "Router gateway IP QoS",
		alias:       "qos-gateway-ip",
		description: "The Router gateway IP Quality of Service extension",
		updated:     "2018-02-24T00:00:00-00:00",
	},
	{
		name:        "QoS port network policy ID",
		alias:       "qos-port-network-policy",
		description: "Adds a the QoS network ID to the port definition",
		updated:     "2019-11-01T10:00:00-00:00",
	},
	{
		name:        "QoS minimum packet rate rule",
		alias:       "qos-pps-minimum",
		description: "Allow to configure QoS minimum packet rate rule.",
		updated:     "2021-07-14T10:00:00-00:00",
	},
	{
		name:  "QoS minimum packet rate rule alias",
		alias: "qos-pps-minimum-rule-alias",
		description: "API to enable GET, PUT and DELETE operations on QoS minimum " +
			"packet rate rule without specifying policy ID",
		updated: "2021-10-22T10:00:00-00:00",
	},
	{
		name:        "QoS Rule Type Packet per Second Extension",
		alias:       "qos-pps",
		description: "Add QoS Rule Type Packet per Second",
		updated:     "2021-05-12T10:00:00-00:00",
	},
	{
		name:        "Details of QoS rule types",
		alias:       "qos-rule-type-details",
		description: "Expose details about QoS rule types supported by loaded backend drivers",
		updated:     "2017-06-22T10:00:00-00:00",
	},
	{
		name:  "Allow to filter the list of QoS rule types",
		alias: "qos-rule-type-filter",
		description: "Allows to filter the QoS rule type list adding two new flags. " +
			"\"all_rules\" prints all implemented QoS rule types." +
			"\"all_supported\" prints all supported QoS rule types by the loaded mechanism drivers",
		updated: "2022-02-02T10:00:00-00:00",
	},
	{
		name:        "Quality of Service rules alias API",
		alias:       "qos-rules-alias",
		description: "API to enable GET, PUT and DELETE operations on QoS policy rules without specifying policy ID",
		updated:     "2018-10-07T10:00:00-00:00",
	},
	{
		name:        "Quota engine limit check",
		alias:       "quota-check-limit",
		description: "Support for checking the resource usage before applying a new quota limit",
		updated:     "2021-09-08T16:00:00-00:00",
	},
	{
		name:        "Quota engine limit check by default",
		alias:       "quota-check-limit-default",
		description: "By default, the Neutron quota engine checks the resource usage before applying a new quota limit",
		updated:     "2024-08-21T16:00:00-00:00",
	},
	{
		name:        "Quota management support",
		alias:       "quotas",
		description: "Expose functions for quotas management per project",
		updated:     "2012-07-29T10:00:00-00:00",
	},
	{
		name:        "Quota details management support",
		alias:       "quota_details",
		description: "Expose functions for quotas usage statistics per project",
		updated:     "2017-02-10T10:00:00-00:00",
	},
	{
		name:        "RBAC Policies",
		alias:       "rbac-policies",
		description: "Allows creation and modification of policies that control project access to resources.",
		updated:     "2015-06-17T12:15:12-00:00",
	},
	{
		name:        "Add address_group type to RBAC",
		alias:       "rbac-address-group",
		description: "Add address_group type to network RBAC",
		updated:     "2021-01-20T00:00:00-00:00",
	},
	{
		name:        "Add address_scope type to RBAC",
		alias:       "rbac-address-scope",
		description: "Add address_scope type to RBAC",
		updated:     "2020-02-12T00:00:00-00:00",
	},
	{
		name:        "Add security_group type to network RBAC",
		alias:       "rbac-security-groups",
		description: "Add security_group type to network RBAC",
		updated:     "2019-02-14T00:00:00-00:00",
	},
	{
		name:        "Add subnetpool type to RBAC",
		alias:       "rbac-subnetpool",
		description: "Add subnetpool type to RBAC",
		updated:     "2020-02-05T00:00:00-00:00",
	},
	{
		name:        "If-Match constraints based on revision_number",
		alias:       "revision-if-match",
		description: "Extension indicating that If-Match based on revision_number is supported.",
		updated:     "2016-12-11T00:00:00-00:00",
	},
	{
		name:        "Resource revision numbers",
		alias:       "standard-attr-revisions",
		description: "This extension will display the revision number of neutron resources.",
		updated:     "2016-04-11T10:00:00-00:00",
	},
	{
		name:        "Router Availability Zone",
		alias:       "router_availability_zone",
		description: "Availability zone support for router.",
		updated:     "2015-01-01T10:00:00-00:00",
	},
	{
		name:        "Router Availability Zone Hints (writable)",
		alias:       "router-availability-zone-hints-writable",
		description: "Provides a writable availability_zone_hints attribute for routers.",
		updated:     "2026-10-16T00:00:00-00:00",
	},
	{
		name:        "Exposes the router \"enable_snat\" read-only configuration flag",
		alias:       "router-enable-snat",
		description: "Exposes the router \"enable_snat\" read-only configuration flag",
		updated:     "2025-09-18T18:00:00-00:00",
	},
	{
		name:        "Default rules for security groups",
		alias:       "security-groups-default-rules",
		description: "Configure set of security group rules used as default rules for every new security group",
		updated:     "2022-12-19T10:00:00-00:00",
	},
	{
		name:  "Security Groups Default Statefulness",
		alias: "security-groups-default-statefulness",
		description: "Allows configuring the default value of the 'stateful' attribute for new security groups, " +
			"on a per-project or system-wide basis",
		updated: "2026-04-13T00:00:00-00:00",
	},
	{
		name:        "Normalized CIDR field for security group rules",
		alias:       "security-groups-normalized-cidr",
		description: "Add new field with normalized remote_ip_prefix cidr in SG rule",
		updated:     "2020-07-28T10:00:00-00:00",
	},
	{
		name:        "Port filtering on security groups",
		alias:       "port-security-groups-filtering",
		description: "Provides security groups filtering when listing ports",
		updated:     "2018-01-09T09:00:00-00:00",
	},
	{
		name:        "Remote address group id field for security group rules",
		alias:       "security-groups-remote-address-group",
		description: "Add new field of remote address group id in SG rules",
		updated:     "2020-08-25T10:00:00-00:00",
	},
	{
		name:        "Security group rule belongs to the project's default security group",
		alias:       "security-groups-rules-belongs-to-default-sg",
		description: "Flag to determine if the security group rule belongs to the project's default security group",
		updated:     "2023-05-23T10:00:00-00:00",
	},
	{
		name:        "Security group filtering on the shared field",
		alias:       "security-groups-shared-filtering",
		description: "Support filtering security groups on the shared field",
		updated:     "2021-10-05T09:00:00-00:00",
	},
	{
		name:        "security-group",
		alias:       "security-group",
		description: "The security groups extension.",
		updated:     "2012-10-05T10:00:00-00:00",
	},
	{
		name:        "Segment",
		alias:       "segment",
		description: "Segments extension.",
		updated:     "2016-02-24T17:00:00-00:00",
	},
	{
		name:        "Segments peer-subnet host routes",
		alias:       "segments-peer-subnet-host-routes",
		description: "Add host routes to subnets on a routed network (segments)",
		updated:     "2018-06-12T10:00:00-00:00",
	},
	{
		name:        "Neutron Service Type Management",
		alias:       "service-type",
		description: "API for retrieving service providers for Neutron advanced services",
		updated:     "2013-01-20T00:00:00-00:00",
	},
	{
		name:        "Sorting support",
		alias:       "sorting",
		description: "Extension that indicates that sorting is enabled.",
		updated:     "2016-06-12T00:00:00-00:00",
	},
	{
		name:        "Standard Attribute Segment Extension",
		alias:       "standard-attr-segment",
		description: "Add standard attributes to Segment resource",
		updated:     "2018-04-09T10:00:00-00:00",
	},
	{
		name:        "standard-attr-description",
		alias:       "standard-attr-description",
		description: "Extension to add descriptions to standard attributes",
		updated:     "2016-02-10T10:00:00-00:00",
	},
	{
		name:        "Stateful security group",
		alias:       "stateful-security-group",
		description: "Indicates if the security group is stateful or not",
		updated:     "2019-11-26T09:00:00-00:00",
	},
	{
		name:        "Subnet DNS publish fixed IP",
		alias:       "subnet-dns-publish-fixed-ip",
		description: "Support choosing to publish DNS records for IPs from a subnet",
		updated:     "2019-05-24T10:00:00-00:00",
	},
	{
		name:        "Subnet belongs to an external network",
		alias:       "subnet-external-network",
		description: "Informs if the subnet belongs to an external network",
		updated:     "2024-02-05T18:00:00-00:00",
	},
	{
		name:        "Subnet Onboard",
		alias:       "subnet_onboard",
		description: "Provides support for onboarding subnets into subnet pools",
		updated:     "2018-12-18T09:00:00-00:00",
	},
	{
		name:        "Subnet SegmentID (writable)",
		alias:       "subnet-segmentid-writable",
		description: "Provides a writable segment_id attribute for a subnet resource.",
		updated:     "2018-03-12T00:00:00-00:00",
	},
	{
		name:        "Subnet service types",
		alias:       "subnet-service-types",
		description: "Provides ability to set the subnet service_types field",
		updated:     "2016-03-15T18:00:00-00:00",
	},
	{
		name:        "Subnet Allocation",
		alias:       "subnet_allocation",
		description: "Enables allocation of subnets from a subnet pool",
		updated:     "2015-03-30T10:00:00-00:00",
	},
	{
		name:        "Subnet Pool Prefix Operations",
		alias:       "subnetpool-prefix-ops",
		description: "Provides support for adjusting the prefix list of subnet pools",
		updated:     "2019-02-08T10:00:00-00:00",
	},
	{
		name:        "Tag creation extension",
		alias:       "tag-creation",
		description: "Allow to create multiple tags for a resource",
		updated:     "2024-23-07T10:00:00-00:00",
	},
	{
		name:        "Tag Ports During Bulk Creation",
		alias:       "tag-ports-during-bulk-creation",
		description: "Allow to tag ports during bulk creation",
		updated:     "2019-12-29T19:00:00-00:00",
	},
	{
		name: "Tag support for resources with standard attribute: " +
			"network, subnet, subnetpool, port, router, security_group, floatingip, trunk, policy",
		alias:       "standard-attr-tag",
		description: "Enables to set tag on resources with standard attribute.",
		updated:     "2017-01-01T00:00:00-00:00",
	},
	{
		name:  "Resource timestamps",
		alias: "standard-attr-timestamp",
		description: "Adds created_at and updated_at fields to all Neutron " +
			"resources that have Neutron standard attributes.",
		updated: "2016-09-12T10:00:00-00:00",
	},
	{
		name:        "Trunk Extension",
		alias:       "trunk",
		description: "Provides support for trunk ports",
		updated:     "2016-01-01T10:00:00-00:00",
	},
	{
		name:        "Trunk port details",
		alias:       "trunk-details",
		description: "Expose trunk port details",
		updated:     "2016-01-01T10:00:00-00:00",
	},
	{
		name:        "Vlantransparent",
		alias:       "vlan-transparent",
		description: "Provides Vlan Transparent Networks",
		updated:     "2015-03-23T09:00:00-00:00",
	},
}

type extensionBody struct {
	Name        string   `json:"name"`
	Alias       string   `json:"alias"`
	Description string   `json:"description"`
	Updated     string   `json:"updated"`
	Links       []string `json:"links"`
}

func (e extension) body() extensionBody {
	return extensionBody{
		Name:        e.name,
		Alias:       e.alias,
		Description: e.description,
		Updated:     e.updated,
		Links:       []string{},
	}
}

func findExtension(alias string) (extension, bool) {
	for _, candidate := range implementedExtensions {
		if candidate.alias == alias {
			return candidate, true
		}
	}
	return extension{}, false
}

func (h handler) registerExtensions(router chi.Router) {
	router.Get(Path+"/extensions", h.withIdentity(listExtensions))
	router.Get(Path+"/extensions/{alias}", h.withIdentity(showExtension))
}

func listExtensions(w http.ResponseWriter, _ *http.Request, _ string) {
	response := struct {
		Extensions []extensionBody `json:"extensions"`
	}{Extensions: make([]extensionBody, len(implementedExtensions))}
	for i, item := range implementedExtensions {
		response.Extensions[i] = item.body()
	}
	writeJSON(w, http.StatusOK, response)
}

// writeExtensionNotFound answers as Neutron's extension document controller,
// whose errors keep WebOb's own body instead of a Neutron error.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/extensions.py#L110-L147
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/wsgi.py#L504-L544
func writeExtensionNotFound(w http.ResponseWriter, r *http.Request, detail string) {
	webob.Write(w, r, http.StatusNotFound, resourceNotFound, detail)
}

func showExtension(w http.ResponseWriter, r *http.Request, _ string) {
	alias := pathParam(r, "alias")
	found, ok := findExtension(alias)
	if !ok {
		writeExtensionNotFound(w, r, "Extension with alias "+alias+" does not exist")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Extension extensionBody `json:"extension"`
	}{Extension: found.body()})
}
