package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5437-L5450
func TestNovaHeldVolumeStateAnswersWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member := clients.compute.ProviderClient.Token()
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	rootID := createBootableVolume(t, instance, clients.volume)
	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "web", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: rootID,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	data, err := volumes.Create(t.Context(), clients.volume, volumes.CreateOpts{Size: 1}, nil).Extract()
	require.NoError(t, err)
	path := "/servers/" + created.ID

	status, headers, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost,
		path+"/os-volume_attachments", `{"volumeAttachment":{"volumeId":"`+data.ID+`"}}`)

	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Invalid input received: Invalid volume: Volume "+
		data.ID+" status must be available or downloading to reserve, but the current status is creating. "+
		"(HTTP 400)", status, headers, body)

	status, _, body = request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+data.ID+"/complete-create", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	_, err = volumeattach.Create(t.Context(), clients.compute, created.ID,
		volumeattach.CreateOpts{VolumeID: data.ID}).Extract()
	require.NoError(t, err)
	status, _, body = request(t, instance, http.MethodPost, volumePath+"/volumes/"+data.ID+"/action",
		`{"os-reset_status":{"status":"extending"}}`, map[string]string{"X-Auth-Token": admin})
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	status, headers, body = computeVersionCall(t, instance, member, "2.1", http.MethodDelete,
		path+"/os-volume_attachments/"+data.ID, "")

	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Invalid volume: Invalid input received: "+
		"Invalid volume: Unable to detach volume. Volume status must be 'in-use' and attach_status must be "+
		"'attached' to detach. (HTTP 400)", status, headers, body)

	status, _, body = computeVersionCall(t, instance, member, "2.1", http.MethodPost, path+"/action",
		`{"createImage":{"name":"copy"}}`)

	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Contains(t, string(body), "status must be available, in-use, but current status is: extending.")

	require.NoError(t, servers.Delete(t.Context(), clients.compute, created.ID).ExtractErr())
	released, err := volumes.Get(t.Context(), clients.volume, data.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", released.Status)
	assert.Empty(t, released.Attachments)
}
