package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/instanceactions"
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
