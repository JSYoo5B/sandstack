package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L3993-L4034
func TestComputeHeldBuildMovesActionUpdatedAtWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut, "/_sandstack/compute/hold-builds", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "web", FlavorRef: "1", ImageRef: fixtureImageID,
	}, nil).Extract()
	require.NoError(t, err)
	status, _, body = request(t, instance, http.MethodPut,
		"/_sandstack/compute/servers/"+created.ID+"/complete-create", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	token := clients.compute.ProviderClient.Token()
	path := "/servers/" + created.ID + "/os-instance-actions"
	status, _, body = computeVersionCall(t, instance, token, "2.58", http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	listed := decodeComputeList(t, body, "instanceActions")
	require.Len(t, listed, 1)
	var requestID string
	require.NoError(t, json.Unmarshal(listed[0]["request_id"], &requestID))

	status, _, body = computeVersionCall(t, instance, token, "2.58", http.MethodGet, path+"/"+requestID, "")

	require.Equal(t, http.StatusOK, status, "%s", body)
	var shown struct {
		Action struct {
			StartTime string `json:"start_time"`
			UpdatedAt string `json:"updated_at"`
			Events    []struct {
				StartTime  string `json:"start_time"`
				FinishTime string `json:"finish_time"`
			} `json:"events"`
		} `json:"instanceAction"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	require.Len(t, shown.Action.Events, 1)
	assert.Equal(t, shown.Action.StartTime, shown.Action.Events[0].StartTime)
	assert.Equal(t, shown.Action.UpdatedAt, shown.Action.Events[0].FinishTime)
	assert.Greater(t, shown.Action.UpdatedAt, shown.Action.StartTime)
}
