package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/port_numa_affinity_policy_socket.py
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/port_device_profile.py
func TestPortSchedulingAttributesAreCheckedAndDroppedWire(t *testing.T) {
	f := newPortBindingsFixture(t)
	create := func(attributes string) (int, string) {
		return f.send(t, http.MethodPost, portsPath,
			fmt.Sprintf(`{"port":{"network_id":%q,%s}}`, fixtureNetworkID, attributes), f.member)
	}

	status, created := create(`"numa_affinity_policy":"socket","device_profile":"gpu"`)
	require.Equal(t, http.StatusCreated, status, created)
	var body struct {
		Port map[string]any `json:"port"`
	}
	require.NoError(t, json.Unmarshal([]byte(created), &body))
	assert.NotContains(t, body.Port, "numa_affinity_policy")
	assert.NotContains(t, body.Port, "device_profile")
	port := portsPath + "/" + body.Port["id"].(string)
	status, updated := f.send(t, http.MethodPut, port, `{"port":{"numa_affinity_policy":null}}`, f.member)
	assert.Equal(t, http.StatusOK, status, updated)

	status, refused := create(`"numa_affinity_policy":"near"`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, neutronError("HTTPBadRequest",
		"Invalid input for numa_affinity_policy. Reason: near is not in valid_values."), refused)
	status, refused = create(`"device_profile":7`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, neutronError("HTTPBadRequest",
		"Invalid input for device_profile. Reason: '7' is not a valid string."), refused)
	status, refused = f.send(t, http.MethodPut, port, `{"port":{"device_profile":"gpu"}}`, f.member)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, neutronError("HTTPBadRequest", "Cannot update read-only attribute device_profile"), refused)
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/qos/qos_plugin.py#L125-L278
func TestPortReportsItsResourceRequestToAdministratorsWire(t *testing.T) {
	f := newPortBindingsFixture(t)
	policyID := createPolicyNetworkResource(t, f.instance, "/network/v2.0/qos/policies",
		`{"policy":{"name":"guaranteed","shared":true}}`, f.admin)
	var ruleIDs []string
	for _, rule := range []string{
		`"min_kbps":1000,"direction":"egress"`, `"min_kbps":500,"direction":"ingress"`,
	} {
		ruleIDs = append(ruleIDs, createPolicyNetworkResource(t, f.instance,
			"/network/v2.0/qos/policies/"+policyID+"/minimum_bandwidth_rules",
			`{"minimum_bandwidth_rule":{`+rule+`}}`, f.admin))
	}
	require.Len(t, ruleIDs, 2)
	plain := f.port(t, "")
	own := f.port(t, fmt.Sprintf(`,"qos_policy_id":%q`, policyID))
	networkID := createPolicyNetworkResource(t, f.instance, networksPath, fmt.Sprintf(
		`{"network":{"provider:network_type":"vlan","provider:physical_network":"public",`+
			`"provider:segmentation_id":7,"qos_policy_id":%q}}`,
		policyID), f.admin)
	inherited := portsPath + "/" + createPolicyNetworkResource(t, f.instance, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q}}`, networkID), f.admin)

	unlimited := f.attributes(t, plain)
	assert.Contains(t, unlimited, "resource_request")
	assert.Nil(t, unlimited["resource_request"])
	for port, trait := range map[string]string{
		own: "CUSTOM_NETWORK_TUNNEL_PROVIDER", inherited: "CUSTOM_PHYSNET_PUBLIC",
	} {
		request, ok := f.attributes(t, port)["resource_request"].(map[string]any)
		require.True(t, ok, trait)
		groups := request["request_groups"].([]any)
		require.Len(t, groups, 1)
		group := groups[0].(map[string]any)
		assert.Regexp(t, `^[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, group["id"])
		assert.Equal(t, []any{group["id"]}, request["same_subtree"])
		assert.Equal(t, []any{trait, "CUSTOM_VNIC_TYPE_NORMAL"}, group["required"])
		assert.Equal(t, map[string]any{
			"NET_BW_EGR_KILOBIT_PER_SEC": float64(1000), "NET_BW_IGR_KILOBIT_PER_SEC": float64(500),
		}, group["resources"])
	}
	status, listed := f.send(t, http.MethodGet, portsPath+"?fields=resource_request", "", f.admin)
	require.Equal(t, http.StatusOK, status, listed)
	assert.Contains(t, listed, `"NET_BW_EGR_KILOBIT_PER_SEC":1000`)
	for _, token := range []string{f.member, f.service} {
		status, hidden := f.send(t, http.MethodGet, own, "", token)
		require.Equal(t, http.StatusOK, status, hidden)
		assert.NotContains(t, hidden, "resource_request")
	}
}
