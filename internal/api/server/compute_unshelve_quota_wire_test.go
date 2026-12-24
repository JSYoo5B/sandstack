package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4817-L4851
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conf/quota.py#L234-L236
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2825-L2833
func TestNovaUnshelveAndRestoreIgnoreExceededQuotaWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	ctx := t.Context()
	member, projectID := primaryComputeToken(t, instance)
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	require.NoError(t, servers.Shelve(ctx, clients.compute, serverID).ExtractErr())
	admin := issueAdminToken(t, instance, "").ID
	status, _, body := quotaCall(t, instance, admin, http.MethodGet, "/os-quota-sets/"+projectID+"/detail", "", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"cores":{"limit":20,"in_use":2,`)
	status, _, body = quotaCall(t, instance, admin, http.MethodPut, "/os-quota-sets/"+projectID,
		`{"quota_set":{"instances":0,"cores":0,"ram":0,"force":true}}`, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	action := func(body string) (int, http.Header, []byte) {
		t.Helper()
		return computeCall(t, instance, member, http.MethodPost, "/servers/"+serverID+"/action", body)
	}

	status, headers, body := action(`{"restore":null}`)
	requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
		"Cannot 'restore' instance "+serverID+" while it is in vm_state shelved_offloaded", status, headers, body)

	status, _, body = action(`{"unshelve":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, body)
	server, err := servers.Get(ctx, clients.compute, serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "ACTIVE", server.Status)
}
