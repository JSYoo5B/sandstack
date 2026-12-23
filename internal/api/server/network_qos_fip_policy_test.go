package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_fip_qos.py
func TestFloatingIPNetworkQoSPolicyWire(t *testing.T) {
	instance := startServer(t, "")
	member := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	policyID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{"name":"hidden"}}`, admin)
	networkID := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/networks",
		`{"network":{"router:external":true}}`, admin)
	createPolicyNetworkResource(t, instance, networkPath+"/v2.0/subnets",
		`{"subnet":{"network_id":"`+networkID+`","ip_version":4,"cidr":"203.0.113.0/24"}}`, admin)
	collection := networkPath + "/v2.0/floatingips"

	createStatus, created := networkPolicySend(t, instance, http.MethodPost, collection,
		`{"floatingip":{"floating_network_id":"`+networkID+`"}}`, member)
	var response struct {
		FloatingIP struct {
			ID       string  `json:"id"`
			Own      *string `json:"qos_policy_id"`
			Network  *string `json:"qos_network_policy_id"`
			Revision int     `json:"revision_number"`
		} `json:"floatingip"`
	}
	require.Equal(t, http.StatusCreated, createStatus, "%s", created)
	require.NoError(t, json.Unmarshal(created, &response))
	initial := response.FloatingIP
	path := collection + "/" + initial.ID

	setStatus, set := networkPolicySend(t, instance, http.MethodPut, networkPath+"/v2.0/networks/"+networkID,
		`{"network":{"qos_policy_id":"`+policyID+`"}}`, admin)
	require.Equal(t, http.StatusOK, setStatus, "%s", set)
	updateStatus, updated := networkPolicySend(t, instance, http.MethodPut, path,
		`{"floatingip":{"description":"d"}}`, member)
	require.Equal(t, http.StatusOK, updateStatus, "%s", updated)
	require.NoError(t, json.Unmarshal(updated, &response))
	_, listed := networkPolicySend(t, instance, http.MethodGet,
		collection+"?fields=qos_network_policy_id", "", member)
	filterStatus, filtered := networkPolicySend(t, instance, http.MethodGet,
		collection+"?qos_network_policy_id="+policyID, "", member)
	sortStatus, sorted := networkPolicySend(t, instance, http.MethodGet,
		collection+"?sort_key=qos_network_policy_id&sort_dir=asc", "", member)
	postStatus, posted := networkPolicySend(t, instance, http.MethodPost, collection,
		`{"floatingip":{"floating_network_id":"`+networkID+`","qos_network_policy_id":null}}`, admin)
	putStatus, put := networkPolicySend(t, instance, http.MethodPut, path,
		`{"floatingip":{"qos_network_policy_id":null}}`, admin)

	assert.Nil(t, initial.Network)
	assert.Nil(t, response.FloatingIP.Own)
	require.NotNil(t, response.FloatingIP.Network)
	assert.Equal(t, policyID, *response.FloatingIP.Network)
	assert.Equal(t, initial.Revision+1, response.FloatingIP.Revision)
	assert.JSONEq(t, `{"floatingips":[{"qos_network_policy_id":"`+policyID+`"}]}`, string(listed))
	assert.Equal(t, http.StatusBadRequest, filterStatus)
	assert.Contains(t, string(filtered), "['qos_network_policy_id'] is invalid attribute for filtering")
	assert.Equal(t, http.StatusBadRequest, sortStatus)
	assert.Contains(t, string(sorted), "is invalid attribute for sort_keys")
	assert.Equal(t, http.StatusBadRequest, postStatus)
	assert.Contains(t, string(posted), "Attribute 'qos_network_policy_id' not allowed in POST")
	assert.Equal(t, http.StatusBadRequest, putStatus)
	assert.Contains(t, string(put), "Cannot update read-only attribute qos_network_policy_id")

	client := adminNetworkClient(t, instance.URL, admin)
	var shown struct {
		NetworkPolicyID string `json:"qos_network_policy_id"`
	}
	require.NoError(t, floatingips.Get(t.Context(), client, initial.ID).ExtractInto(&shown))
	assert.Equal(t, policyID, shown.NetworkPolicyID)
}
