package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_gateway_ip_qos.py
func TestExternalGatewayActionsKeepQoSPolicyWire(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID
	policyID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{"name":"limited"}}`, token)
	externalID := createPolicyNetworkResource(t, instance, "/network/v2.0/networks",
		`{"network":{"router:external":true}}`, token)
	createPolicyNetworkResource(t, instance, "/network/v2.0/subnets",
		`{"subnet":{"network_id":"`+externalID+`","ip_version":4,"cidr":"192.0.2.0/24"}}`, token)
	routerID := createPolicyNetworkResource(t, instance, "/network/v2.0/routers", `{"router":{}}`, token)
	path := "/network/v2.0/routers/" + routerID
	gateway := `{"router":{"external_gateways":[{"network_id":"` + externalID + `","qos_policy_id":`
	change := func(action, policy string) (int, *string) {
		t.Helper()
		status, body := networkPolicySend(t, instance, http.MethodPut, path+"/"+action, gateway+policy+`}]}}`, token)
		var response struct {
			Router struct {
				Gateway struct {
					Policy *string `json:"qos_policy_id"`
				} `json:"external_gateway_info"`
			} `json:"router"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		return status, response.Router.Gateway.Policy
	}

	addStatus, added := change("add_external_gateways", `"`+policyID+`"`)
	deleteStatus, deleted := networkPolicySend(t, instance, http.MethodDelete,
		qosPoliciesPath+"/"+policyID, "", token)
	clearStatus, cleared := change("update_external_gateways", "null")
	updateStatus, updated := change("update_external_gateways", `"`+policyID+`"`)
	missingStatus, _ := change("update_external_gateways", `"00000000-0000-4000-8000-000000000000"`)

	require.Equal(t, http.StatusOK, addStatus)
	require.NotNil(t, added)
	assert.Equal(t, policyID, *added)
	assert.Equal(t, http.StatusConflict, deleteStatus, "%s", deleted)
	assert.Equal(t, http.StatusOK, clearStatus)
	assert.Nil(t, cleared)
	assert.Equal(t, http.StatusOK, updateStatus)
	require.NotNil(t, updated)
	assert.Equal(t, policyID, *updated)
	assert.Equal(t, http.StatusNotFound, missingStatus)
}
