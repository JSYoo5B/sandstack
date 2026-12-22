package network

import "slices"

var serverAttributes = []string{"id", "status", "created_at", "updated_at", "revision_number", "tags"}

var readOnlyOnCreate = map[string][]string{
	"network": {"subnets", "availability_zones", "ipv4_address_scope", "ipv6_address_scope"},
	"port":    {"binding:vif_type", "binding:vif_details"},
	"subnet":  {"shared", "router:external"},
	"router":  {"availability_zones", "routes"},
}

var readOnlyOnUpdate = map[string][]string{
	"network": {"subnets", "availability_zones", "ipv4_address_scope", "ipv6_address_scope",
		"project_id", "tenant_id"},
	"port": {"network_id", "project_id", "tenant_id", "binding:vif_type", "binding:vif_details"},
	"subnet": {"network_id", "ip_version", "cidr", "subnetpool_id", "prefixlen", "ipv6_ra_mode",
		"ipv6_address_mode", "shared", "router:external", "project_id", "tenant_id"},
	"router": {"availability_zones", "project_id", "tenant_id"},
}

var unimplementedAttributes = map[string][]string{
	"network": {"is_default", "qinq", "vlan_transparent"},
	"port":    {},
	"subnet":  {"ipv6_ra_mode", "ipv6_address_mode", "use_default_subnetpool"},
	"router": {"enable_default_route_bfd", "enable_default_route_ecmp", "enable_snat",
		"external_gateways", "flavor_id"},
}

func refuseAttribute(resource, field string, create bool, unsupported error) error {
	if slices.Contains(unimplementedAttributes[resource], field) {
		return unsupported
	}
	if create {
		if slices.Contains(serverAttributes, field) || slices.Contains(readOnlyOnCreate[resource], field) {
			return badResourceRequest("Attribute '%s' not allowed in POST", field)
		}
	} else if slices.Contains(serverAttributes, field) || slices.Contains(readOnlyOnUpdate[resource], field) {
		return badResourceRequest("Cannot update read-only attribute %s", field)
	}
	return badResourceRequest("Unrecognized attribute(s) '%s'", field)
}
