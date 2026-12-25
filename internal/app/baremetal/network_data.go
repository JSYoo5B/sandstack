package baremetal

import (
	"math/big"
	"regexp"
)

// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/network-data-schema.json
var networkDataSchema = networkObject([]string{"links", "networks", "services"}, map[string]*jsonRule{
	"links": listOf(oneSchemaOf(
		networkObject([]string{"ethernet_mac_address", "id", "type"}, withLinkFields(map[string]*jsonRule{
			"type": oneOfTexts("bridge", "dvs", "hw_veb", "hyperv", "ovs", "tap", "vhostuser", "vif", "phy"),
		})),
		networkObject(
			[]string{"ethernet_mac_address", "id", "type", "bond_mode", "bond_links"},
			withLinkFields(map[string]*jsonRule{
				"type": oneOfTexts("bond"),
				"bond_mode": oneOfTexts(
					"802.3ad", "balance-rr", "active-backup", "balance-xor", "broadcast", "balance-tlb", "balance-alb",
				),
				"bond_links": listOf(networkText),
			}),
		),
		networkObject(
			[]string{"vlan_mac_address", "id", "type", "vlan_link", "vlan_id"},
			map[string]*jsonRule{
				"id": networkText, "vif_id": networkText, "mtu": networkMTU, "vlan_mac_address": linkAddress,
				"type": oneOfTexts("vlan"), "vlan_id": {types: []string{"integer"}}, "vlan_link": networkText,
			},
		),
	)),
	"networks": listOf(oneSchemaOf(
		networkSchema([]string{"ipv4", "ipv4_dhcp"}, ipv4Host, ipv4Netmask, ipv4Network, ipv4Host, ipv4Service),
		networkSchema(
			[]string{"ipv6", "ipv6_dhcp", "ipv6_slaac"}, ipv6Host, ipv6Network, ipv6Network, ipv6Gateway, ipv6Service,
		),
	)),
	"services": listOf(anySchemaOf(ipv4Service, ipv6Service)),
})

var (
	linkAddress = matching(`(?i)^([0-9A-F]{2}[:-]){5}([0-9A-F]{2})$`)
	networkMTU  = anySchemaOf(
		&jsonRule{types: []string{"number"}, minimum: big.NewFloat(1), maximum: big.NewFloat(65535)},
		&jsonRule{types: []string{"null"}},
	)
	networkText = &jsonRule{types: []string{"string"}}

	ipv4Host = matching(`^(?:(?:25[0-5]|2[0-4][0-9]|[01]?[0-9][0-9]?)\.){3}(?:25[0-5]|2[0-4][0-9]|[01]?[0-9][0-9]?)$`)
	// The alternatives of the netmask are not all anchored in Ironic either.
	ipv4Netmask = matching(
		`^(254|252|248|240|224|192|128|0)\.0\.0\.0|255\.(254|252|248|240|224|192|128|0)\.0\.0|` +
			`255\.255\.(254|252|248|240|224|192|128|0)\.0|255\.255\.255\.(254|252|248|240|224|192|128|0)$`,
	)
	ipv4Network = matching(
		`^(([0-9]|[1-9][0-9]|1[0-9]{2}|2[0-4][0-9]|25[0-5])\.){3}([0-9]|[1-9][0-9]|1[0-9]{2}|2[0-4][0-9]|` +
			`25[0-5])$`,
	)
	ipv4Service = serviceSchema(ipv4Host)

	ipv6Groups = `([0-9a-fA-F]{1,4}:){7,7}[0-9a-fA-F]{1,4}|([0-9a-fA-F]{1,4}:){1,7}:|` +
		`([0-9a-fA-F]{1,4}:){1,6}:[0-9a-fA-F]{1,4}|([0-9a-fA-F]{1,4}:){1,5}(:[0-9a-fA-F]{1,4}){1,2}|` +
		`([0-9a-fA-F]{1,4}:){1,4}(:[0-9a-fA-F]{1,4}){1,3}|([0-9a-fA-F]{1,4}:){1,3}(:[0-9a-fA-F]{1,4}){1,4}|` +
		`([0-9a-fA-F]{1,4}:){1,2}(:[0-9a-fA-F]{1,4}){1,5}|[0-9a-fA-F]{1,4}:((:[0-9a-fA-F]{1,4}){1,6})`
	ipv6Network = matching(`^(` + ipv6Groups + `|:((:[0-9a-fA-F]{1,4}){1,7})|(::))$`)
	ipv6Address = `^(` + ipv6Groups + `|:((:[0-9a-fA-F]{1,4}){1,7}|:)|` +
		`fe80:(:[0-9a-fA-F]{0,4}){0,4}%[0-9a-zA-Z]{1,}|::(ffff(:0{1,4}){0,1}:){0,1}((25[0-5]|(2[0-4]|` +
		`1{0,1}[0-9]){0,1}[0-9])\.){3,3}(25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9])|` +
		`([0-9a-fA-F]{1,4}:){1,4}:((25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9])\.){3,3}(25[0-5]|(2[0-4]|` +
		`1{0,1}[0-9]){0,1}[0-9]))`
	ipv6Gateway = matching(ipv6Address + `$`)
	ipv6Host    = matching(ipv6Address + `(/[0-9]{1,2})?$`)
	ipv6Service = serviceSchema(ipv6Host)
)

func matching(pattern string) *jsonRule {
	return &jsonRule{types: []string{"string"}, pattern: regexp.MustCompile(pattern)}
}

func oneOfTexts(names ...string) *jsonRule { return &jsonRule{types: []string{"string"}, enum: names} }

func networkObject(required []string, members map[string]*jsonRule) *jsonRule {
	return &jsonRule{types: []string{"object"}, required: required, members: members}
}

func listOf(items *jsonRule) *jsonRule { return &jsonRule{types: []string{"array"}, items: items} }

func anySchemaOf(schemas ...*jsonRule) *jsonRule { return &jsonRule{anyOf: schemas} }

func oneSchemaOf(schemas ...*jsonRule) *jsonRule { return &jsonRule{oneOf: schemas} }

func withLinkFields(members map[string]*jsonRule) map[string]*jsonRule {
	members["id"], members["vif_id"] = networkText, networkText
	members["mtu"], members["ethernet_mac_address"] = networkMTU, linkAddress
	return members
}

func serviceSchema(address *jsonRule) *jsonRule {
	return networkObject([]string{"address", "type"},
		map[string]*jsonRule{"address": address, "type": oneOfTexts("dns")})
}

func networkSchema(kinds []string, address, netmask, network, gateway, service *jsonRule) *jsonRule {
	return networkObject([]string{"id", "link", "network_id", "type"}, map[string]*jsonRule{
		"id": networkText, "link": networkText, "network_id": networkText, "type": oneOfTexts(kinds...),
		"ip_address": address, "netmask": netmask,
		"routes": listOf(networkObject([]string{"gateway", "netmask", "network"}, map[string]*jsonRule{
			"network": network, "netmask": netmask, "gateway": gateway, "services": listOf(service),
		})),
	})
}

// nodeNetworkData also lets a node have none, or an empty object.
var nodeNetworkData = anySchemaOf(
	&jsonRule{types: []string{"null"}},
	&jsonRule{types: []string{"object"}, closed: true},
	networkDataSchema,
)

// refuseNetworkData is the refusal of the field in a node, as args.schema
// words it.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/common/args.py#L224-L241
func refuseNetworkData(value any) string {
	best, refused := bestMatch(nodeNetworkData.errors(value, nil))
	if !refused {
		return ""
	}
	message := best.message
	if cause := best.rootCause(); cause != "" {
		message += ". Possible root cause: " + cause
	}
	return message
}
