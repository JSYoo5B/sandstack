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

// Nova's scheduler and compute service go on with a build whose state an
// administrator resets while it waits for a host.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2508-L2520
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/utils.py#L992-L997
func TestHeldBuildOutlivesAStateResetWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	admin := issueAdminToken(t, instance, "").ID
	control := func(path string) int {
		status, _, _ := request(t, instance, http.MethodPut, "/_sandstack/compute/"+path, "", adminHeaders)
		return status
	}
	require.Equal(t, http.StatusNoContent, control("hold-builds"))

	for _, test := range []struct{ reset, finish, opposite, status string }{
		{"error", "/complete-create", "/fail-create", "ACTIVE"},
		{"active", "/complete-create", "/fail-create", "ACTIVE"},
		{"active", "/fail-create", "/complete-create", "ERROR"},
	} {
		created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
			Name: "web", FlavorRef: "1", ImageRef: fixtureImageID,
		}, nil).Extract()
		require.NoError(t, err)
		status, _, body := computeVersionCall(t, instance, admin, "2.1", http.MethodPost,
			"/servers/"+created.ID+"/action", `{"os-resetState":{"state":"`+test.reset+`"}}`)
		require.Equal(t, http.StatusAccepted, status, "%s", body)

		assert.Equal(t, http.StatusNoContent, control("servers/"+created.ID+test.finish), "%+v", test)

		shown, err := servers.Get(t.Context(), clients.compute, created.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, test.status, shown.Status, "%+v", test)
		if test.status == "ACTIVE" {
			assert.NotEmpty(t, shown.Addresses, "%+v", test)
			assert.NoError(t, servers.Stop(t.Context(), clients.compute, created.ID).ExtractErr(), "%+v", test)
		} else {
			assert.Contains(t, shown.Fault.Message, "No valid host was found")
		}
		assert.Equal(t, http.StatusConflict, control("servers/"+created.ID+test.opposite), "%+v", test)
	}
}

// A reset needs the server in its cell, where Nova looks it up in the project of
// the caller.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3143-L3188
func TestHeldBuildIsHiddenFromOtherProjectsAfterAStateResetWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	admin := issueAdminToken(t, instance, "").ID
	other := imagePolicyToken(t, instance, createGrantProject(t, instance, admin, "other", "default"), "member")
	held, _, _ := request(t, instance, http.MethodPut, "/_sandstack/compute/hold-builds", "", adminHeaders)
	require.Equal(t, http.StatusNoContent, held)
	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "web", FlavorRef: "1", ImageRef: fixtureImageID,
	}, nil).Extract()
	require.NoError(t, err)
	path := "/servers/" + created.ID
	calls := []struct{ method, path, body string }{
		{http.MethodGet, path, ""},
		{http.MethodPost, path + "/action", `{"lock":null}`},
		{http.MethodDelete, path, ""},
	}
	for _, call := range calls {
		status, _, body := computeVersionCall(t, instance, other, "2.1", call.method, call.path, call.body)
		require.Equal(t, http.StatusForbidden, status, "%+v: %s", call, body)
	}

	status, _, body := computeVersionCall(t, instance, admin, "2.1", http.MethodPost, path+"/action",
		`{"os-resetState":{"state":"active"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	for _, call := range calls {
		status, headers, body := computeVersionCall(t, instance, other, "2.1", call.method, call.path, call.body)
		requireNovaMessage(t, http.StatusNotFound, "itemNotFound",
			"Instance "+created.ID+" could not be found.", status, headers, body)
	}
}
