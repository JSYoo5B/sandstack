package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/portsbinding"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/qos/policies"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/qos/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/qos/drivers/manager.py#L137-L155
func TestQoSRulesNeedNormalPortsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	policyID := createPolicyNetworkResource(t, instance, qosPoliciesPath, `{"policy":{"name":"limited"}}`, admin)
	rules := qosPoliciesPath + "/" + policyID + "/bandwidth_limit_rules"
	networkID := createPolicyNetworkResource(t, instance, "/network/v2.0/networks",
		`{"network":{"name":"n"}}`, admin)
	directID := createPolicyNetworkResource(t, instance, "/network/v2.0/ports",
		`{"port":{"network_id":"`+networkID+`","binding:vnic_type":"direct"}}`, admin)
	directPath := "/network/v2.0/ports/" + directID
	emptyStatus, empty := networkPolicySend(t, instance, http.MethodPut, directPath,
		`{"port":{"qos_policy_id":"`+policyID+`"}}`, admin)

	ruleStatus, rule := networkPolicySend(t, instance, http.MethodPost, rules,
		`{"bandwidth_limit_rule":{"max_kbps":100}}`, admin)
	unbindStatus, unbound := networkPolicySend(t, instance, http.MethodPut, directPath,
		`{"port":{"qos_policy_id":null}}`, admin)
	addedStatus, added := networkPolicySend(t, instance, http.MethodPost, rules,
		`{"bandwidth_limit_rule":{"max_kbps":100}}`, admin)
	bindStatus, bind := networkPolicySend(t, instance, http.MethodPut, directPath,
		`{"port":{"qos_policy_id":"`+policyID+`"}}`, admin)
	networkStatus, network := networkPolicySend(t, instance, http.MethodPut, "/network/v2.0/networks/"+networkID,
		`{"network":{"qos_policy_id":"`+policyID+`"}}`, admin)
	createStatus, created := networkPolicySend(t, instance, http.MethodPost, "/network/v2.0/ports",
		`{"port":{"network_id":"`+networkID+`","binding:vnic_type":"direct","qos_policy_id":"`+policyID+`"}}`, admin)

	require.Equal(t, http.StatusOK, emptyStatus, "%s", empty)
	message := "Rule bandwidth_limit is not supported by port " + directID
	assert.Equal(t, http.StatusConflict, ruleStatus)
	assert.JSONEq(t, neutronError("QosRuleNotSupported", message), string(rule))
	require.Equal(t, http.StatusOK, unbindStatus, "%s", unbound)
	require.Equal(t, http.StatusCreated, addedStatus, "%s", added)
	assert.Equal(t, http.StatusConflict, bindStatus)
	assert.JSONEq(t, neutronError("QosRuleNotSupported", message), string(bind))
	assert.Equal(t, http.StatusConflict, networkStatus)
	assert.JSONEq(t, neutronError("QosRuleNotSupported", message), string(network))
	assert.Equal(t, http.StatusConflict, createStatus)
	var failure struct {
		NeutronError struct {
			Type string `json:"type"`
		}
	}
	require.NoError(t, json.Unmarshal(created, &failure))
	assert.Equal(t, "QosRuleNotSupported", failure.NeutronError.Type)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/ports/requests.go
func TestGophercloudRefusesQoSOnDirectPort(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	policy, err := policies.Create(ctx, client, policies.CreateOpts{Name: "bound"}).Extract()
	require.NoError(t, err)
	_, err = rules.CreateDSCPMarkingRule(ctx, client, policy.ID,
		rules.CreateDSCPMarkingRuleOpts{DSCPMark: 10}).ExtractDSCPMarkingRule()
	require.NoError(t, err)
	network, err := networks.Create(ctx, client, policies.NetworkCreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{Name: "n"}, QoSPolicyID: policy.ID,
	}).Extract()
	require.NoError(t, err)

	_, refused := ports.Create(ctx, client, portsbinding.CreateOptsExt{
		CreateOptsBuilder: ports.CreateOpts{NetworkID: network.ID}, VNICType: "direct",
	}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(refused, http.StatusConflict), "%v", refused)
}
