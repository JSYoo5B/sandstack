package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/instanceactions"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5619-L5657
func TestNovaFailedInterfaceAttachEventsWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	member := clients.compute.ProviderClient.Token()
	attach := func(body string) string {
		status, headers, response := computeVersionCall(t, instance, member, "2.1", http.MethodPost,
			"/servers/"+serverID+"/os-interface", `{"interfaceAttachment":`+body+`}`)
		require.GreaterOrEqual(t, status, http.StatusBadRequest, "%s", response)
		return headers.Get("X-Openstack-Request-Id")
	}
	missingNetwork := attach(`{"net_id":"40000000-0000-4000-8000-000000000009"}`)
	missingPort := attach(`{"port_id":"40000000-0000-4000-8000-000000000009"}`)

	action, events := actionEvents(t, instance, admin, "2.84", serverID, missingNetwork)

	assert.Equal(t, "Error", action["message"])
	require.Len(t, events, 1)
	assert.Equal(t, "compute_attach_interface", events[0]["event"])
	assert.Equal(t, "Error", events[0]["result"])
	assert.Equal(t, "Network 40000000-0000-4000-8000-000000000009 could not be found.", events[0]["details"])

	action, events = actionEvents(t, instance, admin, "2.84", serverID, missingPort)

	assert.Nil(t, action["message"])
	assert.Empty(t, events)
	listed, err := instanceactions.List(clients.compute, serverID, nil).AllPages(t.Context())
	require.NoError(t, err)
	records, err := instanceactions.ExtractInstanceActions(listed)
	require.NoError(t, err)
	assert.Len(t, records, 3)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L192-L217
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L701-L725
func TestNovaInterfaceAttachFaultWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	member := clients.compute.ProviderClient.Token()
	path := "/servers/" + serverID
	call := func(token, method, target, body string) []byte {
		t.Helper()
		status, _, response := computeVersionCall(t, instance, token, "2.1", method, target, body)
		require.Less(t, status, http.StatusInternalServerError, "%s", response)
		return response
	}
	shownFault := func(token string) map[string]any {
		t.Helper()
		var shown struct {
			Server struct {
				Status string         `json:"status"`
				Fault  map[string]any `json:"fault"`
			} `json:"server"`
		}
		require.NoError(t, json.Unmarshal(call(token, http.MethodGet, path, ""), &shown))
		return shown.Server.Fault
	}
	call(member, http.MethodPost, path+"/os-interface",
		`{"interfaceAttachment":{"net_id":"40000000-0000-4000-8000-000000000009"}}`)
	assert.Nil(t, shownFault(member))

	call(admin, http.MethodPost, path+"/action", `{"os-resetState":{"state":"error"}}`)

	for _, token := range []string{member, admin} {
		fault := shownFault(token)
		assert.EqualValues(t, http.StatusNotFound, fault["code"])
		assert.Equal(t, "Network 40000000-0000-4000-8000-000000000009 could not be found.", fault["message"])
		assert.NotEmpty(t, fault["created"])
		assert.NotContains(t, fault, "details")
	}
	result := servers.Get(t.Context(), clients.compute, serverID)
	got, err := result.Extract()
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, got.Fault.Code)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L133-L154
func TestNovaFaultDetailsAreAdminOnlyWire(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	member, _ := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/compute/servers/"+fixtureServerID+"/fault", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	_, _, hidden := computeVersionCall(t, instance, member, "2.1", http.MethodGet, "/servers/detail", "")
	_, _, shown := computeVersionCall(t, instance, admin, "2.1", http.MethodGet, "/servers/"+fixtureServerID, "")

	assert.Contains(t, string(hidden), `"message":"Injected server fault"`)
	assert.NotContains(t, string(hidden), `"details"`)
	assert.Contains(t, string(shown), `"details":"Traceback (most recent call last):\n`+
		`nova.exception.NovaException: Injected server fault\n"`)
}
