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

const (
	schedulerRoutersPath = networkPath + "/v2.0/routers"
	unknownSchedulerID   = "00000000-0000-0000-0000-000000000000"
)

type l3SchedulerFixture struct {
	portBindingsFixture
	external string
	dhcp     string
	gateway  string
}

func newL3SchedulerFixture(t *testing.T) l3SchedulerFixture {
	t.Helper()
	f := l3SchedulerFixture{portBindingsFixture: newPortBindingsFixture(t)}
	_, listed := f.send(t, http.MethodGet, agentsPath+"?sort_key=binary&sort_dir=asc", "", f.admin)
	ids := listedIDs(t, []byte(listed), "agents")
	require.Len(t, ids, 2)
	f.dhcp, f.gateway = ids[0], ids[1]
	_, listed = f.send(t, http.MethodGet, networksPath+"?router:external=true", "", f.admin)
	external := listedIDs(t, []byte(listed), "networks")
	require.Len(t, external, 1)
	f.external = external[0]
	return f
}

func (f l3SchedulerFixture) router(t *testing.T, withGateway bool) string {
	t.Helper()
	body := `{"router":{}}`
	if withGateway {
		body = fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q}}}`, f.external)
	}
	return createPolicyNetworkResource(t, f.instance, schedulerRoutersPath, body, f.member)
}

func (f l3SchedulerFixture) binding(agent, router string) string {
	return agentsPath + "/" + agent + "/l3-routers/" + router
}

func (f l3SchedulerFixture) priorities(t *testing.T, router string) map[string]any {
	t.Helper()
	status, data := f.send(t, http.MethodGet, schedulerRoutersPath+"/"+router+"/l3-agents", "", f.admin)
	require.Equal(t, http.StatusOK, status, data)
	var hosting struct {
		Agents []map[string]any `json:"agents"`
	}
	require.NoError(t, json.Unmarshal([]byte(data), &hosting))
	found := map[string]any{}
	for _, agent := range hosting.Agents {
		found[agent["id"].(string)] = agent["ha_chassis_priority"]
		assert.NotContains(t, agent, "ha_state")
	}
	return found
}

func (f l3SchedulerFixture) hosted(t *testing.T) []string {
	t.Helper()
	status, data := f.send(t, http.MethodGet, agentsPath+"/"+f.gateway+"/l3-routers", "", f.admin)
	require.Equal(t, http.StatusOK, status, data)
	return listedIDs(t, []byte(data), "routers")
}

func (f l3SchedulerFixture) change(t *testing.T, method, path, body string, status int) {
	t.Helper()
	actual, data := f.send(t, method, path, body, f.admin)
	require.Equal(t, status, actual, "%s %s: %s", method, path, data)
	if status != http.StatusNoContent && path[:len(agentsPath)] == agentsPath {
		assert.JSONEq(t, `null`, data)
	}
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/ovn_client.py#L1692-L1803
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/ovsdb/commands.py#L1315-L1323
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/tests/functional/services/ovn_l3/test_plugin.py#L1472-L1498
func TestRouterGatewayIsHostedOnGatewayAgentWire(t *testing.T) {
	f := newL3SchedulerFixture(t)
	router := f.router(t, false)
	path := schedulerRoutersPath + "/" + router
	setGateway := func(gateway string) {
		status, data := f.send(t, http.MethodPut, path, `{"router":{"external_gateway_info":`+gateway+`}}`, f.member)
		require.Equal(t, http.StatusOK, status, data)
	}
	external := fmt.Sprintf(`{"network_id":%q}`, f.external)
	highest := map[string]any{f.gateway: float64(32767)}

	status, data := f.send(t, http.MethodPut, path, `{"router":{"name":"plain"}}`, f.member)
	require.Equal(t, http.StatusOK, status, data)
	assert.Empty(t, f.priorities(t, router))
	setGateway(external)
	assert.Equal(t, highest, f.priorities(t, router))
	assert.Contains(t, f.hosted(t), router)

	f.change(t, http.MethodDelete, f.binding(f.gateway, router), "", http.StatusNoContent)
	status, data = f.send(t, http.MethodPut, path, `{"router":{"name":"renamed"}}`, f.member)
	require.Equal(t, http.StatusOK, status, data)
	assert.Empty(t, f.priorities(t, router))
	assert.NotContains(t, f.hosted(t), router)
	status, data = f.send(t, http.MethodPut, path, `{"router":{"availability_zone_hints":["nova"]}}`, f.member)
	require.Equal(t, http.StatusOK, status, data)
	assert.Equal(t, highest, f.priorities(t, router))

	f.change(t, http.MethodPut, f.binding(f.gateway, router), `{"ha_chassis_priority":5}`, http.StatusOK)
	setGateway("{}")
	assert.Equal(t, map[string]any{f.gateway: float64(5)}, f.priorities(t, router))
	assert.NotContains(t, f.hosted(t), router)
	setGateway(external)
	assert.Equal(t, highest, f.priorities(t, router))
	assert.Contains(t, f.hosted(t), router)

	status, data = f.send(t, http.MethodDelete, path, "", f.member)
	require.Equal(t, http.StatusNoContent, status, data)
	assert.Empty(t, f.priorities(t, router))
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/ovn_l3/plugin.py#L593-L694
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/tests/unit/services/ovn_l3/test_plugin.py#L2888-L3117
func TestL3AgentChassisPriorityWire(t *testing.T) {
	f := newL3SchedulerFixture(t)
	router := f.router(t, true)
	binding := f.binding(f.gateway, router)
	bindings := agentsPath + "/" + f.gateway + "/l3-routers"
	add := func(priority string) string { return fmt.Sprintf(`{"router_id":%q%s}`, router, priority) }

	f.change(t, http.MethodPut, binding, `{"ha_chassis_priority":0}`, http.StatusOK)
	assert.Equal(t, map[string]any{f.gateway: float64(0)}, f.priorities(t, router))
	f.change(t, http.MethodPut, binding, `{"ha_chassis_priority":null}`, http.StatusOK)
	assert.Equal(t, map[string]any{f.gateway: float64(0)}, f.priorities(t, router))
	f.change(t, http.MethodPut, f.binding(unknownSchedulerID, unknownSchedulerID), `{}`, http.StatusOK)

	f.change(t, http.MethodDelete, binding, "", http.StatusNoContent)
	f.change(t, http.MethodPost, bindings, add(`,"ha_chassis_priority":100`), http.StatusCreated)
	assert.Equal(t, map[string]any{f.gateway: float64(100)}, f.priorities(t, router))
	f.change(t, http.MethodDelete, binding, "", http.StatusNoContent)
	status, data := f.send(t, http.MethodPut, agentsPath+"/"+f.gateway, `{"agent":{"admin_state_up":false}}`, f.admin)
	require.Equal(t, http.StatusOK, status, data)
	f.change(t, http.MethodPost, bindings, add(""), http.StatusCreated)
	assert.Equal(t, map[string]any{f.gateway: float64(32767)}, f.priorities(t, router))

	status, data = f.send(t, http.MethodDelete, agentsPath+"/"+f.gateway, "", f.admin)
	require.Equal(t, http.StatusNoContent, status, data)
	assert.Empty(t, f.priorities(t, router))
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/ovn_l3/plugin.py#L540-L694
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/l3agentscheduler.py#L163-L215
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/resource.py#L69-L99
func TestL3AgentSchedulerRefusalsWire(t *testing.T) {
	f := newL3SchedulerFixture(t)
	router, plain := f.router(t, true), f.router(t, false)
	binding := f.binding(f.gateway, router)
	bindings := agentsPath + "/" + f.gateway + "/l3-routers"
	body := func(id string) string { return fmt.Sprintf(`{"router_id":%q}`, id) }
	noAgent := func(id string) string {
		return neutronError("InvalidL3Agent", "Agent "+id+" is not a L3 Agent or has been disabled")
	}
	notHosted := func(router, agent string) string {
		return neutronError("RouterNotHostedByL3Agent",
			"The router "+router+" is not hosted by the L3 Agent "+agent+".")
	}
	outOfRange := neutronError("InvalidHAChassisPriority", "HA Chassis priority must be between 0 and 32767")
	internal := neutronError("HTTPInternalServerError", internalErrorMessage)
	malformed := neutronError("MalformedRequestBody", "Malformed request body: Cannot understand JSON.")
	priority := `{"ha_chassis_priority":7}`

	for name, test := range map[string]struct {
		method, path, body, token string
		status                    int
		want                      string
	}{
		"add hosted": {http.MethodPost, bindings, body(router), f.admin, 409, neutronError("RouterHostedByL3Agent",
			"The router "+router+" has been already hosted by the L3 Agent "+f.gateway+".")},
		"add unknown router": {http.MethodPost, bindings, body(unknownSchedulerID), f.admin, 404,
			neutronError("RouterNotFound", "Router "+unknownSchedulerID+" could not be found")},
		"add to unknown agent": {http.MethodPost, agentsPath + "/" + unknownSchedulerID + "/l3-routers", body(router),
			f.admin, 404, noAgent(unknownSchedulerID)},
		"add to DHCP agent": {http.MethodPost, agentsPath + "/" + f.dhcp + "/l3-routers", body(router),
			f.admin, 404, noAgent(f.dhcp)},
		"add taken priority": {http.MethodPost, agentsPath + "/" + f.dhcp + "/l3-routers",
			fmt.Sprintf(`{"router_id":%q,"ha_chassis_priority":32767}`, router), f.admin, 409,
			neutronError("HAChassisPriorityAlreadyAssigned", "HA Chassis priority 32767 is already assigned")},
		"add router without a gateway": {http.MethodPost, bindings, body(plain), f.admin, 500, internal},
		"add without router":           {http.MethodPost, bindings, `{}`, f.admin, 500, internal},
		"add low priority": {http.MethodPost, bindings,
			`{"router_id":"` + unknownSchedulerID + `","ha_chassis_priority":-1}`, f.admin, 400, outOfRange},

		"high priority":     {http.MethodPut, binding, `{"ha_chassis_priority":32768}`, f.admin, 400, outOfRange},
		"range before host": {http.MethodPut, f.binding(unknownSchedulerID, router), `{"ha_chassis_priority":-1}`, f.admin, 400, outOfRange},
		"current priority": {http.MethodPut, binding, `{"ha_chassis_priority":32767}`, f.admin, 409,
			neutronError("HAChassisPriorityAlreadyAssigned", "HA Chassis priority 32767 is already assigned")},
		"text priority":           {http.MethodPut, binding, `{"ha_chassis_priority":"7"}`, f.admin, 500, internal},
		"update on unknown agent": {http.MethodPut, f.binding(unknownSchedulerID, router), priority, f.admin, 404, noAgent(unknownSchedulerID)},
		"update unhosted":         {http.MethodPut, f.binding(f.gateway, plain), priority, f.admin, 409, notHosted(plain, f.gateway)},
		"update unknown router": {http.MethodPut, f.binding(f.gateway, unknownSchedulerID), priority, f.admin, 409,
			notHosted(unknownSchedulerID, f.gateway)},
		"update with a list":      {http.MethodPut, binding, `[]`, f.admin, 500, internal},
		"update malformed":        {http.MethodPut, binding, `{`, f.member, 400, malformed},
		"update without a body":   {http.MethodPut, binding, ``, f.member, 500, internal},
		"remove unhosted":         {http.MethodDelete, f.binding(f.gateway, plain), "", f.admin, 409, notHosted(plain, f.gateway)},
		"remove from DHCP agent":  {http.MethodDelete, f.binding(f.dhcp, router), "", f.admin, 409, notHosted(router, f.dhcp)},
		"remove on unknown agent": {http.MethodDelete, f.binding(unknownSchedulerID, router), "", f.admin, 404, noAgent(unknownSchedulerID)},
		"list on unknown agent": {http.MethodGet, agentsPath + "/" + unknownSchedulerID + "/l3-routers", "", f.admin,
			404, noAgent(unknownSchedulerID)},
		"list on DHCP agent": {http.MethodGet, agentsPath + "/" + f.dhcp + "/l3-routers", "", f.admin, 200, `{"routers":[]}`},
		"hosts of unknown router": {http.MethodGet, schedulerRoutersPath + "/" + unknownSchedulerID + "/l3-agents", "",
			f.admin, 200, `{"agents":[]}`},
	} {
		t.Run(name, func(t *testing.T) {
			status, data := f.send(t, test.method, test.path, test.body, test.token)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.want, data)
		})
	}
	assert.Equal(t, map[string]any{f.gateway: float64(32767)}, f.priorities(t, router))

	for _, request := range []struct{ method, path, body, rule string }{
		{http.MethodGet, bindings, "", "get_l3-routers"},
		{http.MethodPost, bindings, body(router), "create_l3-router"},
		{http.MethodPut, binding, priority, "update_l3-router"},
		{http.MethodDelete, binding, "", "delete_l3-router"},
		{http.MethodGet, schedulerRoutersPath + "/" + router + "/l3-agents", "", "get_l3-agents"},
	} {
		status, data := f.send(t, request.method, request.path, request.body, f.member)

		assert.Equal(t, http.StatusForbidden, status, "%s: %s", request.rule, data)
		assert.Contains(t, data, request.rule)
	}
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/agents/requests.go
func TestGophercloudSchedulesL3Routers(t *testing.T) {
	f := newL3SchedulerFixture(t)
	client := adminNetworkClient(t, f.instance.URL, f.admin)
	ctx := t.Context()
	router := f.router(t, true)
	hosted := func() []string {
		found, err := agents.ListL3Routers(ctx, client, f.gateway).Extract()
		require.NoError(t, err)
		ids := []string{}
		for _, item := range found {
			ids = append(ids, item.ID)
		}
		return ids
	}

	require.NoError(t, agents.RemoveL3Router(ctx, client, f.gateway, router).ExtractErr())
	removed := hosted()
	err := agents.ScheduleL3Router(ctx, client, f.gateway, agents.ScheduleL3RouterOpts{RouterID: router}).ExtractErr()
	require.NoError(t, err)
	pages, err := routers.ListL3Agents(client, router).AllPages(ctx)
	require.NoError(t, err)
	hosts, err := routers.ExtractL3Agents(pages)
	require.NoError(t, err)

	assert.NotContains(t, removed, router)
	assert.Contains(t, hosted(), router)
	require.Len(t, hosts, 1)
	assert.Equal(t, f.gateway, hosts[0].ID)
}
