package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/attachinterfaces"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L8405-L8418
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L1818-L1858
func TestNovaDetachKeepsPortThatCannotBeDeleted(t *testing.T) {
	held := bootServerHoldingForeignFloatingIP(t)
	ctx := t.Context()

	status, _, body := request(t, held.instance, http.MethodDelete,
		computePath+"/servers/"+held.serverID+"/os-interface/"+held.portID, "",
		map[string]string{"X-Auth-Token": held.token})

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, body)
	port, err := ports.Get(ctx, held.clients.network, held.portID).Extract()
	require.NoError(t, err)
	assert.Equal(t, held.serverID, port.DeviceID)
	pages, err := attachinterfaces.List(held.clients.compute, held.serverID).AllPages(ctx)
	require.NoError(t, err)
	listed, err := attachinterfaces.ExtractInterfaces(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, held.portID, listed[0].PortID)
	server, err := servers.Get(ctx, held.clients.compute, held.serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "ACTIVE", server.Status)
	require.NoError(t, servers.ResetState(ctx,
		adminComputeClient(t, held.instance, ""), held.serverID, servers.StateError).ExtractErr())
	server, err = servers.Get(ctx, held.clients.compute, held.serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, http.StatusInternalServerError, server.Fault.Code)
	assert.Equal(t, "Conflict", server.Fault.Message)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5663-L5676
func TestNovaRefusedDetachRecordsFailedEvent(t *testing.T) {
	held := bootServerHoldingForeignFloatingIP(t)
	detached := attachinterfaces.Delete(t.Context(), held.clients.compute, held.serverID, held.portID)
	require.NoError(t, detached.ExtractErr())

	action, events := actionEvents(t, held.instance, held.token, "2.51", held.serverID,
		detached.Header.Get("X-Openstack-Request-Id"))

	assert.Equal(t, "detach_interface", action["action"])
	assert.Equal(t, "Error", action["message"])
	require.Len(t, events, 1)
	assert.Equal(t, "compute_detach_interface", events[0]["event"])
	assert.Equal(t, "Error", events[0]["result"])
	_, events = actionEvents(t, held.instance, issueAdminToken(t, held.instance, "").ID, "2.84", held.serverID,
		detached.Header.Get("X-Openstack-Request-Id"))
	require.Len(t, events, 1)
	assert.Equal(t, "Conflict", events[0]["details"])
}
