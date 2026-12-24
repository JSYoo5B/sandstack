package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Neutron collects the addresses of every router port except the gateway that
// changes, and falls back to all ports of the router when that leaves none.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L413-L455
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/extraroute_db.py#L97-L124
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/tests/unit/extensions/test_extraroute.py#L449-L484
func TestGophercloudClearsGatewayOfRouterWithOnlyExternalRoutes(t *testing.T) {
	provider := authenticate(t, startServer(t, ""))
	resources := createRouterInterfaceResources(t, provider)
	ctx := t.Context()
	routes := []routers.Route{{DestinationCIDR: "198.51.100.0/24", NextHop: "203.0.113.200"}}
	_, err := routers.Update(ctx, resources.service, resources.routerID, routers.UpdateOpts{
		GatewayInfo: &routers.GatewayInfo{NetworkID: externalNetworkID},
	}).Extract()
	require.NoError(t, err)
	_, err = routers.Update(ctx, resources.service, resources.routerID, routers.UpdateOpts{Routes: &routes}).Extract()
	require.NoError(t, err)

	cleared, err := routers.Update(ctx, resources.service, resources.routerID, routers.UpdateOpts{
		GatewayInfo: &routers.GatewayInfo{},
	}).Extract()

	require.NoError(t, err)
	assert.Empty(t, cleared.GatewayInfo.NetworkID)
	assert.Equal(t, routes, cleared.Routes)
}

func TestRouterGatewayRouteCheckPrecedesFloatingIPCheckWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	_, err := floatingips.Create(t.Context(), resources.service, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID, PortID: resources.portID,
	}).Extract()
	require.NoError(t, err)
	path := routersPath + "/" + resources.routerID
	status, body := networkPolicySend(t, instance, http.MethodPut, path,
		`{"router":{"routes":[{"destination":"198.51.100.0/24","nexthop":"203.0.113.200"}]}}`, provider.Token())
	require.Equal(t, http.StatusOK, status, "%s", body)
	refusal := neutronError("InvalidRoutes", "Invalid format for routes: [{'destination': '198.51.100.0/24', "+
		"'nexthop': '203.0.113.200'}], the nexthop is not connected with router")

	for _, tc := range []struct{ name, path, body string }{
		{"gateway update", path, `{"router":{"external_gateway_info":null}}`},
		{"gateway removal", path + "/remove_external_gateways", fmt.Sprintf(
			`{"router":{"external_gateways":[{"network_id":%q}]}}`, resources.externalNetworkID)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, http.MethodPut, tc.path, tc.body, issueAdminToken(t, instance, "").ID)

			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
			assert.JSONEq(t, refusal, string(body))
		})
	}
}

// Neutron reads the gateway network with the caller's context, so an
// administrator sees every network whoever owns the router.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_db.py#L413-L421
func TestAdministratorSetsGatewayNetworkHiddenFromRouterOwnerWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	internal := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"tenant_id":"other"}}`, admin)
	external := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"tenant_id":"other"}}`, admin)
	createPolicyNetworkResource(t, instance, subnetsPath, fmt.Sprintf(
		`{"subnet":{"network_id":%q,"tenant_id":"other","cidr":"192.0.2.0/24","ip_version":4}}`, external), admin)
	createPolicyNetworkResource(t, instance, rbacPoliciesPath, fmt.Sprintf(`{"rbac_policy":{"object_type":"network",`+
		`"object_id":%q,"target_tenant":"0123456789abcdef0123456789abcdef","action":"access_as_external"}}`, external), admin)
	path := routersPath + "/" + createPolicyNetworkResource(t, instance, routersPath, `{"router":{}}`, token)
	gateway := func(networkID string) string {
		return fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q}}}`, networkID)
	}
	gateways := func(networkID string) string {
		return fmt.Sprintf(`{"router":{"external_gateways":[{"network_id":%q}]}}`, networkID)
	}

	status, body := networkPolicySend(t, instance, http.MethodPut, path, gateway(external), token)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	for _, tc := range []struct{ path, body string }{
		{path, gateway(internal)}, {path + "/add_external_gateways", gateways(internal)},
	} {
		status, body = networkPolicySend(t, instance, http.MethodPut, tc.path, tc.body, admin)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		assert.JSONEq(t, neutronError("BadRequest",
			"Bad router request: Network "+internal+" is not an external network."), string(body))
	}
	for _, tc := range []struct{ path, body string }{
		{path, gateway(external)}, {path + "/add_external_gateways", gateways(external)},
	} {
		status, body = networkPolicySend(t, instance, http.MethodPut, tc.path, tc.body, admin)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var updated struct {
			Router struct {
				Gateway struct {
					NetworkID string `json:"network_id"`
				} `json:"external_gateway_info"`
			} `json:"router"`
		}
		require.NoError(t, json.Unmarshal(body, &updated))
		assert.Equal(t, external, updated.Router.Gateway.NetworkID)
	}
}
