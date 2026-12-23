package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_gateway_ip_qos.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py
func TestQoSFloatingIPAndGatewayWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	networkID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/networks",
		`{"network":{"router:external":true}}`, admin)
	createPolicyNetworkResource(t, instance, networkPath+"/v2.0/subnets",
		`{"subnet":{"network_id":"`+networkID+`","ip_version":4,"cidr":"203.0.113.0/24"}}`, admin)
	policyID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{}}`, admin)
	routerID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/routers",
		`{"router":{"external_gateway_info":{"network_id":"`+networkID+`","qos_policy_id":"`+policyID+`"}}}`, admin)
	floatingID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/floatingips",
		`{"floatingip":{"floating_network_id":"`+networkID+`"}}`, admin)
	floatingPath := networkPath + "/v2.0/floatingips/" + floatingID

	privateStatus, private := networkPolicySend(t, instance, http.MethodPost, networkPath+"/v2.0/floatingips",
		`{"floatingip":{"floating_network_id":"`+networkID+`","qos_policy_id":"`+policyID+`"}}`, member)
	routerUseStatus, routerUse := networkPolicySend(t, instance, http.MethodDelete,
		qosPoliciesPath+"/"+policyID, "", admin)
	bindStatus, bound := networkPolicySend(t, instance, http.MethodPut, floatingPath,
		`{"floatingip":{"qos_policy_id":"`+policyID+`"}}`, admin)
	_, fipUse := networkPolicySend(t, instance, http.MethodDelete, qosPoliciesPath+"/"+policyID, "", admin)
	client := adminNetworkClient(t, instance.URL, admin)
	_, err := floatingips.Update(t.Context(), client, floatingID, floatingips.UpdateOpts{}).Extract()
	require.NoError(t, err)
	cleared, err := routers.Update(t.Context(), client, routerID, routers.UpdateOpts{
		GatewayInfo: &routers.GatewayInfo{},
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, http.StatusNotFound, privateStatus)
	assert.JSONEq(t, neutronError("QosPolicyNotFound", "QoS policy "+policyID+" could not be found."), string(private))
	assert.Equal(t, http.StatusConflict, routerUseStatus)
	assert.JSONEq(t, neutronError("QosPolicyInUse",
		"QoS Policy "+policyID+" is used by router "+routerID+"."), string(routerUse))
	assert.Equal(t, http.StatusOK, bindStatus)
	assert.Contains(t, string(bound), `"qos_policy_id":"`+policyID+`"`)
	assert.JSONEq(t, neutronError("QosPolicyInUse",
		"QoS Policy "+policyID+" is used by fip "+floatingID+"."), string(fipUse))
	assert.Empty(t, cleared.GatewayInfo.NetworkID)
}
