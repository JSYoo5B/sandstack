package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/agents"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const agentsPath = networkPath + "/v2.0/agents"

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/agents_db.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/agent.py
func TestAgentRequestsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	_, listed := networkPolicySend(t, instance, http.MethodGet, agentsPath+"?sort_key=binary&sort_dir=desc", "", admin)
	ids := listedIDs(t, listed, "agents")
	require.Len(t, ids, 2)
	path := agentsPath + "/" + ids[0]
	missing := agentsPath + "/00000000-0000-0000-0000-000000000000"
	noAgent := neutronError("AgentNotFound", "Agent 00000000-0000-0000-0000-000000000000 could not be found.")
	hidden := neutronError("HTTPNotFound", "The resource could not be found.")

	for _, test := range []struct {
		name, method, path, body, token string
		status                          int
		want                            string
	}{
		{"member list", http.MethodGet, agentsPath, "", member, http.StatusOK, `{"agents":[]}`},
		{"member show", http.MethodGet, path, "", member, http.StatusNotFound, hidden},
		{"member update", http.MethodPut, path, `{"agent":{}}`, member, http.StatusNotFound, hidden},
		{"member delete", http.MethodDelete, path, "", member, http.StatusNotFound, hidden},
		{"missing show", http.MethodGet, missing, "", member, http.StatusNotFound, noAgent},
		{"missing update", http.MethodPut, missing, `{"agent":{}}`, admin, http.StatusNotFound, noAgent},
		{"missing delete", http.MethodDelete, missing, "", admin, http.StatusNotFound, noAgent},
		{"read only", http.MethodPut, path, `{"agent":{"host":"x"}}`, admin, http.StatusBadRequest,
			neutronError("HTTPBadRequest", "Cannot update read-only attribute host")},
		{"not a boolean", http.MethodPut, path, `{"agent":{"admin_state_up":"maybe"}}`, admin,
			http.StatusBadRequest, neutronError("InvalidInput",
				"Invalid input for operation: 'maybe' cannot be converted to boolean.")},
		{"unknown filter", http.MethodGet, agentsPath + "?color=red", "", admin, http.StatusBadRequest,
			neutronError("HTTPBadRequest", "['color'] is invalid attribute for filtering")},
		{"unsortable", http.MethodGet, agentsPath + "?sort_key=configurations&sort_dir=asc", "", admin,
			http.StatusBadRequest,
			neutronError("HTTPBadRequest", "['configurations'] is invalid attribute for sort_keys")},
		{"no agent is down", http.MethodGet, agentsPath + "?alive=false", "", admin, http.StatusOK,
			`{"agents":[]}`},
		{"configurations", http.MethodGet, agentsPath + "?configurations=x", "", admin, http.StatusOK,
			`{"agents":[]}`},
		{"filtered fields", http.MethodGet,
			agentsPath + "?agent_type=OVN%20Controller%20Gateway%20agent&fields=binary&fields=host&fields=alive", "", admin, http.StatusOK,
			`{"agents":[{"binary":"ovn-controller","host":"sandstack","alive":true}]}`},
		{"description", http.MethodPut, path, `{"agent":{"description":"d"}}`, admin, http.StatusOK, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, test.method, test.path, test.body, test.token)

			assert.Equal(t, test.status, status, "%s", body)
			if test.want != "" {
				assert.JSONEq(t, test.want, string(body))
			}
		})
	}

	request, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, instance.URL+path, nil)
	require.NoError(t, err)
	request.Header.Set("X-Auth-Token", admin)
	request.Header.Set("If-Match", "revision_number=1")
	response, err := instance.Client().Do(request)
	require.NoError(t, err)
	defer response.Body.Close()
	assert.Equal(t, http.StatusBadRequest, response.StatusCode)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/agents_db.py#L87-L177
func TestAgentStateDrivesAvailabilityZonesWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	_, listed := networkPolicySend(t, instance, http.MethodGet, agentsPath+"?agent_type=DHCP%20agent", "", admin)
	path := agentsPath + "/" + listedIDs(t, listed, "agents")[0]
	zones := networkPath + "/v2.0/availability_zones?resource=network"
	networksPath := networkPath + "/v2.0/networks"
	hinted := `{"network":{"availability_zone_hints":["nova"]}}`

	networkPolicySend(t, instance, http.MethodPut, path, `{"agent":{"admin_state_up":false}}`, admin)
	_, disabled := networkPolicySend(t, instance, http.MethodGet, zones, "", member)
	disabledStatus, disabledCreate := networkPolicySend(t, instance, http.MethodPost, networksPath, hinted, member)
	deleteStatus, _ := networkPolicySend(t, instance, http.MethodDelete, path, "", admin)
	_, deleted := networkPolicySend(t, instance, http.MethodGet, zones, "", member)
	deletedStatus, deletedCreate := networkPolicySend(t, instance, http.MethodPost, networksPath, hinted, member)

	assert.JSONEq(t, `{"availability_zones":[{"name":"nova","resource":"network","state":"unavailable"}]}`,
		string(disabled))
	assert.Equal(t, http.StatusCreated, disabledStatus, "%s", disabledCreate)
	assert.Equal(t, http.StatusNoContent, deleteStatus)
	assert.JSONEq(t, `{"availability_zones":[]}`, string(deleted))
	assert.Equal(t, http.StatusNotFound, deletedStatus)
	assert.JSONEq(t, neutronError("AvailabilityZoneNotFound", "AvailabilityZone nova could not be found."),
		string(deletedCreate))
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/agents/requests.go
func TestGophercloudManagesAgents(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	down, description := false, "drained"

	pages, err := agents.List(client, agents.ListOpts{AgentType: "OVN Controller Gateway agent"}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := agents.ExtractAgents(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	updated, err := agents.Update(ctx, client, listed[0].ID,
		agents.UpdateOpts{AdminStateUp: &down, Description: &description}).Extract()
	require.NoError(t, err)
	got, err := agents.Get(ctx, client, listed[0].ID).Extract()
	require.NoError(t, err)
	require.NoError(t, agents.Delete(ctx, client, listed[0].ID).ExtractErr())
	status, _, body := request(t, instance, http.MethodPost, "/_sandstack/reset", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	client = adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	restored, err := agents.Get(ctx, client, listed[0].ID).Extract()
	require.NoError(t, err)

	assert.False(t, updated.AdminStateUp)
	assert.Equal(t, "drained", got.Description)
	assert.Equal(t, "sandstack", got.Host)
	assert.True(t, got.Alive)
	assert.False(t, got.HeartbeatTimestamp.IsZero())
	assert.True(t, restored.AdminStateUp)
	assert.Empty(t, restored.Description)
}
