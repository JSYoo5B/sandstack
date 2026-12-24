package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResetRemovesNetworkFlavorsAndServiceProfilesWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	createPolicyNetworkResource(t, instance, serviceProfilesPath,
		`{"service_profile":{"driver":"`+ovnProviderDriver+`"}}`, admin)
	createPolicyNetworkResource(t, instance, flavorsPath,
		`{"flavor":{"name":"gold","service_type":"L3_ROUTER_NAT"}}`, admin)

	status, _, body := request(t, instance, http.MethodPost, "/_sandstack/reset", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	admin = issueAdminToken(t, instance, "").ID
	_, flavors := networkPolicySend(t, instance, http.MethodGet, flavorsPath, "", admin)
	_, profiles := networkPolicySend(t, instance, http.MethodGet, serviceProfilesPath, "", admin)

	assert.JSONEq(t, `{"flavors":[]}`, string(flavors))
	assert.JSONEq(t, `{"service_profiles":[]}`, string(profiles))
}

// The second server cannot reserve the volume that the first one took, so the
// request is rejected as a whole.
func TestRejectedMultipleCreateKeepsRequestedVolumeWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	token := clients.compute.ProviderClient.Token()
	volume, err := volumes.Create(t.Context(), clients.volume, volumes.CreateOpts{Name: "data", Size: 1}, nil).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+volume.ID+"/complete-create", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	before, err := volumes.List(clients.volume, volumes.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)

	status, _, body = computeVersionCall(t, instance, token, "2.37", http.MethodPost, "/servers",
		`{"server":{"name":"web","flavorRef":"1","networks":"none","min_count":2,"block_device_mapping_v2":[`+
			`{"boot_index":0,"uuid":"`+fixtureImageID+`","source_type":"image","destination_type":"volume",`+
			`"volume_size":1},`+
			`{"boot_index":-1,"uuid":"`+fixtureImageID+`","volume_id":"`+volume.ID+`","source_type":"image",`+
			`"destination_type":"volume","volume_size":1,"delete_on_termination":true}]}}`)
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	require.Contains(t, string(body), "status must be available or downloading to reserve")
	kept, err := volumes.Get(t.Context(), clients.volume, volume.ID).Extract()
	require.NoError(t, err)
	after, err := volumes.List(clients.volume, volumes.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)

	assert.Equal(t, "available", kept.Status)
	assert.Empty(t, kept.Attachments)
	listed, err := volumes.ExtractVolumes(before)
	require.NoError(t, err)
	remaining, err := volumes.ExtractVolumes(after)
	require.NoError(t, err)
	assert.Len(t, remaining, len(listed))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/block_device.py#L310-L320
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/assisted_volume_snapshots.py#L41-L107
func TestAssistedSnapshotRefusesVolumeOfSeveralServersWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	volumeID := createMultiattachVolume(t, instance, clients.volume)
	for _, name := range []string{"first", "second"} {
		serverID := bootImageServer(t, clients.compute, name, fixtureImageID)
		status, _, body := computeVersionCall(t, instance, admin, "2.79", http.MethodPost,
			"/servers/"+serverID+"/os-volume_attachments", `{"volumeAttachment":{"volumeId":"`+volumeID+`"}}`)
		require.Equal(t, http.StatusOK, status, "%s", body)
	}

	createStatus, createHeaders, created := computeVersionCall(t, instance, admin, "2.1", http.MethodPost,
		"/os-assisted-volume-snapshots", `{"snapshot":{"volume_id":"`+volumeID+
			`","create_info":{"snapshot_id":"s","type":"qcow2","new_file":"f"}}}`)
	deleteStatus, _, deleted := computeVersionCall(t, instance, admin, "2.1", http.MethodDelete,
		"/os-assisted-volume-snapshots/s?delete_info=%7B%22volume_id%22%3A%22"+volumeID+"%22%7D", "")

	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Block Device Mapping "+volumeID+
		" is a multi-attach volume and is not valid for this operation.", createStatus, createHeaders, created)
	assert.Equal(t, http.StatusInternalServerError, deleteStatus)
	assert.Contains(t, string(deleted), "VolumeBDMIsMultiAttach")
}
