package network

import (
	"encoding/json"
	"slices"
)

var routerAttributeSpecs = slices.Concat(
	readOnlyAttributes("id"),
	[]attributeSpec{
		{name: "name", post: true, put: true, check: checkNameStringAttribute},
		{name: "admin_state_up", post: true, put: true, check: checkBooleanAttribute},
	},
	readOnlyAttributes("status"),
	[]attributeSpec{
		{name: "tenant_id", post: true, check: checkStringAttribute},
		{name: "project_id", post: true},
		{name: "external_gateway_info", post: true, put: true, check: func(_ string, value json.RawMessage) error {
			_, err := parseRouterGateway(value)
			return err
		}},
		{name: "description", post: true, put: true, check: checkDescriptionAttribute},
		{name: "routes", put: true},
		{name: "availability_zone_hints", post: true, put: true},
		{name: "enable_default_route_bfd", post: true, put: true, check: checkOptionalBooleanAttribute},
		{name: "enable_default_route_ecmp", post: true, put: true, check: checkOptionalBooleanAttribute},
		{name: "external_gateways"},
		{name: "ha", post: true, put: true, check: checkOptionalBooleanAttribute},
		{name: "flavor_id", post: true},
	},
	readOnlyAttributes("enable_snat", "availability_zones", "revision_number", "created_at", "updated_at"),
	readOnlyAttributes(tagAttributes...),
)

var floatingIPAttributeSpecs = slices.Concat(
	readOnlyAttributes("id"),
	[]attributeSpec{
		{name: "floating_ip_address", post: true, check: func(_ string, value json.RawMessage) error {
			if string(value) == "null" {
				return nil
			}
			_, err := parseFloatingIPAddress(value)
			return err
		}},
		{name: "subnet_id", post: true, check: checkUUIDOrNoneAttribute},
		{name: "floating_network_id", post: true, required: true, check: checkUUIDAttribute},
		{name: "router_id", post: true, put: true, check: checkUUIDOrNoneAttribute},
		{name: "port_id", post: true, put: true, check: checkUUIDOrNoneAttribute},
		{name: "fixed_ip_address", post: true, put: true, check: checkIPAddressOrNoneAttribute},
		{name: qosPolicyIDField, post: true, put: true, check: checkUUIDOrNoneAttribute},
		{name: "qos_network_policy_id"},
		{name: "tenant_id", post: true, check: checkStringAttribute},
		{name: "project_id", post: true},
	},
	readOnlyAttributes("status"),
	[]attributeSpec{{name: "description", post: true, put: true, check: checkDescriptionAttribute}},
	readOnlyAttributes("router", "port_details", "port_forwardings", "revision_number", "created_at", "updated_at"),
	readOnlyAttributes(tagAttributes...),
	floatingIPDNSAttributeSpecs,
)

var securityGroupAttributeSpecs = slices.Concat(
	readOnlyAttributes("id"),
	[]attributeSpec{
		{name: "name", post: true, put: true, check: checkStringAttribute},
		{name: "tenant_id", post: true, check: checkStringAttribute},
		{name: "project_id", post: true},
	},
	readOnlyAttributes("security_group_rules"),
	[]attributeSpec{
		{name: "description", post: true, put: true, check: checkDescriptionAttribute},
		{name: "stateful", post: true, put: true, check: checkBooleanAttribute},
	},
	readOnlyAttributes("shared", "revision_number", "created_at", "updated_at"),
	readOnlyAttributes(tagAttributes...),
)
