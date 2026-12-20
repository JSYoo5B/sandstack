package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func externalFixedIPsGateway(fixedIPs string) string {
	return fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q,"external_fixed_ips":%s}}}`,
		externalNetworkID, fixedIPs)
}

func routerGatewayInfo(t *testing.T, body []byte) string {
	t.Helper()
	var response struct {
		Router struct {
			Gateway json.RawMessage `json:"external_gateway_info"`
		} `json:"router"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	return string(response.Router.Gateway)
}

func routerGatewayPortIDs(t *testing.T, instance *httptest.Server, routerID, token string) []string {
	t.Helper()
	status, body := networkPolicySend(t, instance, http.MethodGet,
		portsPath+"?device_owner=network:router_gateway&device_id="+routerID, "", token)
	require.Equal(t, http.StatusOK, status, "%s", body)
	return listedIDs(t, body, "ports")
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/l3.py#L92-L104
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L237-L256
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L374-L455
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L517-L606
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py#L410-L449
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_backend_mixin.py#L484-L540
func TestRouterExternalFixedIPsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	send := func(method, path, body string) (int, []byte) {
		t.Helper()
		return networkPolicySend(t, instance, method, path, body, admin)
	}
	privateNetwork := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"name":"private"}}`, admin)
	privateSubnet := createPolicyNetworkResource(t, instance, subnetsPath, fmt.Sprintf(
		`{"subnet":{"network_id":%q,"cidr":"192.0.2.0/24","ip_version":4}}`, privateNetwork), admin)

	status, body := send(http.MethodPost, routersPath, externalFixedIPsGateway(fmt.Sprintf(
		`[{"subnet_id":%q,"ip_address":"203.0.113.10"}]`, externalSubnetID)))

	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.JSONEq(t, fmt.Sprintf(`{
		"network_id":%q,"enable_snat":true,
		"external_fixed_ips":[{"subnet_id":%q,"ip_address":"203.0.113.10"}]
	}`, externalNetworkID, externalSubnetID), routerGatewayInfo(t, body))
	var created struct {
		Router struct {
			ID string `json:"id"`
		} `json:"router"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	path := routersPath + "/" + created.Router.ID
	portIDs := routerGatewayPortIDs(t, instance, created.Router.ID, admin)
	require.Len(t, portIDs, 1)

	status, body = send(http.MethodPut, path, externalFixedIPsGateway(`[{"ip_address":"203.0.113.11"}]`))

	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, fmt.Sprintf(`{
		"network_id":%q,"enable_snat":true,
		"external_fixed_ips":[{"subnet_id":%q,"ip_address":"203.0.113.11"}]
	}`, externalNetworkID, externalSubnetID), routerGatewayInfo(t, body))
	assert.Equal(t, portIDs, routerGatewayPortIDs(t, instance, created.Router.ID, admin))
	updated := routerGatewayInfo(t, body)
	status, body = send(http.MethodPut, path, externalFixedIPsGateway(fmt.Sprintf(`[{"subnet_id":%q}]`, externalSubnetID)))
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, updated, routerGatewayInfo(t, body))

	holder := createPolicyNetworkResource(t, instance, routersPath,
		externalFixedIPsGateway(`[{"ip_address":"203.0.113.20"}]`), admin)
	invalidInput := func(reason string) string {
		return neutronErrorBody("HTTPBadRequest", "Invalid input for external_gateway_info. Reason: "+reason+".")
	}
	for _, tc := range []struct {
		name     string
		fixedIPs string
		status   int
		body     string
	}{
		{
			name: "not a list", fixedIPs: `"203.0.113.12"`, status: http.StatusBadRequest,
			body: invalidInput("Invalid data format for fixed IP: '203.0.113.12'"),
		},
		{
			name: "null list", fixedIPs: `null`, status: http.StatusBadRequest,
			body: invalidInput("Invalid data format for fixed IP: 'None'"),
		},
		{
			name: "entry not an object", fixedIPs: `[1]`, status: http.StatusBadRequest,
			body: invalidInput("Invalid data format for fixed IP: '1'"),
		},
		{
			name: "invalid address", fixedIPs: `[{"ip_address":"203.0.113.300"}]`, status: http.StatusBadRequest,
			body: invalidInput("'203.0.113.300' is not a valid IP address"),
		},
		{
			name: "zero-padded address", fixedIPs: `[{"ip_address":"203.0.113.012"}]`, status: http.StatusBadRequest,
			body: invalidInput("'203.0.113.012' is not an accepted IP address, '203.0.113.12' is recommended"),
		},
		{
			name:     "duplicate address",
			fixedIPs: `[{"ip_address":"203.0.113.12"},{"ip_address":"203.0.113.12"}]`,
			status:   http.StatusBadRequest,
			body:     invalidInput("Duplicate IP address '203.0.113.12'"),
		},
		{
			name: "invalid subnet ID", fixedIPs: `[{"subnet_id":"subnet"}]`, status: http.StatusBadRequest,
			body: invalidInput("'subnet' is not a valid UUID"),
		},
		{
			name: "subnet gateway address", fixedIPs: `[{"ip_address":"203.0.113.1"}]`, status: http.StatusBadRequest,
			body: neutronErrorBody("BadRequest",
				"Bad router request: External IP 203.0.113.1 is the same as the gateway IP."),
		},
		{
			name: "address outside the network", fixedIPs: `[{"ip_address":"198.51.100.5"}]`,
			status: http.StatusBadRequest,
			body: neutronErrorBody("InvalidIpForNetwork",
				"IP address 198.51.100.5 is not a valid IP for any of the subnets on the specified network."),
		},
		{
			name:     "address outside the subnet",
			fixedIPs: fmt.Sprintf(`[{"subnet_id":%q,"ip_address":"198.51.100.5"}]`, externalSubnetID),
			status:   http.StatusBadRequest,
			body: neutronErrorBody("InvalidIpForSubnet",
				"IP address 198.51.100.5 is not a valid IP for the specified subnet."),
		},
		{
			name:     "unknown subnet",
			fixedIPs: fmt.Sprintf(`[{"subnet_id":%q}]`, missingNetworkMarker),
			status:   http.StatusNotFound,
			body:     neutronErrorBody("SubnetNotFound", "Subnet "+missingNetworkMarker+" could not be found."),
		},
		{
			name:     "subnet on another network",
			fixedIPs: fmt.Sprintf(`[{"subnet_id":%q}]`, privateSubnet),
			status:   http.StatusBadRequest,
			body: neutronErrorBody("InvalidInput", fmt.Sprintf("Invalid input for operation: Failed to create port "+
				"on network %s, because fixed_ips included invalid subnet %s.", externalNetworkID, privateSubnet)),
		},
		{
			name: "neither subnet nor address", fixedIPs: `[{}]`, status: http.StatusBadRequest,
			body: neutronErrorBody("InvalidInput",
				"Invalid input for operation: IP allocation requires subnet_id or ip_address."),
		},
		{
			name: "allocated address", fixedIPs: `[{"ip_address":"203.0.113.20"}]`, status: http.StatusConflict,
			body: neutronErrorBody("IpAddressAlreadyAllocated",
				"IP address 203.0.113.20 already allocated in subnet "+externalSubnetID),
		},
		{
			name:     "allocated address after a free one",
			fixedIPs: `[{"ip_address":"203.0.113.12"},{"ip_address":"203.0.113.20"}]`,
			status:   http.StatusConflict,
			body: neutronErrorBody("IpAddressAlreadyAllocated",
				"IP address 203.0.113.20 already allocated in subnet "+externalSubnetID),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			createStatus, createBody := send(http.MethodPost, routersPath, externalFixedIPsGateway(tc.fixedIPs))
			updateStatus, updateBody := send(http.MethodPut, path, externalFixedIPsGateway(tc.fixedIPs))

			assert.Equal(t, tc.status, createStatus)
			assert.JSONEq(t, tc.body, string(createBody))
			assert.Equal(t, tc.status, updateStatus)
			assert.JSONEq(t, tc.body, string(updateBody))
		})
	}
	status, body = send(http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, updated, routerGatewayInfo(t, body))
	status, body = send(http.MethodGet, routersPath, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.ElementsMatch(t, []string{created.Router.ID, holder}, listedIDs(t, body, "routers"))

	status, body = send(http.MethodPut, path, `{"router":{"external_gateway_info":{}}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, "null", routerGatewayInfo(t, body))
	assert.Empty(t, routerGatewayPortIDs(t, instance, created.Router.ID, admin))
	status, body = send(http.MethodDelete, routersPath+"/"+holder, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, address := range []string{"203.0.113.11", "203.0.113.20"} {
		status, body = send(http.MethodPost, routersPath, externalFixedIPsGateway(`[{"ip_address":"`+address+`"}]`))
		assert.Equal(t, http.StatusCreated, status, "%s", body)
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/router.py#L144-L157
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/router.py#L310-L322
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/policy.py#L146-L176
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L571-L606
func TestRouterExternalFixedIPsPolicyWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance).Token()
	routerID := createPolicyNetworkResource(t, instance, routersPath,
		fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q}}}`, externalNetworkID), owner)
	path := routersPath + "/" + routerID
	_, before := networkPolicySend(t, instance, http.MethodGet, path, "", owner)
	withSNAT := fmt.Sprintf(`{"router":{"external_gateway_info":{
		"enable_snat":true,"external_fixed_ips":[],"network_id":%q}}}`, externalNetworkID)

	createStatus, createBody := networkPolicySend(t, instance, http.MethodPost, routersPath,
		externalFixedIPsGateway(`[{"ip_address":"203.0.113.10"}]`), owner)
	updateStatus, updateBody := networkPolicySend(t, instance, http.MethodPut, path, withSNAT, owner)
	invalidStatus, invalidBody := networkPolicySend(t, instance, http.MethodPut, path,
		externalFixedIPsGateway(`[{"ip_address":"invalid"}]`), owner)
	_, after := networkPolicySend(t, instance, http.MethodGet, path, "", owner)

	assert.Equal(t, http.StatusForbidden, createStatus)
	assert.JSONEq(t, neutronPolicyRefusal("(rule:create_router and (rule:create_router:external_gateway_info and "+
		"(rule:create_router:external_gateway_info:network_id and "+
		"rule:create_router:external_gateway_info:external_fixed_ips)))"), string(createBody))
	assert.Equal(t, http.StatusForbidden, updateStatus)
	assert.JSONEq(t, neutronPolicyRefusal("(rule:update_router and (rule:update_router:external_gateway_info and "+
		"(rule:update_router:external_gateway_info:network_id and "+
		"rule:update_router:external_gateway_info:external_fixed_ips and "+
		"rule:update_router:external_gateway_info:enable_snat)))"), string(updateBody))
	assert.Equal(t, http.StatusBadRequest, invalidStatus)
	assert.JSONEq(t, neutronErrorBody("HTTPBadRequest",
		"Invalid input for external_gateway_info. Reason: 'invalid' is not a valid IP address."), string(invalidBody))
	assert.JSONEq(t, string(before), string(after))
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/layer3/routers/requests.go
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/layer3/routers/results.go
func TestGophercloudSetsRouterExternalFixedIPs(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	member, err := openstack.NewNetworkV2(owner, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	requested := routers.GatewayInfo{
		NetworkID:        externalNetworkID,
		ExternalFixedIPs: []routers.ExternalFixedIP{{SubnetID: externalSubnetID, IPAddress: "203.0.113.40"}},
	}

	_, memberErr := routers.Create(ctx, member, routers.CreateOpts{Name: "member", GatewayInfo: &requested}).Extract()
	created, err := routers.Create(ctx, admin, routers.CreateOpts{Name: "edge", GatewayInfo: &requested}).Extract()
	require.NoError(t, err)
	gatewayPorts := func() []ports.Port {
		t.Helper()
		pages, err := ports.List(admin, ports.ListOpts{DeviceID: created.ID}).AllPages(ctx)
		require.NoError(t, err)
		listed, err := ports.ExtractPorts(pages)
		require.NoError(t, err)
		return listed
	}
	createdPorts := gatewayPorts()
	moved, err := routers.Update(ctx, admin, created.ID, routers.UpdateOpts{GatewayInfo: &routers.GatewayInfo{
		NetworkID:        externalNetworkID,
		ExternalFixedIPs: []routers.ExternalFixedIP{{IPAddress: "203.0.113.41"}},
	}}).Extract()
	require.NoError(t, err)
	movedPorts := gatewayPorts()
	_, conflictErr := routers.Create(ctx, admin, routers.CreateOpts{Name: "conflict", GatewayInfo: &routers.GatewayInfo{
		NetworkID:        externalNetworkID,
		ExternalFixedIPs: []routers.ExternalFixedIP{{IPAddress: "203.0.113.41"}},
	}}).Extract()
	cleared, err := routers.Update(ctx, admin, created.ID, routers.UpdateOpts{
		GatewayInfo: &routers.GatewayInfo{},
	}).Extract()
	require.NoError(t, err)
	reused, err := routers.Create(ctx, admin, routers.CreateOpts{Name: "reused", GatewayInfo: &routers.GatewayInfo{
		NetworkID:        externalNetworkID,
		ExternalFixedIPs: []routers.ExternalFixedIP{{IPAddress: "203.0.113.41"}},
	}}).Extract()
	require.NoError(t, err)

	assert.True(t, gophercloud.ResponseCodeIs(memberErr, http.StatusForbidden), "%v", memberErr)
	assert.Equal(t, requested.ExternalFixedIPs, created.GatewayInfo.ExternalFixedIPs)
	require.Len(t, createdPorts, 1)
	assert.Equal(t, "network:router_gateway", createdPorts[0].DeviceOwner)
	assert.Equal(t, []ports.IP{{SubnetID: externalSubnetID, IPAddress: "203.0.113.40"}}, createdPorts[0].FixedIPs)
	assert.Equal(t, []routers.ExternalFixedIP{{SubnetID: externalSubnetID, IPAddress: "203.0.113.41"}},
		moved.GatewayInfo.ExternalFixedIPs)
	require.Len(t, movedPorts, 1)
	assert.Equal(t, createdPorts[0].ID, movedPorts[0].ID)
	assert.Equal(t, []ports.IP{{SubnetID: externalSubnetID, IPAddress: "203.0.113.41"}}, movedPorts[0].FixedIPs)
	assert.True(t, gophercloud.ResponseCodeIs(conflictErr, http.StatusConflict), "%v", conflictErr)
	assert.Equal(t, routers.GatewayInfo{}, cleared.GatewayInfo)
	assert.Equal(t, []routers.ExternalFixedIP{{SubnetID: externalSubnetID, IPAddress: "203.0.113.41"}},
		reused.GatewayInfo.ExternalFixedIPs)
}

func TestRouterSeveralExternalFixedIPsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	send := func(method, path, body string) (int, []byte) {
		t.Helper()
		return networkPolicySend(t, instance, method, path, body, admin)
	}
	gatewayInfo := func(addresses ...string) string {
		fixedIPs := make([]string, len(addresses))
		for i, address := range addresses {
			fixedIPs[i] = fmt.Sprintf(`{"subnet_id":%q,"ip_address":%q}`, externalSubnetID, address)
		}
		return fmt.Sprintf(`{"network_id":%q,"enable_snat":true,"external_fixed_ips":[%s]}`,
			externalNetworkID, strings.Join(fixedIPs, ","))
	}

	// https://docs.openstack.org/api-ref/network/v2/#create-router
	status, body := send(http.MethodPost, routersPath, externalFixedIPsGateway(fmt.Sprintf(
		`[{"subnet_id":%q},{"ip_address":"203.0.113.30"}]`, externalSubnetID)))
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		Router struct {
			ID string `json:"id"`
		} `json:"router"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	assert.JSONEq(t, gatewayInfo("203.0.113.2", "203.0.113.30"), routerGatewayInfo(t, body))
	path := routersPath + "/" + created.Router.ID

	// https://docs.openstack.org/api-ref/network/v2/#update-router
	status, body = send(http.MethodPut, path, externalFixedIPsGateway(
		`[{"ip_address":"203.0.113.30"},{"ip_address":"203.0.113.31"}]`))
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, gatewayInfo("203.0.113.30", "203.0.113.31"), routerGatewayInfo(t, body))
	status, body = send(http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, gatewayInfo("203.0.113.30", "203.0.113.31"), routerGatewayInfo(t, body))
	portIDs := routerGatewayPortIDs(t, instance, created.Router.ID, admin)
	require.Len(t, portIDs, 1)
	status, body = send(http.MethodGet, portsPath+"?fixed_ips=ip_address%3D203.0.113.31", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Equal(t, portIDs, listedIDs(t, body, "ports"))
}
