package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4142-L4157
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
