package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/qos/drivers/manager.py#L137-L155
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/trunk/drivers/ovn/trunk_driver.py#L89-L98
func TestQoSRulesReachABoundDirectSubportWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, admin)
	parent := createPolicyNetworkResource(t, instance, portsPath,
		`{"port":{"network_id":"`+network+`"}}`, admin)
	subport := createPolicyNetworkResource(t, instance, portsPath,
		`{"port":{"network_id":"`+network+`","binding:vnic_type":"direct"}}`, admin)
	policy := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{"name":"limited"}}`, admin)
	rules := qosPoliciesPath + "/" + policy
	status, body := networkPolicySend(t, instance, http.MethodPost, rules+"/bandwidth_limit_rules",
		`{"bandwidth_limit_rule":{"max_kbps":100}}`, admin)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	use := `{"port":{"qos_policy_id":"` + policy + `"}}`
	loose, _ := networkPolicySend(t, instance, http.MethodPut, portsPath+"/"+subport, use, admin)

	createPolicyNetworkResource(t, instance, "/network/v2.0/trunks", `{"trunk":{"port_id":"`+parent+
		`","sub_ports":[{"port_id":"`+subport+`","segmentation_type":"vlan","segmentation_id":7}]}}`, admin)
	bound, boundBody := networkPolicySend(t, instance, http.MethodPut, portsPath+"/"+subport, use, admin)
	rate, rateBody := networkPolicySend(t, instance, http.MethodPost, rules+"/packet_rate_limit_rules",
		`{"packet_rate_limit_rule":{"max_kpps":5}}`, admin)

	assert.Equal(t, http.StatusConflict, loose)
	assert.Equal(t, http.StatusOK, bound, "%s", boundBody)
	assert.Equal(t, http.StatusConflict, rate)
	assert.JSONEq(t, neutronError("QosRuleNotSupported",
		"Rule packet_rate_limit is not supported by port "+subport), string(rateBody))
}
