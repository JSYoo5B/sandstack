package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L230-L245
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L463-L466
func TestComputePinnedAvailabilityZoneWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	create := func(extra string) string {
		status, _, body := computeVersionCall(t, instance, token, "2.96", http.MethodPost, "/servers",
			`{"server":{"name":"web","flavorRef":"1","imageRef":"`+fixtureImageID+`","networks":"auto"`+extra+`}}`)
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		created := decodeComputeObject(t, body, "server")
		assert.NotContains(t, created, "pinned_availability_zone")
		var id string
		require.NoError(t, json.Unmarshal(created["id"], &id))
		waitForServer(t, clients.compute, id, "ACTIVE")
		return id
	}
	pinnedID, freeID := create(`,"availability_zone":"nova"`), create("")
	pinned := func(version, id string) map[string]json.RawMessage {
		status, _, body := computeVersionCall(t, instance, token, version, http.MethodGet, "/servers/"+id, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		return decodeComputeObject(t, body, "server")
	}

	older, shown, free := pinned("2.95", pinnedID), pinned("2.96", pinnedID), pinned("2.96", freeID)
	_, _, listed := computeVersionCall(t, instance, token, "2.96", http.MethodGet, "/servers/detail", "")
	updateStatus, _, updated := computeVersionCall(t, instance, token, "2.96", http.MethodPut,
		"/servers/"+pinnedID, `{"server":{"name":"renamed"}}`)
	rebuildStatus, _, rebuilt := computeVersionCall(t, instance, token, "2.96", http.MethodPost,
		"/servers/"+pinnedID+"/action", `{"rebuild":{"imageRef":"`+fixtureImageID+`"}}`)

	assert.NotContains(t, older, "pinned_availability_zone")
	assert.Equal(t, `"nova"`, string(shown["pinned_availability_zone"]))
	assert.Equal(t, "null", string(free["pinned_availability_zone"]))
	for _, item := range decodeComputeList(t, listed, "servers") {
		assert.Contains(t, item, "pinned_availability_zone")
	}
	require.Equal(t, http.StatusOK, updateStatus, "%s", updated)
	assert.Equal(t, `"nova"`, string(decodeComputeObject(t, updated, "server")["pinned_availability_zone"]))
	require.Equal(t, http.StatusAccepted, rebuildStatus, "%s", rebuilt)
	assert.Equal(t, `"nova"`, string(decodeComputeObject(t, rebuilt, "server")["pinned_availability_zone"]))

	for _, body := range []string{`{"shelve":null}`, `{"unshelve":{"availability_zone":null}}`} {
		status, _, response := computeVersionCall(t, instance, token, "2.96", http.MethodPost,
			"/servers/"+pinnedID+"/action", body)
		require.Equal(t, http.StatusAccepted, status, "%s", response)
	}
	assert.Equal(t, "null", string(pinned("2.96", pinnedID)["pinned_availability_zone"]))
}
