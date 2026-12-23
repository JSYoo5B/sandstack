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
			`{"bandwidth_limit_rule":{"max_kbps":1,"direction":"any"}}`, http.StatusBadRequest,
			neutronError("HTTPBadRequest", "Invalid input for direction. Reason: any is not in valid_values.")},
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
	assert.JSONEq(t, `{"rule_types":[{"type":"bandwidth_limit"},{"type":"dscp_marking"},`+
		`{"type":"minimum_bandwidth"}]}`, string(types))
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

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/core_extensions/qos.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/rbac_db.py
func TestQoSPolicyBindingWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	member := owner.Token()
	admin := issueAdminToken(t, instance, "").ID
	privateID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{"name":"private"}}`, admin)
	sharedID := createPolicyNetworkResource(t, instance, qosPoliciesPath,
		`{"policy":{"name":"shared","shared":true}}`, admin)
	networksPath := networkPath + "/v2.0/networks"
	networkID := createPolicyNetworkResource(t, instance, networksPath,
		`{"network":{"qos_policy_id":"`+sharedID+`"}}`, member)
	path := networksPath + "/" + networkID

	hiddenStatus, hidden := networkPolicySend(t, instance, http.MethodPost, networksPath,
		`{"network":{"qos_policy_id":"`+privateID+`"}}`, member)
	invalidStatus, invalid := networkPolicySend(t, instance, http.MethodPut, path,
		`{"network":{"qos_policy_id":"x"}}`, member)
	unshareStatus, unshare := networkPolicySend(t, instance, http.MethodPut, qosPoliciesPath+"/"+sharedID,
		`{"policy":{"shared":false}}`, admin)
	useStatus, use := networkPolicySend(t, instance, http.MethodDelete, qosPoliciesPath+"/"+sharedID, "", admin)
	replaceStatus, replaced := networkPolicySend(t, instance, http.MethodPut, path,
		`{"network":{"qos_policy_id":"`+privateID+`"}}`, admin)
	removeStatus, remove := networkPolicySend(t, instance, http.MethodPut, path,
		`{"network":{"qos_policy_id":null}}`, member)

	assert.Equal(t, http.StatusNotFound, hiddenStatus)
	assert.JSONEq(t, neutronError("QosPolicyNotFound", "QoS policy "+privateID+" could not be found."),
		string(hidden))
	assert.Equal(t, http.StatusBadRequest, invalidStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest",
		"Invalid input for qos_policy_id. Reason: 'x' is not a valid UUID."), string(invalid))
	assert.Equal(t, http.StatusConflict, unshareStatus)
	assert.JSONEq(t, neutronError("RbacPolicyInUse", "RBAC policy on object "+sharedID+
		" cannot be removed because other objects depend on it.\nDetails: project_id=*"), string(unshare))
	assert.Equal(t, http.StatusConflict, useStatus)
	assert.JSONEq(t, neutronError("QosPolicyInUse",
		"QoS Policy "+sharedID+" is used by network "+networkID+"."), string(use))
	require.Equal(t, http.StatusOK, replaceStatus, "%s", replaced)
	assert.Equal(t, http.StatusForbidden, removeStatus)
	assert.JSONEq(t, neutronError("PolicyRemoveAuthorizationError",
		"Failed to remove provided policy "+privateID+" because you are not authorized."), string(remove))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/qos/qos_policy_validator.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/qos_plugin.py#L714-L731
func TestQoSRuleConflictsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	policyID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{"shared":true}}`, admin)
	path := qosPoliciesPath + "/" + policyID
	createPolicyNetworkResource(t, instance, path+"/bandwidth_limit_rules",
		`{"bandwidth_limit_rule":{"max_kbps":100}}`, admin)

	highStatus, high := networkPolicySend(t, instance, http.MethodPost, path+"/minimum_bandwidth_rules",
		`{"minimum_bandwidth_rule":{"min_kbps":101}}`, admin)
	markStatus, mark := networkPolicySend(t, instance, http.MethodPost, path+"/dscp_marking_rules",
		`{"dscp_marking_rule":{"dscp_mark":3}}`, admin)
	directionStatus, direction := networkPolicySend(t, instance, http.MethodPost, path+"/minimum_bandwidth_rules",
		`{"minimum_bandwidth_rule":{"min_kbps":1,"direction":"any"}}`, admin)
	typeStatus, ruleType := networkPolicySend(t, instance, http.MethodGet,
		qosRuleTypesPath+"/dscp_marking", "", member)

	assert.Equal(t, http.StatusConflict, highStatus)
	assert.JSONEq(t, neutronError("QoSRuleParameterConflict", "Unable to add the rule with value 101 to the policy "+
		policyID+" as the existing rule of type bandwidth_limit has value 100."), string(high))
	assert.Equal(t, http.StatusBadRequest, markStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest",
		"Invalid input for dscp_mark. Reason: 3 is not in valid_values."), string(mark))
	assert.Equal(t, http.StatusBadRequest, directionStatus)
	assert.JSONEq(t, neutronError("HTTPBadRequest",
		"Invalid input for direction. Reason: any is not in valid_values."), string(direction))
	assert.Equal(t, http.StatusForbidden, typeStatus)
	assert.JSONEq(t, neutronError("NotAuthorized", "Not authorized."), string(ruleType))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/rbac_db_models.py#L110-L118
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/rbac_db.py
func TestQoSPolicyRBACSharingWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	member := owner.Token()
	admin := issueAdminToken(t, instance, "").ID
	policyID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{}}`, admin)
	path := qosPoliciesPath + "/" + policyID
	rbacPath := networkPath + "/v2.0/rbac-policies"

	hiddenStatus, _ := networkPolicySend(t, instance, http.MethodGet, path, "", member)
	rbacID := createPolicyNetworkResource(t, instance, rbacPath, `{"rbac_policy":{"object_type":"qos_policy",`+
		`"object_id":"`+policyID+`","action":"access_as_shared","target_tenant":"`+
		tokenProjectID(t, owner)+`"}}`, admin)
	visibleStatus, visible := networkPolicySend(t, instance, http.MethodGet, path+"?fields=shared", "", member)
	createPolicyNetworkResource(t, instance, networkPath+"/v2.0/networks",
		`{"network":{"qos_policy_id":"`+policyID+`"}}`, member)
	revokeStatus, revoke := networkPolicySend(t, instance, http.MethodDelete, rbacPath+"/"+rbacID, "", admin)

	assert.Equal(t, http.StatusNotFound, hiddenStatus)
	assert.Equal(t, http.StatusOK, visibleStatus)
	assert.JSONEq(t, `{"policy":{"shared":true}}`, string(visible))
	assert.Equal(t, http.StatusConflict, revokeStatus)
	assert.JSONEq(t, neutronError("RbacPolicyInUse", "RBAC policy on object "+policyID+
		" cannot be removed because other objects depend on it.\nDetails: project_id="+tokenProjectID(t, owner)),
		string(revoke))
}
