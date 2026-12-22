package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/exceptions/l3.py
func TestRouterRefusalsWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	const networks, subnetList, ports = "/network/v2.0/networks", "/network/v2.0/subnets", "/network/v2.0/ports"
	networkID := createPolicyNetworkResource(t, instance, networks, `{"network":{}}`, token)
	createSubnet := func(network, cidr string) string {
		return createPolicyNetworkResource(t, instance, subnetList,
			fmt.Sprintf(`{"subnet":{"network_id":%q,"cidr":%q,"ip_version":4}}`, network, cidr), token)
	}
	subnetID := createSubnet(networkID, "10.20.0.0/24")
	routerID := createPolicyNetworkResource(t, instance, routersPath,
		fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q}}}`, externalNetworkID), token)
	path := routersPath + "/" + routerID
	add := path + "/add_router_interface"
	portID := createPolicyNetworkResource(t, instance, ports,
		fmt.Sprintf(`{"port":{"network_id":%q}}`, networkID), token)
	owned, data := networkPolicySend(t, instance, http.MethodPut, ports+"/"+portID,
		`{"port":{"device_owner":"compute:nova"}}`, admin)
	assert.Equal(t, http.StatusOK, owned, "%s", data)

	status, body := networkPolicySend(t, instance, http.MethodPut, add,
		fmt.Sprintf(`{"port_id":%q,"ignored":true}`, portID), token)
	assert.Equal(t, http.StatusOK, status, "%s", body)

	other := createPolicyNetworkResource(t, instance, networks, `{"network":{}}`, token)
	overlapping := createSubnet(other, "10.20.0.0/25")
	for _, tc := range []struct {
		name, method, path, body string
		status                   int
		kind, message            string
	}{
		{
			"attached subnet", http.MethodPut, add, fmt.Sprintf(`{"subnet_id":%q}`, subnetID),
			http.StatusBadRequest, "BadRequest",
			"Bad router request: Router already has a port on subnet " + subnetID + ".",
		},
		{
			"overlapping subnet", http.MethodPut, add, fmt.Sprintf(`{"subnet_id":%q}`, overlapping),
			http.StatusBadRequest, "BadRequest", "Bad router request: Cidr 10.20.0.0/25 of subnet " + overlapping +
				" overlaps with cidr 10.20.0.0/24 of subnet " + subnetID + ".",
		},
		{
			"attached port", http.MethodPut, add, fmt.Sprintf(`{"port_id":%q}`, portID),
			http.StatusConflict, "PortInUse", "Unable to complete operation on port " + portID + " for network " +
				networkID + ". Port already has an attached device " + routerID + ".",
		},
		{
			"no selector", http.MethodPut, add, `{}`, http.StatusBadRequest, "BadRequest",
			"Bad router request: Either subnet_id or port_id must be specified.",
		},
		{
			"invalid selector", http.MethodPut, add, `{"subnet_id":null}`, http.StatusBadRequest, "BadRequest",
			"Bad router request: 'None' is not a valid UUID.",
		},
		{
			"router in use", http.MethodDelete, path, "", http.StatusConflict, "RouterInUse",
			"Router " + routerID + " has ports still attached: " + portID,
		},
		{
			"unused port", http.MethodPut, path + "/remove_router_interface",
			fmt.Sprintf(`{"port_id":%q}`, missingNetworkMarker), http.StatusNotFound, "RouterInterfaceNotFound",
			"Router " + routerID + " does not have an interface with id " + missingNetworkMarker,
		},
		{
			"external subnet", http.MethodPut, add, fmt.Sprintf(`{"subnet_id":%q}`, externalSubnetID),
			http.StatusBadRequest, "BadRequest", "Bad router request: Cannot add interface to router because subnet " +
				externalSubnetID + " is not owned by project making the request.",
		},
		{
			"unattached external subnet", http.MethodPut, path + "/remove_router_interface",
			fmt.Sprintf(`{"subnet_id":%q}`, externalSubnetID), http.StatusNotFound, "RouterInterfaceNotFoundForSubnet",
			"Router " + routerID + " has no interface on subnet " + externalSubnetID,
		},
		{
			"unconnected next hop", http.MethodPut, path,
			`{"router":{"routes":[{"destination":"192.0.2.0/24","nexthop":"10.99.0.1"}]}}`,
			http.StatusBadRequest, "InvalidRoutes", "Invalid format for routes: " +
				"[{'destination': '192.0.2.0/24', 'nexthop': '10.99.0.1'}], the nexthop is not connected with router",
		},
		{
			"loopback destination", http.MethodPut, path,
			`{"router":{"routes":[{"destination":"127.0.0.0/8","nexthop":"10.20.0.9"}]}}`,
			http.StatusBadRequest, "HTTPBadRequest",
			"Invalid input for routes. Reason: '127.0.0.0/8' is not a routable CIDR.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, tc.method, tc.path, tc.body, token)

			assert.Equal(t, tc.status, status, "%s", body)
			assert.JSONEq(t, neutronErrorBody(tc.kind, tc.message), string(body))
		})
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/models/l3.py
func TestRouterGatewayPortDeletionAfterOwnerClearedWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	routerID := createPolicyNetworkResource(t, instance, routersPath,
		fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q}}}`, externalNetworkID), admin)
	portID := routerGatewayPortIDs(t, instance, routerID, admin)[0]
	port := "/network/v2.0/ports/" + portID
	status, body := networkPolicySend(t, instance, http.MethodPut, port, `{"port":{"device_owner":""}}`, admin)
	assert.Equal(t, http.StatusOK, status, "%s", body)

	status, body = networkPolicySend(t, instance, http.MethodDelete, port, "", admin)

	assert.Equal(t, http.StatusInternalServerError, status, "%s", body)
	assert.JSONEq(t, neutronErrorBody("HTTPInternalServerError",
		"Request Failed: internal server error while processing your request."), string(body))
	status, body = networkPolicySend(t, instance, http.MethodGet, port, "", admin)
	assert.Equal(t, http.StatusOK, status, "%s", body)
}
