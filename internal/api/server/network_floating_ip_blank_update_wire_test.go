package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An update that names no attribute drops the association, as Neutron does.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L1476-L1490
// https://github.com/openstack/neutron-tempest-plugin/blob/dae5ed99aa6445c63bebded4031ac189d3d35262/neutron_tempest_plugin/api/test_floating_ips.py#L48-L55
func TestNetworkBlankFloatingIPUpdateDropsItsAssociation(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	update := func(path, body string) map[string]any {
		t.Helper()
		status, data := networkPolicySend(t, instance, http.MethodPut, path, body, token)
		require.Equal(t, http.StatusOK, status, "%s", data)
		var updated struct {
			FloatingIP map[string]any `json:"floatingip"`
		}
		require.NoError(t, json.Unmarshal(data, &updated))
		return updated.FloatingIP
	}

	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, token)
	subnet := createPolicyNetworkResource(t, instance, subnetsPath,
		`{"subnet":{"network_id":"`+network+`","ip_version":4,"cidr":"10.71.0.0/24"}}`, token)
	router := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/routers",
		`{"router":{"external_gateway_info":{"network_id":"`+externalNetworkID+`"}}}`, token)
	status, data := networkPolicySend(t, instance, http.MethodPut,
		networkPath+"/v2.0/routers/"+router+"/add_router_interface", `{"subnet_id":"`+subnet+`"}`, token)
	require.Equal(t, http.StatusOK, status, "%s", data)
	port := createPolicyNetworkResource(t, instance, portsPath,
		`{"port":{"network_id":"`+network+`"}}`, token)
	associated := floatingIPsPath + "/" + createPolicyNetworkResource(t, instance, floatingIPsPath,
		`{"floatingip":{"floating_network_id":"`+externalNetworkID+`","port_id":"`+port+`"}}`, token)
	routed := floatingIPsPath + "/" + createPolicyNetworkResource(t, instance, floatingIPsPath,
		`{"floatingip":{"floating_network_id":"`+externalNetworkID+`","router_id":"`+router+`"}}`, token)

	described := update(associated, `{"floatingip":{"description":"kept"}}`)
	assert.Equal(t, port, described["port_id"], "an update that names an attribute keeps the association")

	blank := update(associated, `{"floatingip":{}}`)
	assert.Nil(t, blank["port_id"])
	assert.Nil(t, blank["fixed_ip_address"])
	assert.Nil(t, blank["router_id"])
	assert.Equal(t, "kept", blank["description"])

	assert.Equal(t, router, update(routed, `{"floatingip":{}}`)["router_id"],
		"a floating IP on a router alone keeps its router")
}
