package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1474-L1552
func TestOnboardNetworkSubnetsWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	networkID := createPolicyNetworkResource(t, instance, "/network/v2.0/networks", `{"network":{}}`, token)
	subnetID := createPolicyNetworkResource(t, instance, "/network/v2.0/subnets",
		`{"subnet":{"network_id":"`+networkID+`","ip_version":4,"cidr":"10.20.0.0/24"}}`, token)
	poolID := createPolicyNetworkResource(t, instance, "/network/v2.0/subnetpools",
		`{"subnetpool":{"name":"pool","prefixes":["192.168.0.0/16"]}}`, token)
	path := "/network/v2.0/subnetpools/" + poolID + "/onboard_network_subnets"
	send := func(method, path, body string) (int, []byte) {
		return networkPolicySend(t, instance, method, path, body, token)
	}

	missingStatus, missing := send(http.MethodPut, path, `{}`)
	status, onboarded := send(http.MethodPut, path, `{"network_id":"`+networkID+`"}`)
	againStatus, again := send(http.MethodPut, path, `{"network_id":"`+networkID+`"}`)
	_, pool := send(http.MethodGet, "/network/v2.0/subnetpools/"+poolID, "")

	assert.Equal(t, http.StatusBadRequest, missingStatus)
	assert.JSONEq(t, neutronError("InvalidInput",
		"Invalid input for operation: network_id must be specified."), string(missing))
	require.Equal(t, http.StatusOK, status, "%s", onboarded)
	assert.JSONEq(t, `[{"id":"`+subnetID+`","cidr":"10.20.0.0/24"}]`, string(onboarded))
	assert.Equal(t, http.StatusBadRequest, againStatus)
	assert.JSONEq(t, neutronError("IllegalSubnetPoolUpdate",
		"Illegal subnetpool update : Onboarding subnet "+subnetID+
			": 10.20.0.0/24 conflicts with allocated prefixes in subnet pool "+poolID+"."), string(again))
	var body struct {
		SubnetPool struct {
			Prefixes []string `json:"prefixes"`
		} `json:"subnetpool"`
	}
	require.NoError(t, json.Unmarshal(pool, &body))
	assert.ElementsMatch(t, []string{"10.20.0.0/24", "192.168.0.0/16"}, body.SubnetPool.Prefixes)
}
