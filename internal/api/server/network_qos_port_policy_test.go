package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/qos/policies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPortNetworkQoSPolicyWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	member := imagePolicyToken(t, instance, tokenProjectID(t, owner), "member")
	policyID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{"name":"hidden"}}`, admin)
	networkID := createPolicyNetworkResource(t, instance, "/network/v2.0/networks",
		`{"network":{"name":"n"}}`, member)

	portStatus, created := networkPolicySend(t, instance, http.MethodPost, "/network/v2.0/ports",
		`{"port":{"network_id":"`+networkID+`"}}`, member)
	var port struct {
		Port struct {
			ID       string  `json:"id"`
			Own      *string `json:"qos_policy_id"`
			Network  *string `json:"qos_network_policy_id"`
			Revision int     `json:"revision_number"`
		} `json:"port"`
	}
	require.Equal(t, http.StatusCreated, portStatus, "%s", created)
	require.NoError(t, json.Unmarshal(created, &port))
	initial := port.Port
	path := "/network/v2.0/ports/" + initial.ID

	setStatus, set := networkPolicySend(t, instance, http.MethodPut, "/network/v2.0/networks/"+networkID,
		`{"network":{"qos_policy_id":"`+policyID+`"}}`, admin)
	require.Equal(t, http.StatusOK, setStatus, "%s", set)
	_, shown := networkPolicySend(t, instance, http.MethodGet, path, "", member)
	require.NoError(t, json.Unmarshal(shown, &port))
	_, listed := networkPolicySend(t, instance, http.MethodGet,
		"/network/v2.0/ports?fields=qos_network_policy_id&network_id="+networkID, "", member)
	filterStatus, filtered := networkPolicySend(t, instance, http.MethodGet,
		"/network/v2.0/ports?qos_network_policy_id="+policyID, "", member)
	sortStatus, sorted := networkPolicySend(t, instance, http.MethodGet,
		"/network/v2.0/ports?sort_key=qos_network_policy_id&sort_dir=asc", "", member)
	postStatus, posted := networkPolicySend(t, instance, http.MethodPost, "/network/v2.0/ports",
		`{"port":{"network_id":"`+networkID+`","qos_network_policy_id":null}}`, admin)
	putStatus, put := networkPolicySend(t, instance, http.MethodPut, path,
		`{"port":{"qos_network_policy_id":null}}`, admin)

	assert.Nil(t, initial.Network)
	assert.Nil(t, port.Port.Own)
	require.NotNil(t, port.Port.Network)
	assert.Equal(t, policyID, *port.Port.Network)
	assert.Equal(t, initial.Revision, port.Port.Revision)
	assert.JSONEq(t, `{"ports":[{"qos_network_policy_id":"`+policyID+`"}]}`, string(listed))
	assert.Equal(t, http.StatusBadRequest, filterStatus)
	assert.Contains(t, string(filtered), "['qos_network_policy_id'] is invalid attribute for filtering")
	assert.Equal(t, http.StatusBadRequest, sortStatus)
	assert.Contains(t, string(sorted), "is invalid attribute for sort_keys")
	assert.Equal(t, http.StatusBadRequest, postStatus)
	assert.Contains(t, string(posted), "Attribute 'qos_network_policy_id' not allowed in POST")
	assert.Equal(t, http.StatusBadRequest, putStatus)
	assert.Contains(t, string(put), "Cannot update read-only attribute qos_network_policy_id")
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/qos/policies/requests.go
func TestGophercloudReadsPortNetworkQoSPolicy(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	policy, err := policies.Create(ctx, client, policies.CreateOpts{Name: "p"}).Extract()
	require.NoError(t, err)
	network, err := networks.Create(ctx, client, policies.NetworkCreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{Name: "n"}, QoSPolicyID: policy.ID,
	}).Extract()
	require.NoError(t, err)

	var port struct {
		NetworkPolicyID string `json:"qos_network_policy_id"`
	}
	require.NoError(t, ports.Create(ctx, client, ports.CreateOpts{NetworkID: network.ID}).ExtractInto(&port))

	assert.Equal(t, policy.ID, port.NetworkPolicyID)
}
