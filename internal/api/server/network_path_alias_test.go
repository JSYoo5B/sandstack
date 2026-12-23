package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/root.py#L121-L148
func TestNetworkPathAliasesWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	policy := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{"name":"first"}}`, admin)
	createPolicyNetworkResource(t, instance, "/network/v2.0/policies", `{"policy":{"name":"second"}}`, admin)
	base := "/network/v2.0/"
	ruleStatus, rule := networkPolicySend(t, instance, http.MethodPost,
		base+"policies/"+policy+"/bandwidth-limit-rules", `{"bandwidth_limit_rule":{"max_kbps":100}}`, admin)
	require.Equal(t, http.StatusCreated, ruleStatus, "%s", rule)

	for _, path := range []string{
		"policies", "policies/" + policy, "rule-types", "qos/rule_types", "rule_types.json",
		"policies/" + policy + "/bandwidth_limit_rules",
		"policies/" + policy + "/tags", "qos/networks", "qos/security_groups", "security_groups",
		"security_group_rules", "address_scopes", "rbac_policies", "availability-zones", "floatingip-pools",
		"service-profiles", "service_providers",
	} {
		status, body := networkPolicySend(t, instance, http.MethodGet, base+path, "", admin)

		assert.Equal(t, http.StatusOK, status, "%s: %s", path, body)
	}
	for _, path := range []string{"qos", "qos/qos/policies", "qos/extensions", "qos/absent", "Networks"} {
		status, body := networkPolicySend(t, instance, http.MethodGet, base+path, "", admin)

		assert.Equal(t, http.StatusNotFound, status, "%s: %s", path, body)
	}
	_, page := networkPolicySend(t, instance, http.MethodGet, base+"policies?limit=1", "", admin)
	assert.Contains(t, string(page), `/network/v2.0/policies?limit=1\u0026marker=`)
	malformedStatus, malformed := networkPolicySend(t, instance, http.MethodPost, base+"policies", `{`, admin)
	assert.Equal(t, http.StatusBadRequest, malformedStatus)
	assert.Contains(t, string(malformed), "MalformedRequestBody")
}
