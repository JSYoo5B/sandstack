package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/ovn_l3/plugin.py
func TestRouterPortFixedIPUpdates(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	client := adminNetworkClient(t, instance.URL, admin)
	ctx := t.Context()
	externalID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/networks",
		`{"network":{"router:external":true}}`, admin)
	createPolicyNetworkResource(t, instance, networkPath+"/v2.0/subnets",
		`{"subnet":{"network_id":"`+externalID+`","ip_version":4,"cidr":"203.0.113.0/24"}}`, admin)
	networkID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/networks", `{"network":{}}`, admin)
	subnetID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/subnets",
		`{"subnet":{"network_id":"`+networkID+`","ip_version":4,"cidr":"10.0.0.0/24"}}`, admin)
	routerID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/routers",
		`{"router":{"external_gateway_info":{"network_id":"`+externalID+`"}}}`, admin)
	added, err := routers.AddInterface(ctx, client, routerID,
		routers.AddInterfaceOpts{SubnetID: subnetID}).Extract()
	require.NoError(t, err)
	router, err := routers.Get(ctx, client, routerID).Extract()
	require.NoError(t, err)
	gateways, err := ports.List(client, ports.ListOpts{
		DeviceID: routerID, DeviceOwner: "network:router_gateway",
	}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := ports.ExtractPorts(gateways)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	gatewayID := listed[0].ID

	moved, err := ports.Update(ctx, client, added.PortID, ports.UpdateOpts{
		FixedIPs: []ports.IP{{SubnetID: subnetID, IPAddress: "10.0.0.9"}},
	}).Extract()
	require.NoError(t, err)
	_, err = ports.Update(ctx, client, gatewayID, ports.UpdateOpts{
		FixedIPs: []ports.IP{{IPAddress: "203.0.113.200"}},
	}).Extract()
	require.NoError(t, err)
	updated, err := routers.Get(ctx, client, routerID).Extract()
	require.NoError(t, err)
	interfaceStatus, interfaceBody := networkPolicySend(t, instance, http.MethodPut,
		networkPath+"/v2.0/ports/"+added.PortID, `{"port":{"fixed_ips":[]}}`, admin)
	gatewayStatus, gatewayBody := networkPolicySend(t, instance, http.MethodPut,
		networkPath+"/v2.0/ports/"+gatewayID, `{"port":{"fixed_ips":[]}}`, admin)

	assert.Equal(t, "10.0.0.9", moved.FixedIPs[0].IPAddress)
	require.Len(t, router.GatewayInfo.ExternalFixedIPs, 1)
	require.Len(t, updated.GatewayInfo.ExternalFixedIPs, 1)
	assert.Equal(t, "203.0.113.200", updated.GatewayInfo.ExternalFixedIPs[0].IPAddress)
	assert.Equal(t, http.StatusConflict, interfaceStatus)
	assert.JSONEq(t, neutronError("ServicePortInUse", "Port "+added.PortID+
		" cannot be deleted directly via the port API: Router port must have at least one IP."),
		string(interfaceBody))
	assert.Equal(t, http.StatusConflict, gatewayStatus)
	assert.Contains(t, string(gatewayBody), "Router port must have at least one IP.")
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py
func TestPortUpdateKeepsFloatingIPFixedAddress(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	externalID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/networks",
		`{"network":{"router:external":true}}`, admin)
	createPolicyNetworkResource(t, instance, networkPath+"/v2.0/subnets",
		`{"subnet":{"network_id":"`+externalID+`","ip_version":4,"cidr":"203.0.113.0/24"}}`, admin)
	networkID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/networks", `{"network":{}}`, admin)
	subnetID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/subnets",
		`{"subnet":{"network_id":"`+networkID+`","ip_version":4,"cidr":"10.0.0.0/24"}}`, admin)
	routerID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/routers",
		`{"router":{"external_gateway_info":{"network_id":"`+externalID+`"}}}`, admin)
	status, body := networkPolicySend(t, instance, http.MethodPut,
		networkPath+"/v2.0/routers/"+routerID+"/add_router_interface", `{"subnet_id":"`+subnetID+`"}`, admin)
	require.Equal(t, http.StatusOK, status, "%s", body)
	portID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/ports",
		`{"port":{"network_id":"`+networkID+`","fixed_ips":[{"ip_address":"10.0.0.20"}]}}`, admin)
	createPolicyNetworkResource(t, instance, networkPath+"/v2.0/floatingips",
		`{"floatingip":{"floating_network_id":"`+externalID+`","port_id":"`+portID+`"}}`, admin)
	path := networkPath + "/v2.0/ports/" + portID
	want := neutronError("BadRequest", "Bad port request: Cannot update the fixed_ips of the port "+portID+
		", because its original fixed_ip has been associated to a floating ip.")

	for _, fixedIPs := range []string{
		`[]`, `[{"subnet_id":"` + subnetID + `"}]`, `[{"ip_address":"10.0.0.21"}]`,
	} {
		status, body = networkPolicySend(t, instance, http.MethodPut, path,
			`{"port":{"fixed_ips":`+fixedIPs+`}}`, admin)

		assert.Equal(t, http.StatusBadRequest, status, fixedIPs)
		assert.JSONEq(t, want, string(body), fixedIPs)
	}
	status, body = networkPolicySend(t, instance, http.MethodPut, path,
		`{"port":{"fixed_ips":[{"ip_address":"10.0.0.20"},{"ip_address":"10.0.0.21"}]}}`, admin)

	assert.Equal(t, http.StatusOK, status, "%s", body)
}
