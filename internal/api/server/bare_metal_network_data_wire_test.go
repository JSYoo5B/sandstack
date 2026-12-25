package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

const nodeNetworkData = `{
	"links":[
		{"id":"nic0","type":"phy","ethernet_mac_address":"a0:36:9f:2c:e8:80","mtu":9000},
		{"id":"nic1","type":"vif","ethernet_mac_address":"A0-36-9F-2C-E8-81","mtu":null,"vif_id":"v"},
		{"id":"bond0","type":"bond","ethernet_mac_address":"a0:36:9f:2c:e8:82","bond_mode":"802.3ad",
			"bond_links":["nic0","nic1"],"bond_miimon":100},
		{"id":"vlan0","type":"vlan","vlan_mac_address":"a0:36:9f:2c:e8:80","vlan_link":"bond0","vlan_id":101}],
	"networks":[
		{"id":"a","type":"ipv4","link":"nic0","network_id":"n","ip_address":"10.184.0.244","netmask":"255.255.240.0",
			"routes":[{"network":"0.0.0.0","netmask":"0.0.0.0","gateway":"23.253.157.1",
				"services":[{"type":"dns","address":"8.8.8.8"}]}]},
		{"id":"b","type":"ipv6","link":"nic0","network_id":"n","ip_address":"2001:cdba::3257:9652/24",
			"routes":[{"network":"::","netmask":"ffff:ffff:ffff::","gateway":"fd00::1:1"}]}],
	"services":[{"type":"dns","address":"8.8.4.4"},{"type":"dns","address":"2001:db8::1"}]}`

// https://github.com/openstack/ironic/blob/7b4423d8930cab69d3837aa4882fd7811dd7bef4/ironic/api/controllers/v1/network-data-schema.json
func TestBareMetalNetworkDataFollowsItsSchema(t *testing.T) {
	wire := newBareMetalWire(t)
	node := wire.createNode(`{"driver":"fake-hardware","network_data":` + nodeNetworkData + `}`)
	path := "/nodes/" + node
	patch := func(data string) string { return `[{"op":"add","path":"/network_data","value":` + data + `}]` }
	wire.send(http.MethodPatch, path, patch(nodeNetworkData), http.StatusOK)

	for name, change := range map[string][3]string{
		"link without a type":        {`"id":"nic0","type":"phy",`, `"id":"nic0",`, "{'ethernet_mac_address': 'a0:36:9f:2c:e8:80', 'id': 'nic0', 'mtu': 9000} is not valid"},
		"unknown link type":          {`"type":"phy"`, `"type":"wifi"`, "'type': 'wifi'} is not valid under any of the given schemas"},
		"link address":               {`"a0:36:9f:2c:e8:80","mtu"`, `"a0:36","mtu"`, "{'ethernet_mac_address': 'a0:36', "},
		"MTU":                        {`9000`, `65536`, "'mtu': 65536, 'type': 'phy'} is not valid under any of the given schemas"},
		"bond mode":                  {`"802.3ad"`, `"bonded"`, "'bonded' is not one of ['802.3ad', "},
		"bond mode that is no text":  {`"802.3ad"`, `1`, "'bond_mode': 1, "},
		"bond link":                  {`["nic0","nic1"]`, `["nic0",1]`, "1 is not of type 'string'"},
		"VLAN number as text":        {`101`, `"101"`, "'vlan_id': '101', "},
		"network without a link":     {`"type":"ipv4","link":"nic0",`, `"type":"ipv4",`, "'8.8.8.8' does not match '^("},
		"IPv6 address in IPv4":       {`"10.184.0.244"`, `"fd00::1"`, "'8.8.8.8' does not match '^("},
		"route without a gateway":    {`,"gateway":"fd00::1:1"`, ``, "'ffff:ffff:ffff::' does not match '^("},
		"service of an IPv4 network": {`"8.8.8.8"`, `"fd00::1"`, "'fd00::1' does not match '^("},
		"unknown service":            {`"type":"dns","address":"8.8.4.4"`, `"type":"ntp","address":"8.8.4.4"`, "'8.8.4.4' does not match '^("},
	} {
		t.Run(name, func(t *testing.T) {
			scoped := wire
			scoped.t = t
			data := strings.Replace(nodeNetworkData, change[0], change[1], 1)
			assert.NotEqual(t, nodeNetworkData, data)

			patched := scoped.refused(http.MethodPatch, path, patch(data), http.StatusBadRequest)
			enrolled := scoped.refused(http.MethodPost, "/nodes",
				`{"driver":"fake-hardware","network_data":`+data+`}`, http.StatusBadRequest)

			assert.Contains(t, patched, "Invalid network_data: ")
			assert.Contains(t, patched, change[2])
			assert.Contains(t, enrolled, "Schema error for node: ")
			assert.Contains(t, enrolled, change[2])
		})
	}
}
