package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	qosPoliciesPath  = networkPath + "/v2.0/qos/policies"
	qosRuleTypesPath = networkPath + "/v2.0/qos/rule-types"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/qos.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/qos_plugin.py
func TestQoSPolicyRequestErrorsWire(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID
	policyID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{"name":"p"}}`, token)
	path := qosPoliciesPath + "/" + policyID
	rulesPath := path + "/bandwidth_limit_rules"
	ruleID := createPolicyNetworkResource(t, instance, rulesPath,
		`{"bandwidth_limit_rule":{"max_kbps":"100"}}`, token)
	missing := "00000000-0000-0000-0000-000000000000"
	noPolicy := neutronError("QosPolicyNotFound", "QoS policy "+missing+" could not be found.")
	noRule := neutronError("QosRuleNotFound",
		"QoS rule "+missing+" for policy "+policyID+" could not be found.")

	for _, test := range []struct {
		name, method, path, body string
		status                   int
		want                     string
	}{
		{"missing policy", http.MethodGet, qosPoliciesPath + "/" + missing, "", http.StatusNotFound, noPolicy},
		{"rules of a missing policy", http.MethodGet, qosPoliciesPath + "/" + missing + "/bandwidth_limit_rules",
			"", http.StatusNotFound, noPolicy},
		{"rule on a missing policy", http.MethodPost, qosPoliciesPath + "/" + missing + "/bandwidth_limit_rules",
			`{"bandwidth_limit_rule":{"max_kbps":1}}`, http.StatusNotFound, noPolicy},
		{"missing rule", http.MethodGet, rulesPath + "/" + missing, "", http.StatusNotFound, noRule},
		{"second rule", http.MethodPost, rulesPath, `{"bandwidth_limit_rule":{"max_kbps":2}}`,
			http.StatusConflict, neutronError("QoSRulesConflict", "Rule bandwidth_limit conflicts with rule "+
				ruleID+" which already exists in QoS Policy "+policyID+".")},
		{"no rate", http.MethodPost, rulesPath, `{"bandwidth_limit_rule":{}}`, http.StatusBadRequest,
			neutronError("HTTPBadRequest", "Failed to parse request. Required attribute 'max_kbps' not specified")},
		{"negative rate", http.MethodPut, rulesPath + "/" + ruleID, `{"bandwidth_limit_rule":{"max_kbps":-1}}`,
			http.StatusBadRequest, neutronError("HTTPBadRequest",
				"Invalid input for max_kbps. Reason: '-1' is too small - must be at least '0'.")},
		{"large burst", http.MethodPut, rulesPath + "/" + ruleID,
			`{"bandwidth_limit_rule":{"max_burst_kbps":2147483648}}`, http.StatusBadRequest,
			neutronError("HTTPBadRequest", "Invalid input for max_burst_kbps. Reason: '2147483648' is too large"+
				" - must be no larger than '2147483647'.")},
		{"direction", http.MethodPost, rulesPath,
			`{"bandwidth_limit_rule":{"max_kbps":1,"direction":"ingress"}}`, http.StatusBadRequest,
			neutronError("HTTPBadRequest", "Unrecognized attribute(s) 'direction'")},
		{"rules on create", http.MethodPost, qosPoliciesPath, `{"policy":{"rules":[]}}`, http.StatusBadRequest,
			neutronError("HTTPBadRequest", "Attribute 'rules' not allowed in POST")},
		{"read only", http.MethodPut, path, `{"policy":{"tenant_id":"x"}}`, http.StatusBadRequest,
			neutronError("HTTPBadRequest", "Cannot update read-only attribute tenant_id")},
		{"unknown filter", http.MethodGet, qosPoliciesPath + "?color=red", "", http.StatusBadRequest,
			neutronError("HTTPBadRequest", "['color'] is invalid attribute for filtering")},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, test.method, test.path, test.body, token)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.want, string(body))
		})
	}

	_, fields := networkPolicySend(t, instance, http.MethodGet, path+"?fields=name&fields=shared", "", token)
	_, ruleList := networkPolicySend(t, instance, http.MethodGet, rulesPath+"?fields=max_kbps", "", token)
	_, types := networkPolicySend(t, instance, http.MethodGet, qosRuleTypesPath, "", token)

	assert.JSONEq(t, `{"policy":{"name":"p","shared":false}}`, string(fields))
	assert.JSONEq(t, `{"bandwidth_limit_rules":[{"max_kbps":100}]}`, string(ruleList))
	assert.JSONEq(t, `{"rule_types":[{"type":"bandwidth_limit"}]}`, string(types))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/qos.py
func TestQoSPolicyAccessWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	project := tokenProjectID(t, owner)
	member := imagePolicyToken(t, instance, project, "member")
	other := imagePolicyToken(t, instance, createGrantProject(t, instance, admin, "qos-other", "default"), "manager")
	privateID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{"name":"private"}}`, admin)
	sharedID := createPolicyNetworkResource(t, instance, qosPoliciesPath,
		`{"policy":{"name":"shared","shared":true}}`, admin)
	createPolicyNetworkResource(t, instance, qosPoliciesPath+"/"+sharedID+"/bandwidth_limit_rules",
		`{"bandwidth_limit_rule":{"max_kbps":1}}`, admin)
	shared := qosPoliciesPath + "/" + sharedID
	private := qosPoliciesPath + "/" + privateID

	createStatus, create := networkPolicySend(t, instance, http.MethodPost, qosPoliciesPath, `{"policy":{}}`, member)
	hiddenStatus, _ := networkPolicySend(t, instance, http.MethodGet, private, "", other)
	visibleStatus, _ := networkPolicySend(t, instance, http.MethodGet, shared, "", other)
	_, listed := networkPolicySend(t, instance, http.MethodGet, qosPoliciesPath, "", other)
	updateStatus, update := networkPolicySend(t, instance, http.MethodPut, shared, `{"policy":{"name":"x"}}`, other)
	_, rules := networkPolicySend(t, instance, http.MethodGet, shared+"/bandwidth_limit_rules", "", other)
	ruleStatus, rule := networkPolicySend(t, instance, http.MethodPost, private+"/bandwidth_limit_rules",
		`{"bandwidth_limit_rule":{"max_kbps":1}}`, other)

	require.Equal(t, http.StatusForbidden, createStatus, "%s", create)
	assert.JSONEq(t, neutronPolicyRefusal("rule:create_policy"), string(create))
	assert.Equal(t, http.StatusNotFound, hiddenStatus)
	assert.Equal(t, http.StatusOK, visibleStatus)
	assert.Equal(t, []string{sharedID}, listedIDs(t, listed, "policies"))
	assert.Equal(t, http.StatusForbidden, updateStatus)
	assert.JSONEq(t, neutronPolicyRefusal("rule:update_policy"), string(update))
	assert.JSONEq(t, `{"bandwidth_limit_rules":[]}`, string(rules))
	assert.Equal(t, http.StatusForbidden, ruleStatus)
	assert.JSONEq(t, neutronPolicyRefusal("rule:create_policy_bandwidth_limit_rule"), string(rule))
}
