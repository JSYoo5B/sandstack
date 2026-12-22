package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/port.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py
func TestPortDeviceAttributesWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	projectID := tokenProjectID(t, owner)
	member := imagePolicyToken(t, instance, projectID, "member")
	service := imagePolicyToken(t, instance, projectID, "service")
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, member)
	portBody := func(fields string) string {
		return `{"port":{"network_id":"` + networkID + `"` + fields + `}}`
	}
	portID := createPolicyNetworkResource(t, instance, portsPath, portBody(`,"device_id":"","device_owner":""`), member)
	portURL := portsPath + "/" + portID

	status, body := networkPolicySend(t, instance, http.MethodPost, portsPath,
		portBody(`,"device_owner":"compute:nova","device_id":"server"`), member)
	assert.Equal(t, http.StatusForbidden, status)
	assert.JSONEq(t, neutronPolicyRefusal(
		"((rule:create_port and rule:create_port:device_id) and rule:create_port:device_owner)"), string(body))

	status, body = networkPolicySend(t, instance, http.MethodPut, portURL, `{"port":{"device_id":""}}`, member)
	assert.Equal(t, http.StatusForbidden, status)
	assert.JSONEq(t, neutronPolicyRefusal("(rule:update_port and rule:update_port:device_id)"), string(body))

	for _, test := range []struct{ fields, message string }{
		{`"device_id":null`, "Invalid input for device_id. Reason: 'None' is not a valid string."},
		{`"device_owner":7`, "Invalid input for device_owner. Reason: '7' is not a valid string."},
		{`"device_id":"` + strings.Repeat("a", 256) + `"`, "Invalid input for device_id. Reason: '" +
			strings.Repeat("a", 256) + "' exceeds maximum length of 255."},
	} {
		status, body = networkPolicySend(t, instance, http.MethodPut, portURL, `{"port":{`+test.fields+`}}`, service)
		assert.Equal(t, http.StatusBadRequest, status)
		assert.Contains(t, string(body), test.message)
	}

	status, body = networkPolicySend(t, instance, http.MethodPut, portURL,
		`{"port":{"device_owner":"compute:nova","device_id":"server"}}`, service)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"device_id":"server","device_owner":"compute:nova"`)
}

func TestPortRouterDeviceOwnershipWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	projectID := tokenProjectID(t, owner)
	service := imagePolicyToken(t, instance, projectID, "service")
	admin := issueAdminToken(t, instance, "").ID
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, owner.Token())
	foreign := createControlFixture(t, instance, secondFixtureBody)
	other := createPolicyNetworkResource(t, instance, routersPath,
		`{"router":{"project_id":"`+foreign.ProjectID+`"}}`, admin)
	fields := `"device_owner":"network:router_interface","device_id":"` + other + `"`

	status, body := networkPolicySend(t, instance, http.MethodPost, portsPath,
		`{"port":{"network_id":"`+networkID+`",`+fields+`}}`, service)

	assert.Equal(t, http.StatusConflict, status)
	assert.JSONEq(t, `{"NeutronError":{"type":"DeviceIDNotOwnedByProject","message":"The following device_id `+
		other+` is not owned by your project or matches another project router.","detail":""}}`, string(body))
	portID := createPolicyNetworkResource(t, instance, portsPath,
		`{"port":{"network_id":"`+networkID+`"}}`, owner.Token())
	status, body = networkPolicySend(t, instance, http.MethodPut, portsPath+"/"+portID,
		`{"port":{`+fields+`}}`, service)
	assert.Equal(t, http.StatusConflict, status, "%s", body)
}

func TestGophercloudPortDeviceOwnerProtectsRouterPorts(t *testing.T) {
	instance := startServer(t, "")
	resources := createRouterInterfaceResources(t, authenticate(t, instance))
	admin := issueAdminToken(t, instance, "").ID
	routerID := createPolicyNetworkResource(t, instance, routersPath, `{"router":{}}`, admin)
	client, ctx := resources.service, t.Context()
	port, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: resources.networkID}).Extract()
	require.NoError(t, err)
	client.ProviderClient.SetToken(admin)
	gatewayOwner := "network:router_gateway"

	updated, err := ports.Update(ctx, client, port.ID,
		ports.UpdateOpts{DeviceOwner: &gatewayOwner, DeviceID: &routerID}).Extract()

	require.NoError(t, err)
	assert.Equal(t, routerID, updated.DeviceID)
	assert.Equal(t, gatewayOwner, updated.DeviceOwner)
	status, body := networkPolicySend(t, instance, http.MethodDelete, portsPath+"/"+port.ID, "", admin)
	assert.Equal(t, http.StatusConflict, status)
	assert.Contains(t, string(body), "Port "+port.ID+
		" cannot be deleted directly via the port API: has device owner network:router_gateway.")
	missing := "gone"
	_, err = ports.Update(ctx, client, port.ID, ports.UpdateOpts{DeviceID: &missing}).Extract()
	require.NoError(t, err)
	assert.NoError(t, ports.Delete(ctx, client, port.ID).ExtractErr())
}
