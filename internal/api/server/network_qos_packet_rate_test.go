package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/qos_plugin.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/qos/qos_policy_validator.py
func TestQoSPacketRateRulesWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	policyID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{"name":"pps"}}`, admin)
	minimum := qosPoliciesPath + "/" + policyID + "/minimum_packet_rate_rules"
	limit := qosPoliciesPath + "/" + policyID + "/packet_rate_limit_rules"
	send := func(method, path, body string) (int, []byte) {
		t.Helper()
		return networkPolicySend(t, instance, method, path, body, admin)
	}

	anyStatus, created := send(http.MethodPost, minimum, `{"minimum_packet_rate_rule":{"min_kpps":5,"direction":"any"}}`)
	mixedStatus, mixed := send(http.MethodPost, minimum, `{"minimum_packet_rate_rule":{"min_kpps":5}}`)
	limitStatus, limited := send(http.MethodPost, limit, `{"packet_rate_limit_rule":{"max_kpps":100}}`)
	anyLimitStatus, _ := send(http.MethodPost, limit, `{"packet_rate_limit_rule":{"max_kpps":1,"direction":"any"}}`)
	var rule struct {
		Rule struct {
			ID string `json:"id"`
		} `json:"minimum_packet_rate_rule"`
	}
	require.NoError(t, json.Unmarshal(created, &rule))
	aliasStatus, alias := send(http.MethodGet,
		"/network/v2.0/qos/alias-minimum-packet-rate-rules/"+rule.Rule.ID, "")
	noAliasStatus, _ := send(http.MethodGet, "/network/v2.0/qos/alias-packet-rate-limit-rules/"+rule.Rule.ID, "")
	_, types := send(http.MethodGet, "/network/v2.0/qos/rule-types", "")
	_, allTypes := send(http.MethodGet, "/network/v2.0/qos/rule-types?all_rules=true", "")

	require.Equal(t, http.StatusCreated, anyStatus, "%s", created)
	assert.Equal(t, http.StatusConflict, mixedStatus)
	assert.JSONEq(t, neutronError("QoSRuleParameterConflict", "Unable to add the rule with value egress to the policy "+
		policyID+" as the existing rule of type minimum_packet_rate has value any."), string(mixed))
	require.Equal(t, http.StatusCreated, limitStatus, "%s", limited)
	assert.Contains(t, string(limited), `"max_burst_kpps":0`)
	assert.Contains(t, string(limited), `"direction":"egress"`)
	assert.Equal(t, http.StatusBadRequest, anyLimitStatus)
	assert.Equal(t, http.StatusOK, aliasStatus)
	assert.Contains(t, string(alias), `"alias_minimum_packet_rate_rule"`)
	assert.Equal(t, http.StatusNotFound, noAliasStatus)
	assert.NotContains(t, string(types), "packet_rate")
	assert.Contains(t, string(allTypes), "minimum_packet_rate")
	assert.Contains(t, string(allTypes), "packet_rate_limit")

	networkID := createPolicyNetworkResource(t, instance, "/network/v2.0/networks",
		`{"network":{"name":"n"}}`, admin)
	portID := createPolicyNetworkResource(t, instance, "/network/v2.0/ports",
		`{"port":{"network_id":"`+networkID+`"}}`, admin)

	portStatus, port := send(http.MethodPut, "/network/v2.0/ports/"+portID,
		`{"port":{"qos_policy_id":"`+policyID+`"}}`)
	networkStatus, network := send(http.MethodPut, "/network/v2.0/networks/"+networkID,
		`{"network":{"qos_policy_id":"`+policyID+`"}}`)
	createStatus, refused := send(http.MethodPost, "/network/v2.0/networks",
		`{"network":{"qos_policy_id":"`+policyID+`"}}`)

	assert.Equal(t, http.StatusConflict, portStatus)
	assert.JSONEq(t, neutronError("QosRuleNotSupported",
		"Rule minimum_packet_rate is not supported by port "+portID), string(port))
	assert.Equal(t, http.StatusConflict, networkStatus)
	assert.JSONEq(t, neutronError("QosRuleNotSupportedByNetwork",
		"Rule minimum_packet_rate is not supported by network "+networkID), string(network))
	assert.Equal(t, http.StatusConflict, createStatus)
	assert.Contains(t, string(refused), "QosRuleNotSupportedByNetwork")
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/qos_plugin.py
func TestQoSPacketRateRuleOnBoundPortWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	policyID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{}}`, admin)
	networkID := createPolicyNetworkResource(t, instance, "/network/v2.0/networks", `{"network":{}}`, admin)
	portID := createPolicyNetworkResource(t, instance, "/network/v2.0/ports",
		`{"port":{"network_id":"`+networkID+`","qos_policy_id":"`+policyID+`"}}`, admin)

	status, body := networkPolicySend(t, instance, http.MethodPost,
		qosPoliciesPath+"/"+policyID+"/packet_rate_limit_rules", `{"packet_rate_limit_rule":{"max_kpps":1}}`, admin)

	assert.Equal(t, http.StatusConflict, status)
	assert.JSONEq(t, neutronError("QosRuleNotSupported",
		"Rule packet_rate_limit is not supported by port "+portID), string(body))
}
