package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/agents"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/agentschedulers_db.py#L375-L467
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/rpc/agentnotifiers/dhcp_rpc_agent_api.py#L180-L220
func TestDHCPAgentSchedulerWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	_, listed := networkPolicySend(t, instance, http.MethodGet, agentsPath+"?sort_key=binary&sort_dir=asc", "", admin)
	ids := listedIDs(t, listed, "agents")
	require.Len(t, ids, 2)
	dhcp, l3 := ids[0], ids[1]
	bindings := agentsPath + "/" + dhcp + "/dhcp-networks"
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"name":"hosted"}}`, member)
	hosts := networksPath + "/" + network + "/dhcp-agents"
	binding := bindings + "/" + network
	body := fmt.Sprintf(`{"network_id":%q}`, network)
	const missing = "00000000-0000-0000-0000-000000000000"
	hosted := func() []string {
		status, data := networkPolicySend(t, instance, http.MethodGet, bindings, "", admin)
		require.Equal(t, http.StatusOK, status, "%s", data)
		return listedIDs(t, data, "networks")
	}
	refused := func(method, path, request, token string, status int, kind, message string) {
		actual, data := networkPolicySend(t, instance, method, path, request, token)

		assert.Equal(t, status, actual, "%s %s: %s", method, path, data)
		assert.JSONEq(t, neutronError(kind, message), string(data), "%s %s", method, path)
	}
	setEnabled := func(enabled bool) {
		status, data := networkPolicySend(t, instance, http.MethodPut, agentsPath+"/"+dhcp,
			fmt.Sprintf(`{"agent":{"admin_state_up":%t}}`, enabled), admin)
		require.Equal(t, http.StatusOK, status, "%s", data)
	}

	assert.NotContains(t, hosted(), network)
	createPolicyNetworkResource(t, instance, networkPath+"/v2.0/subnets", fmt.Sprintf(
		`{"subnet":{"network_id":%q,"ip_version":4,"cidr":"192.0.2.0/24"}}`, network), member)
	assert.Contains(t, hosted(), network)

	status, data := networkPolicySend(t, instance, http.MethodGet, hosts, "", admin)
	require.Equal(t, http.StatusOK, status, "%s", data)
	var hosting struct {
		Agents []map[string]any `json:"agents"`
	}
	require.NoError(t, json.Unmarshal(data, &hosting))
	require.Len(t, hosting.Agents, 1)
	assert.Equal(t, dhcp, hosting.Agents[0]["id"])
	assert.Equal(t, map[string]any{}, hosting.Agents[0]["resource_versions"])
	assert.Contains(t, hosting.Agents[0], "resources_synced")
	assert.Contains(t, hosting.Agents[0], "ha_chassis_priority")

	refused(http.MethodPost, bindings, body, admin, http.StatusConflict, "NetworkHostedByDHCPAgent",
		fmt.Sprintf("The network %s has been already hosted by the DHCP Agent %s.", network, dhcp))
	status, data = networkPolicySend(t, instance, http.MethodDelete, binding, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	refused(http.MethodDelete, binding, "", admin, http.StatusConflict, "NetworkNotHostedByDhcpAgent",
		fmt.Sprintf("The network %s is not hosted by the DHCP Agent %s.", network, dhcp))
	status, data = networkPolicySend(t, instance, http.MethodPost, bindings, body, admin)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	assert.JSONEq(t, `null`, string(data))

	setEnabled(false)
	assert.Contains(t, hosted(), network)
	refused(http.MethodPost, bindings, body, admin, http.StatusNotFound, "InvalidDHCPAgent",
		fmt.Sprintf("Agent %s is not a valid DHCP Agent or has been disabled.", dhcp))
	status, data = networkPolicySend(t, instance, http.MethodDelete, binding, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	createPolicyNetworkResource(t, instance, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q}}`, network), member)
	assert.NotContains(t, hosted(), network)
	setEnabled(true)
	assert.Contains(t, hosted(), network)

	refused(http.MethodPost, agentsPath+"/"+l3+"/dhcp-networks", body, admin, http.StatusNotFound,
		"InvalidDHCPAgent", fmt.Sprintf("Agent %s is not a valid DHCP Agent or has been disabled.", l3))
	refused(http.MethodPost, bindings, `{"network_id":"`+missing+`"}`, admin, http.StatusNotFound,
		"NetworkNotFound", "Network "+missing+" could not be found.")
	refused(http.MethodPost, agentsPath+"/"+missing+"/dhcp-networks", body, admin, http.StatusNotFound,
		"AgentNotFound", "Agent "+missing+" could not be found.")
	refused(http.MethodGet, agentsPath+"/"+missing+"/dhcp-networks", "", admin, http.StatusNotFound,
		"AgentNotFound", "Agent "+missing+" could not be found.")
	refused(http.MethodPost, bindings, `{`, member, http.StatusBadRequest,
		"MalformedRequestBody", "Malformed request body: Cannot understand JSON.")
	refused(http.MethodPost, bindings, `{}`, admin, http.StatusInternalServerError,
		"HTTPInternalServerError", "Request Failed: internal server error while processing your request.")
	for _, request := range []struct{ method, path, body, rule string }{
		{http.MethodGet, bindings, "", "get_dhcp-networks"},
		{http.MethodPost, bindings, body, "create_dhcp-network"},
		{http.MethodDelete, binding, "", "delete_dhcp-network"},
		{http.MethodGet, hosts, "", "get_dhcp-agents"},
	} {
		status, data := networkPolicySend(t, instance, request.method, request.path, request.body, member)

		assert.Equal(t, http.StatusForbidden, status, "%s: %s", request.rule, data)
		assert.Contains(t, string(data), request.rule)
	}
	status, data = networkPolicySend(t, instance, http.MethodGet, networksPath+"/"+missing+"/dhcp-agents", "", admin)
	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"agents":[]}`, string(data))
	status, _, data = request(t, instance, http.MethodGet, bindings, "",
		map[string]string{"X-Auth-Token": admin, "If-Match": "revision_number=1"})
	assert.Equal(t, http.StatusInternalServerError, status, "%s", data)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/agents/requests.go
func TestGophercloudSchedulesDHCPNetworks(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	client := adminNetworkClient(t, instance.URL, admin)
	ctx := t.Context()
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{"name":"scheduled"}}`, admin)
	pages, err := agents.List(client, agents.ListOpts{AgentType: "DHCP agent"}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := agents.ExtractAgents(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	agent := listed[0].ID
	hosted := func() []string {
		found, err := agents.ListDHCPNetworks(ctx, client, agent).Extract()
		require.NoError(t, err)
		ids := []string{}
		for _, item := range found {
			ids = append(ids, item.ID)
		}
		return ids
	}

	err = agents.ScheduleDHCPNetwork(ctx, client, agent,
		agents.ScheduleDHCPNetworkOpts{NetworkID: network}).ExtractErr()
	require.NoError(t, err)
	scheduled := hosted()
	err = agents.RemoveDHCPNetwork(ctx, client, agent, network).ExtractErr()
	require.NoError(t, err)

	assert.Contains(t, scheduled, network)
	assert.NotContains(t, hosted(), network)
}
