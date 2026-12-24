package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/instanceactions"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type wireActionEvent map[string]any

func actionEvents(
	t *testing.T, instance *httptest.Server, token, version, serverID, requestID string,
) (map[string]any, []wireActionEvent) {
	t.Helper()
	status, _, body := request(t, instance, http.MethodGet,
		computePath+"/servers/"+serverID+"/os-instance-actions/"+requestID, "",
		map[string]string{"X-Auth-Token": token, "X-OpenStack-Nova-API-Version": version})
	require.Equal(t, http.StatusOK, status, "%s", body)
	var shown struct {
		Action map[string]any `json:"instanceAction"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	raw, err := json.Marshal(shown.Action["events"])
	require.NoError(t, err)
	var events []wireActionEvent
	require.NoError(t, json.Unmarshal(raw, &events))
	return shown.Action, events
}

func eventKeys(event wireActionEvent) []string {
	keys := mapKeys(event)
	slices.Sort(keys)
	return keys
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_actions.py#L150-L211
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/instance_actions.py
func TestNovaActionEventsByRoleAndVersionWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	member := computeRoleToken(t, instance, projectID, "member")
	reader := computeRoleToken(t, instance, projectID, "reader")
	stopped := servers.Stop(t.Context(), clients.compute, serverID)
	require.NoError(t, stopped.ExtractErr())
	stop := stopped.Header.Get("X-Openstack-Request-Id")

	base := []string{"event", "finish_time", "result", "start_time"}
	with := func(extra ...string) []string {
		keys := append(slices.Clone(base), extra...)
		slices.Sort(keys)
		return keys
	}
	for _, test := range []struct {
		name, token, version string
		keys                 []string
	}{
		{"admin 2.1", admin, "2.1", with("traceback")},
		{"admin 2.62", admin, "2.62", with("traceback", "host", "hostId")},
		{"admin 2.84", admin, "2.84", with("traceback", "host", "hostId", "details")},
		{"member 2.50", member, "2.50", nil},
		{"member 2.51", member, "2.51", base},
		{"member 2.62", member, "2.62", with("hostId")},
		{"member 2.84", member, "2.84", with("hostId")},
		{"reader 2.1", reader, "2.1", nil},
		{"reader 2.51", reader, "2.51", base},
	} {
		t.Run(test.name, func(t *testing.T) {
			action, events := actionEvents(t, instance, test.token, test.version, serverID, stop)

			if test.keys == nil {
				assert.NotContains(t, action, "events")
				return
			}
			require.Len(t, events, 1)
			assert.Equal(t, test.keys, eventKeys(events[0]))
			assert.Equal(t, "compute_stop_instance", events[0]["event"])
			assert.Equal(t, "Success", events[0]["result"])
			assert.Equal(t, action["start_time"], events[0]["start_time"])
		})
	}

	detail, err := instanceactions.Get(t.Context(), clients.compute, serverID, stop).Extract()
	require.NoError(t, err)
	assert.Nil(t, detail.Events)
	latest := *clients.compute
	latest.Microversion = "2.84"
	detail, err = instanceactions.Get(t.Context(), &latest, serverID, stop).Extract()
	require.NoError(t, err)
	require.NotNil(t, detail.Events)
	require.Len(t, *detail.Events, 1)
	assert.Equal(t, "compute_stop_instance", (*detail.Events)[0].Event)

	status, headers, body := computeCall(t, instance, admin, http.MethodPost, "/servers/"+serverID+"/action",
		`{"migrate":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	action, events := actionEvents(t, instance, admin, "2.84", serverID, headers.Get("X-Openstack-Request-Id"))
	assert.Equal(t, "Error", action["message"])
	require.Len(t, events, 2)
	assert.Equal(t, "cold_migrate", events[0]["event"])
	assert.Equal(t, "Error", events[0]["result"])
	assert.Equal(t, "No valid host was found. No valid host found for cold migrate", events[0]["details"])
	assert.Equal(t, "conductor_migrate_server", events[1]["event"])
}
