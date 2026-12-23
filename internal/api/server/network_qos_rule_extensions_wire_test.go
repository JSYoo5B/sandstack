package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/drivers/ovn/driver.py
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos_rules_alias.py
func TestQoSRuleExtensionsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	policyID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{"shared":true}}`, admin)
	rulesPath := qosPoliciesPath + "/" + policyID + "/bandwidth_limit_rules"
	createPolicyNetworkResource(t, instance, rulesPath, `{"bandwidth_limit_rule":{"max_kbps":100}}`, admin)
	ingressID := createPolicyNetworkResource(t, instance, rulesPath,
		`{"bandwidth_limit_rule":{"max_kbps":50,"direction":"ingress"}}`, admin)
	aliasPath := networkPath + "/v2.0/qos/alias-bandwidth-limit-rules/"

	updateStatus, updated := networkPolicySend(t, instance, http.MethodPut, aliasPath+ingressID,
		`{"alias_bandwidth_limit_rule":{"max_burst_kbps":5}}`, admin)
	deniedStatus, denied := networkPolicySend(t, instance, http.MethodGet, aliasPath+ingressID, "", member)
	deleteStatus, _ := networkPolicySend(t, instance, http.MethodDelete, aliasPath+ingressID, "", admin)
	goneStatus, gone := networkPolicySend(t, instance, http.MethodGet, aliasPath+ingressID, "", admin)
	_, all := networkPolicySend(t, instance, http.MethodGet, qosRuleTypesPath+"?all_rules=false", "", admin)
	_, details := networkPolicySend(t, instance, http.MethodGet, qosRuleTypesPath+"/minimum_bandwidth", "", admin)

	assert.Equal(t, http.StatusOK, updateStatus)
	assert.JSONEq(t, `{"alias_bandwidth_limit_rule":{"id":"`+ingressID+
		`","max_kbps":50,"max_burst_kbps":5,"direction":"ingress"}}`, string(updated))
	assert.Equal(t, http.StatusInternalServerError, deniedStatus)
	assert.Contains(t, string(denied), "PolicyCheckError")
	assert.Equal(t, http.StatusNoContent, deleteStatus)
	assert.Equal(t, http.StatusNotFound, goneStatus)
	assert.JSONEq(t, neutronError("QosRuleNotFound",
		"QoS rule "+ingressID+" for policy  could not be found."), string(gone))
	assert.JSONEq(t, `{"rule_types":[{"type":"bandwidth_limit"},{"type":"dscp_marking"},`+
		`{"type":"minimum_bandwidth"},{"type":"minimum_packet_rate"},{"type":"packet_rate_limit"}]}`, string(all))
	assert.JSONEq(t, `{"rule_type":{"type":"minimum_bandwidth","drivers":[{"name":"OVNQosDriver",`+
		`"supported_parameters":[{"parameter_name":"min_kbps","parameter_type":"range",`+
		`"parameter_values":{"start":0,"end":2147483647}},{"parameter_name":"direction",`+
		`"parameter_type":"choices","parameter_values":["ingress","egress"]}]}]}}`, string(details))
}
