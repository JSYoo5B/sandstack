package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4143-L4158
func TestNovaRevertOfADownsizeChecksQuotaWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	ctx := t.Context()
	member, projectID := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	limit := func(ram string) {
		status, _, body := quotaCall(t, instance, admin, http.MethodPut, "/os-quota-sets/"+projectID,
			`{"quota_set":{"ram":`+ram+`,"force":true}}`, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	status, _, body := computeVersionCall(t, instance, computeRoleToken(t, instance, projectID, "admin"), "2.1",
		http.MethodPost, "/flavors", `{"flavor":{"id":"big","name":"big","ram":2048,"vcpus":1,"disk":1}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "web", ImageRef: fixtureImageID, FlavorRef: "big",
	}, nil).Extract()
	require.NoError(t, err)
	require.NoError(t, servers.Resize(ctx, clients.compute, created.ID,
		servers.ResizeOpts{FlavorRef: "1"}).ExtractErr())
	limit("1024")
	action := "/servers/" + created.ID + "/action"
	var headers http.Header

	status, headers, body = computeVersionCall(t, instance, member, "2.1", http.MethodPost, action,
		`{"revertResize":null}`)

	requireNovaMessage(t, http.StatusInternalServerError, "computeFault",
		"Unexpected API Error. Please report this at http://bugs.launchpad.net/nova/ and attach the Nova API log "+
			"if possible.\n<class 'nova.exception.TooManyInstances'>", status, headers, body)
	server, err := servers.Get(ctx, clients.compute, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "VERIFY_RESIZE", server.Status)

	limit("-1")
	require.NoError(t, servers.RevertResize(ctx, clients.compute, created.ID).ExtractErr())
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4093-L4158
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/utils.py#L1233-L1243
func TestNovaRevertQuotaFollowsStateChecksAndNamesAnUnrequestedResourceWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	ctx := t.Context()
	member, projectID := primaryComputeToken(t, instance)
	status, _, body := computeVersionCall(t, instance, computeRoleToken(t, instance, projectID, "admin"), "2.1",
		http.MethodPost, "/flavors", `{"flavor":{"id":"wide","name":"wide","ram":512,"vcpus":2,"disk":1}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "web", ImageRef: fixtureImageID, FlavorRef: "wide",
	}, nil).Extract()
	require.NoError(t, err)
	require.NoError(t, servers.Resize(ctx, clients.compute, created.ID,
		servers.ResizeOpts{FlavorRef: "1"}).ExtractErr())
	status, _, body = quotaCall(t, instance, issueAdminToken(t, instance, "").ID, http.MethodPut,
		"/os-quota-sets/"+projectID, `{"quota_set":{"ram":512,"force":true}}`, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	revert := func(serverID string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, member, "2.1", http.MethodPost, "/servers/"+serverID+"/action",
			`{"revertResize":null}`)
	}

	status, headers, body := revert(fixtureServerID)
	requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
		"Cannot 'revertResize' instance "+fixtureServerID+" while it is in vm_state active", status, headers, body)

	require.NoError(t, servers.Lock(ctx, clients.compute, created.ID).ExtractErr())
	status, headers, body = revert(created.ID)
	requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
		"Instance "+created.ID+" is locked", status, headers, body)
	require.NoError(t, servers.Unlock(ctx, clients.compute, created.ID).ExtractErr())

	status, headers, body = revert(created.ID)
	requireNovaMessage(t, http.StatusInternalServerError, "computeFault",
		"Unexpected API Error. Please report this at http://bugs.launchpad.net/nova/ and attach the Nova API log "+
			"if possible.\n<class 'KeyError'>", status, headers, body)
	status, _, body = computeVersionCall(t, instance, member, "2.1", http.MethodGet,
		"/servers/"+created.ID+"/os-instance-actions", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.NotContains(t, string(body), "revertResize")

	require.NoError(t, servers.ConfirmResize(ctx, clients.compute, created.ID).ExtractErr())
}
