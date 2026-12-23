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

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L3340-L3367
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6121-L6140
func TestAbortedBuildKeepsVolumeMappingsNotDeletedOnTermination(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	ctx := t.Context()
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	portID := createTrunkPorts(t, clients.network, 1)[0]
	status, _, body := request(t, instance, http.MethodPut, "/network/v2.0/ports/"+portID,
		`{"port":{"binding:vnic_type":"baremetal"}}`,
		map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID})
	require.Equal(t, http.StatusOK, status, "%s", body)
	kept := createBootableVolume(t, instance, clients.volume)
	removed := createBootableVolume(t, instance, clients.volume)

	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "aborted", FlavorRef: "1", Networks: []servers.Network{{Port: portID}},
		BlockDevice: []servers.BlockDevice{
			{SourceType: servers.SourceImage, UUID: fixtureImageID, DestinationType: servers.DestinationLocal},
			{SourceType: servers.SourceVolume, UUID: kept, BootIndex: -1, DestinationType: servers.DestinationVolume},
			{SourceType: servers.SourceVolume, UUID: removed, BootIndex: -1,
				DestinationType: servers.DestinationVolume, DeleteOnTermination: true},
		},
		ImageRef: fixtureImageID,
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ERROR")

	server, err := servers.Get(ctx, clients.compute, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, []servers.AttachedVolume{{ID: kept}}, server.AttachedVolumes)
	volume, err := volumes.Get(ctx, clients.volume, kept).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", volume.Status)
	assert.Empty(t, volume.Attachments)
	_, err = volumes.Get(ctx, clients.volume, removed).Extract()
	assert.Error(t, err)
	attachment, err := volumeattach.Get(ctx, clients.compute, created.ID, kept).Extract()
	require.NoError(t, err)
	assert.Equal(t, kept, attachment.VolumeID)

	status, headers, body := computeVersionCall(t, instance, admin, "2.1", http.MethodPost,
		"/os-assisted-volume-snapshots",
		`{"snapshot":{"volume_id":"`+kept+`","create_info":{"snapshot_id":"s","type":"qcow2","new_file":"f"}}}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Instance "+created.ID+" is not ready", status, headers, body)
	status, headers, body = computeVersionCall(t, instance, clients.compute.ProviderClient.Token(), "2.1",
		http.MethodDelete, "/servers/"+created.ID+"/os-volume_attachments/"+kept, "")
	requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
		"Cannot 'detach_volume' instance "+created.ID+" while it is in vm_state error", status, headers, body)

	require.NoError(t, servers.Delete(ctx, clients.compute, created.ID).ExtractErr())
	_, err = volumes.Get(ctx, clients.volume, kept).Extract()
	assert.NoError(t, err)
}
