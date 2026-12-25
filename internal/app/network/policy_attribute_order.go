package network

import (
	"cmp"
	"slices"
	"strings"
)

// definitionOrder lists the attributes with a policy of their own as Neutron
// holds them: those of the core definition, then those of each extension in
// the order of its file, after the extensions it requires.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/extensions.py#L456-L481
var definitionOrder = map[string][]string{
	"network": {
		"shared", "router:external", "segments", "mtu", "port_security_enabled", "provider:network_type",
		"provider:physical_network", "provider:segmentation_id", "qos_policy_id", "is_default",
	},
	"port": {
		"mac_address", "fixed_ips", "device_id", "device_owner", "allowed_address_pairs", "binding:vnic_type",
		"binding:host_id", "binding:profile", "port_security_enabled", "qos_policy_id",
	},
	"router": {
		"external_gateway_info", "ha", "flavor_id", "enable_default_route_bfd", "enable_default_route_ecmp",
	},
	"floatingip": {"floating_ip_address", "qos_policy_id"},
	"subnetpool": {"is_default", "shared"},
}

func inDefinitionOrder(action string, attributes []PolicyAttribute) []PolicyAttribute {
	_, resource, _ := strings.Cut(action, "_")
	order := definitionOrder[resource]
	return slices.SortedStableFunc(slices.Values(attributes), func(a, b PolicyAttribute) int {
		return cmp.Compare(slices.Index(order, a.Name), slices.Index(order, b.Name))
	})
}
