package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/agents"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_agentschedulers_db.py#L171-L312
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L2367-L2440
func TestL3AgentSchedulerWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	_, listed := networkPolicySend(t, instance, http.MethodGet, agentsPath+"?sort_key=binary&sort_dir=asc", "", admin)
	ids := listedIDs(t, listed, "agents")
	require.Len(t, ids, 2)
	dhcp, l3 := ids[0], ids[1]
	bindings := agentsPath + "/" + l3 + "/l3-routers"
	routersPath := networkPath + "/v2.0/routers"
	router := createPolicyNetworkResource(t, instance, routersPath, `{"router":{"name":"hosted"}}`, member)
	hosts := routersPath + "/" + router + "/l3-agents"
	binding := bindings + "/" + router
	body := fmt.Sprintf(`{"router_id":%q}`, router)
	const missing = "00000000-0000-0000-0000-000000000000"
	hosted := func() []string {
		status, data := networkPolicySend(t, instance, http.MethodGet, bindings, "", admin)
		require.Equal(t, http.StatusOK, status, "%s", data)
		return listedIDs(t, data, "routers")
	}
	send := func(method, path, request string, status int) []byte {
		actual, data := networkPolicySend(t, instance, method, path, request, admin)
		require.Equal(t, status, actual, "%s %s: %s", method, path, data)
		return data
	}
	refused := func(method, path, request string, status int, kind, message string) {
		data := send(method, path, request, status)

		assert.JSONEq(t, neutronError(kind, message), string(data), "%s %s", method, path)
	}
	setEnabled := func(enabled bool) {
		send(http.MethodPut, agentsPath+"/"+l3,
			fmt.Sprintf(`{"agent":{"admin_state_up":%t}}`, enabled), http.StatusOK)
	}

	assert.NotContains(t, hosted(), router)
	send(http.MethodPut, routersPath+"/"+router, `{"router":{"name":"renamed"}}`, http.StatusOK)
	assert.Contains(t, hosted(), router)

	var hosting struct {
		Agents []map[string]any `json:"agents"`
	}
	require.NoError(t, json.Unmarshal(send(http.MethodGet, hosts, "", http.StatusOK), &hosting))
	require.Len(t, hosting.Agents, 1)
	assert.Equal(t, l3, hosting.Agents[0]["id"])
	assert.Contains(t, hosting.Agents[0], "ha_state")

	assert.JSONEq(t, `null`, string(send(http.MethodPost, bindings, body, http.StatusCreated)))
	send(http.MethodDelete, binding, "", http.StatusNoContent)
	send(http.MethodDelete, binding, "", http.StatusNoContent)
	assert.NotContains(t, hosted(), router)
	send(http.MethodPost, bindings, body, http.StatusCreated)
	assert.Contains(t, hosted(), router)

	setEnabled(false)
	invalid := fmt.Sprintf("Agent %s is not a L3 Agent or has been disabled", l3)
	refused(http.MethodPost, bindings, body, http.StatusNotFound, "InvalidL3Agent", invalid)
	send(http.MethodDelete, binding, "", http.StatusNoContent)
	send(http.MethodPut, routersPath+"/"+router, `{"router":{"name":"waiting"}}`, http.StatusOK)
	assert.NotContains(t, hosted(), router)
	setEnabled(true)
	assert.Contains(t, hosted(), router)

	refused(http.MethodPost, agentsPath+"/"+dhcp+"/l3-routers", body, http.StatusNotFound,
		"InvalidL3Agent", fmt.Sprintf("Agent %s is not a L3 Agent or has been disabled", dhcp))
	refused(http.MethodPost, bindings, `{"router_id":"`+missing+`"}`, http.StatusNotFound,
		"RouterNotFound", "Router "+missing+" could not be found")
	refused(http.MethodDelete, bindings+"/"+missing, "", http.StatusNotFound,
		"RouterNotFound", "Router "+missing+" could not be found")
	refused(http.MethodGet, agentsPath+"/"+missing+"/l3-routers", "", http.StatusNotFound,
		"InvalidL3Agent", "Agent "+missing+" is not a L3 Agent or has been disabled")
	assert.JSONEq(t, `{"agents":[]}`,
		string(send(http.MethodGet, routersPath+"/"+missing+"/l3-agents", "", http.StatusOK)))
	for _, request := range []struct{ method, path, body, rule string }{
		{http.MethodGet, bindings, "", "get_l3-routers"},
		{http.MethodPost, bindings, body, "create_l3-router"},
		{http.MethodDelete, binding, "", "delete_l3-router"},
		{http.MethodGet, hosts, "", "get_l3-agents"},
	} {
		status, data := networkPolicySend(t, instance, request.method, request.path, request.body, member)

		assert.Equal(t, http.StatusForbidden, status, "%s: %s", request.rule, data)
		assert.Contains(t, string(data), request.rule)
	}

	send(http.MethodDelete, routersPath+"/"+router, "", http.StatusNoContent)
	assert.NotContains(t, hosted(), router)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/agents/requests.go
func TestGophercloudSchedulesL3Routers(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	client := adminNetworkClient(t, instance.URL, admin)
	ctx := t.Context()
	router := createPolicyNetworkResource(t, instance, networkPath+"/v2.0/routers",
		`{"router":{"name":"scheduled"}}`, admin)
	pages, err := agents.List(client, agents.ListOpts{AgentType: "L3 agent"}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := agents.ExtractAgents(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	agent := listed[0].ID
	hosted := func() []string {
		found, err := agents.ListL3Routers(ctx, client, agent).Extract()
		require.NoError(t, err)
		ids := []string{}
		for _, item := range found {
			ids = append(ids, item.ID)
		}
		return ids
	}

	err = agents.ScheduleL3Router(ctx, client, agent, agents.ScheduleL3RouterOpts{RouterID: router}).ExtractErr()
	require.NoError(t, err)
	scheduled := hosted()
	hostPages, err := routers.ListL3Agents(client, router).AllPages(ctx)
	require.NoError(t, err)
	hosts, err := routers.ExtractL3Agents(hostPages)
	require.NoError(t, err)
	err = agents.RemoveL3Router(ctx, client, agent, router).ExtractErr()
	require.NoError(t, err)

	assert.Contains(t, scheduled, router)
	require.Len(t, hosts, 1)
	assert.Equal(t, agent, hosts[0].ID)
	assert.NotContains(t, hosted(), router)
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/l3agentscheduler.py#L76-L88
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/l3_agentschedulers_db.py#L161-L169
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/resource.py#L69-L99
func TestL3AgentRouterUpdateIsNotImplementedWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	const missing = "00000000-0000-0000-0000-000000000000"
	path := agentsPath + "/" + missing + "/l3-routers/" + missing
	unsupported := `{"NotImplementedError":{"type":"NotImplementedError",` +
		`"message":"Updating a router in an L3 agent is not supported for this backend","detail":""}}`
	malformed := neutronError("MalformedRequestBody", "Malformed request body: Cannot understand JSON.")
	internal := neutronError("HTTPInternalServerError",
		"Request Failed: internal server error while processing your request.")

	for name, request := range map[string]struct {
		body, token string
		status      int
		expected    string
	}{
		"with a priority":            {`{"ha_chassis_priority":3}`, admin, http.StatusNotImplemented, unsupported},
		"without a priority":         {`{}`, admin, http.StatusNotImplemented, unsupported},
		"with a list":                {`[]`, admin, http.StatusInternalServerError, internal},
		"malformed":                  {`{`, admin, http.StatusBadRequest, malformed},
		"malformed from a member":    {`{`, member, http.StatusBadRequest, malformed},
		"without a body":             {``, admin, http.StatusInternalServerError, internal},
		"without a body as a member": {``, member, http.StatusInternalServerError, internal},
	} {
		t.Run(name, func(t *testing.T) {
			status, data := networkPolicySend(t, instance, http.MethodPut, path, request.body, request.token)

			assert.Equal(t, request.status, status)
			assert.JSONEq(t, request.expected, string(data))
		})
	}

	status, data := networkPolicySend(t, instance, http.MethodPut, path, `[]`, member)

	assert.Equal(t, http.StatusForbidden, status)
	assert.Contains(t, string(data), "update_l3-router")
}
