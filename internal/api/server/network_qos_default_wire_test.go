package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_default.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/qos/policy.py
func TestQoSDefaultPolicyWire(t *testing.T) {
	instance := startServer(t, "")
	project := tokenProjectID(t, authenticate(t, instance))
	member := imagePolicyToken(t, instance, project, "manager")
	admin := issueAdminToken(t, instance, "").ID
	create := `{"policy":{"is_default":"yes","project_id":"` + project + `"}}`
	conflict := neutronError("QoSPolicyDefaultAlreadyExists",
		"A default QoS policy exists for project "+project+".")

	createStatus, created := networkPolicySend(t, instance, http.MethodPost, qosPoliciesPath, create, admin)
	require.Equal(t, http.StatusCreated, createStatus, "%s", created)
	first := decodeQoSDefault(t, created)
	path := qosPoliciesPath + "/" + first.ID
	_, shown := networkPolicySend(t, instance, http.MethodGet, path, "", member)
	secondID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{}}`, member)
	duplicateStatus, duplicate := networkPolicySend(t, instance, http.MethodPost, qosPoliciesPath, create, admin)
	updateStatus, update := networkPolicySend(t, instance, http.MethodPut, qosPoliciesPath+"/"+secondID,
		`{"policy":{"is_default":true}}`, member)
	againStatus, again := networkPolicySend(t, instance, http.MethodPut, path,
		`{"policy":{"is_default":true}}`, member)
	_, listed := networkPolicySend(t, instance, http.MethodGet, qosPoliciesPath+"?is_default=false", "", member)
	invalidStatus, invalid := networkPolicySend(t, instance, http.MethodGet,
		qosPoliciesPath+"?is_default=maybe", "", member)
	networksPath := networkPath + "/v2.0/networks"
	_, omitted := networkPolicySend(t, instance, http.MethodPost, networksPath, `{"network":{}}`, member)
	_, null := networkPolicySend(t, instance, http.MethodPost, networksPath,
		`{"network":{"qos_policy_id":null}}`, member)
	_, explicit := networkPolicySend(t, instance, http.MethodPost, networksPath,
		`{"network":{"qos_policy_id":"`+secondID+`"}}`, member)
	_, port := networkPolicySend(t, instance, http.MethodPost, networkPath+"/v2.0/ports",
		`{"port":{"network_id":"`+decodeNetworkQoS(t, omitted).ID+`"}}`, member)
	_, unset := networkPolicySend(t, instance, http.MethodPut, path, `{"policy":{"is_default":false}}`, member)
	_, later := networkPolicySend(t, instance, http.MethodPost, networksPath, `{"network":{}}`, member)

	assert.True(t, first.IsDefault)
	assert.Zero(t, first.Revision)
	assert.True(t, decodeQoSDefault(t, shown).IsDefault)
	assert.Equal(t, 1, decodeQoSDefault(t, shown).Revision)
	assert.Equal(t, http.StatusConflict, duplicateStatus)
	assert.JSONEq(t, conflict, string(duplicate))
	assert.Equal(t, http.StatusConflict, updateStatus)
	assert.JSONEq(t, conflict, string(update))
	require.Equal(t, http.StatusOK, againStatus, "%s", again)
	assert.Equal(t, 1, decodeQoSDefault(t, again).Revision)
	assert.ElementsMatch(t, []string{first.ID, secondID}, listedIDs(t, listed, "policies"))
	assert.Equal(t, http.StatusBadRequest, invalidStatus)
	assert.JSONEq(t, neutronError("InvalidInput",
		"Invalid input for operation: 'maybe' cannot be converted to boolean."), string(invalid))
	assert.Equal(t, first.ID, decodeNetworkQoS(t, omitted).PolicyID)
	assert.Equal(t, first.ID, decodeNetworkQoS(t, null).PolicyID)
	assert.Equal(t, secondID, decodeNetworkQoS(t, explicit).PolicyID)
	assert.Contains(t, string(port), `"qos_policy_id":null`)
	assert.False(t, decodeQoSDefault(t, unset).IsDefault)
	assert.Equal(t, 2, decodeQoSDefault(t, unset).Revision)
	assert.Empty(t, decodeNetworkQoS(t, later).PolicyID)
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/utils.py
func TestQoSDefaultMarkIsProjectScopedWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	policyID := createPolicyNetworkResource(t, instance, qosPoliciesPath,
		`{"policy":{"shared":true,"is_default":true}}`, admin)

	_, owner := networkPolicySend(t, instance, http.MethodGet, qosPoliciesPath+"/"+policyID, "", admin)
	_, other := networkPolicySend(t, instance, http.MethodGet, qosPoliciesPath+"/"+policyID, "", member)
	_, network := networkPolicySend(t, instance, http.MethodPost, networkPath+"/v2.0/networks",
		`{"network":{}}`, member)

	assert.True(t, decodeQoSDefault(t, owner).IsDefault)
	assert.False(t, decodeQoSDefault(t, other).IsDefault)
	assert.Empty(t, decodeNetworkQoS(t, network).PolicyID)
}

type qosDefaultView struct {
	ID        string `json:"id"`
	IsDefault bool   `json:"is_default"`
	Revision  int    `json:"revision_number"`
}

func decodeQoSDefault(t *testing.T, body []byte) qosDefaultView {
	t.Helper()
	var response struct {
		Policy qosDefaultView `json:"policy"`
	}
	require.NoError(t, json.Unmarshal(body, &response), "%s", body)
	return response.Policy
}

type networkQoSView struct {
	ID       string `json:"id"`
	PolicyID string `json:"qos_policy_id"`
}

func decodeNetworkQoS(t *testing.T, body []byte) networkQoSView {
	t.Helper()
	var response struct {
		Network networkQoSView `json:"network"`
	}
	require.NoError(t, json.Unmarshal(body, &response), "%s", body)
	return response.Network
}
