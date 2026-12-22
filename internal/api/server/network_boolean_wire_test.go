package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py
func TestNeutronBooleanAttributeConversionWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	networkID := createPolicyNetworkResource(t, instance, networksPath,
		`{"network":{"admin_state_up":"True","shared":0,"port_security_enabled":"no"}}`, token)
	subnetID := createPolicyNetworkResource(t, instance, networkPolicySubnetsPath,
		`{"subnet":{"network_id":"`+networkID+`","cidr":"10.9.0.0/24","ip_version":4,"enable_dhcp":"off"}}`, token)
	portID := createPolicyNetworkResource(t, instance, portsPath,
		`{"port":{"network_id":"`+networkID+`","admin_state_up":"false"}}`, token)
	routerID := createPolicyNetworkResource(t, instance, routersPath, `{"router":{"admin_state_up":"0"}}`, token)

	for _, test := range []struct{ path, field, want string }{
		{networksPath + "/" + networkID, "network", `"port_security_enabled":false`},
		{networkPolicySubnetsPath + "/" + subnetID, "subnet", `"enable_dhcp":false`},
		{portsPath + "/" + portID, "port", `"admin_state_up":false`},
		{routersPath + "/" + routerID, "router", `"admin_state_up":false`},
	} {
		status, body := networkPolicySend(t, instance, http.MethodGet, test.path, "", token)
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.Contains(t, string(body), test.want)
	}
	for _, test := range []struct{ path, body, value string }{
		{networksPath + "/" + networkID, `{"network":{"admin_state_up":null}}`, "None"},
		{networkPolicySubnetsPath + "/" + subnetID, `{"subnet":{"enable_dhcp":"maybe"}}`, "maybe"},
		{portsPath + "/" + portID, `{"port":{"port_security_enabled":2}}`, "2"},
		{routersPath + "/" + routerID, `{"router":{"admin_state_up":[]}}`, "[]"},
	} {
		status, body := networkPolicySend(t, instance, http.MethodPut, test.path, test.body, token)
		assert.Equal(t, http.StatusBadRequest, status)
		assert.JSONEq(t, `{"NeutronError":{"type":"InvalidInput","message":"Invalid input for operation: '`+
			test.value+`' cannot be converted to boolean.","detail":""}}`, string(body))
	}
	status, body := networkPolicySend(t, instance, http.MethodPut, portsPath+"/"+portID,
		`{"port":{"admin_state_up":1}}`, token)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"admin_state_up":true`)
}
