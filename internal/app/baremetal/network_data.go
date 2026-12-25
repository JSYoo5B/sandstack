package baremetal

import (
	"encoding/json"
	"math/big"
	"regexp"
)

// networkDataSchema checks what a node hands to its instance as network
// metadata. Its objects accept members that the schema does not name.
//
// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/network-data-schema.json
var networkDataSchema = networkObject([]string{"links", "networks", "services"}, map[string]property{
	"links": listOf(
		networkObject([]string{"ethernet_mac_address", "id", "type"}, withLinkFields(map[string]property{
			"type": oneOfTexts("bridge", "dvs", "hw_veb", "hyperv", "ovs", "tap", "vhostuser", "vif", "phy"),
		})),
		networkObject(
			[]string{"ethernet_mac_address", "id", "type", "bond_mode", "bond_links"},
			withLinkFields(map[string]property{
				"type": oneOfTexts("bond"),
				"bond_mode": oneOfTexts(
					"802.3ad", "balance-rr", "active-backup", "balance-xor", "broadcast", "balance-tlb", "balance-alb",
				),
				"bond_links": {types: []string{"array"}, check: eachItem(textField.refusal)},
			}),
		),
		networkObject(
			[]string{"vlan_mac_address", "id", "type", "vlan_link", "vlan_id"},
			map[string]property{
				"id": textField, "vif_id": textField, "mtu": networkMTU, "vlan_mac_address": linkAddress,
				"type": oneOfTexts("vlan"), "vlan_id": {check: refuseFraction}, "vlan_link": textField,
			},
		),
	),
	"networks": listOf(
		networkSchema([]string{"ipv4", "ipv4_dhcp"}, ipv4Host, ipv4Netmask, ipv4Network, ipv4Host, ipv4Service),
		networkSchema(
			[]string{"ipv6", "ipv6_dhcp", "ipv6_slaac"}, ipv6Host, ipv6Network, ipv6Network, ipv6Gateway, ipv6Service,
		),
	),
	"services": listOf(ipv4Service, ipv6Service),
})

var (
	linkAddress = matching(`(?i)^([0-9A-F]{2}[:-]){5}([0-9A-F]{2})$`)
	networkMTU  = property{check: refuseMTU}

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

func matching(pattern string) property {
	return property{types: []string{"string"}, pattern: regexp.MustCompile(pattern)}
}

func oneOfTexts(names ...string) property { return property{types: []string{"string"}, enum: names} }

func networkObject(required []string, properties map[string]property) objectSchema {
	return objectSchema{open: true, required: required, properties: properties}
}

func withLinkFields(properties map[string]property) map[string]property {
	properties["id"], properties["vif_id"] = textField, textField
	properties["mtu"], properties["ethernet_mac_address"] = networkMTU, linkAddress
	return properties
}

func serviceSchema(address property) objectSchema {
	return networkObject([]string{"address", "type"}, map[string]property{"address": address, "type": oneOfTexts("dns")})
}

func networkSchema(kinds []string, address, netmask, network, gateway property, service objectSchema) objectSchema {
	return networkObject([]string{"id", "link", "network_id", "type"}, map[string]property{
		"id": textField, "link": textField, "network_id": textField, "type": oneOfTexts(kinds...),
		"ip_address": address, "netmask": netmask,
		"routes": listOf(networkObject([]string{"gateway", "netmask", "network"}, map[string]property{
			"network": network, "netmask": netmask, "gateway": gateway, "services": listOf(service),
		})),
	})
}

func eachItem(refusal func(any) string) func(any) string {
	return func(value any) string {
		items, _ := value.([]any)
		for _, item := range items {
			if message := refusal(item); message != "" {
				return message
			}
		}
		return ""
	}
}

// listOf is an array whose items each follow one of the schemas.
func listOf(schemas ...objectSchema) property {
	return property{types: []string{"array"}, check: eachItem(func(item any) string {
		message := ""
		for _, schema := range schemas {
			if message = schema.refusal(item); message == "" {
				return ""
			}
		}
		if len(schemas) == 1 {
			return message
		}
		return Repr(item) + " is not valid under any of the given schemas"
	})}
}

func refuseMTU(value any) string {
	number, ok := value.(json.Number)
	if value == nil {
		return ""
	}
	size, valid := new(big.Float).SetString(number.String())
	if !ok || !valid || size.Cmp(big.NewFloat(1)) < 0 || size.Cmp(big.NewFloat(65535)) > 0 {
		return Repr(value) + " is not valid under any of the given schemas"
	}
	return ""
}

// refuseFraction accepts 101.0 as an integer, as JSON Schema does.
func refuseFraction(value any) string {
	number, ok := value.(json.Number)
	if size, valid := new(big.Float).SetString(number.String()); ok && valid && size.IsInt() {
		return ""
	}
	return Repr(value) + " is not of type 'integer'"
}

func refuseNetworkData(value any) string {
	document, isObject := value.(map[string]any)
	if value == nil || isObject && len(document) == 0 || networkDataSchema.refusal(value) == "" {
		return ""
	}
	message := Repr(value) + " is not valid under any of the given schemas"
	if !isObject {
		message += ". Possible root cause: " + Repr(value) + " is not of type 'null'"
	}
	return message
}
