package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5507-L5581
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L8088-L8212
func TestNovaSwapVolumeWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	clients := newBootClients(t, instance)
	replacementID := createBootableVolume(t, instance, clients.volume)
	collection := "/servers/" + fixtureServerID + "/os-volume_attachments"
	status, _, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost, collection,
		`{"volumeAttachment":{"volumeId":"`+fixtureVolumeID+`","device":"/dev/vdc"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	reset := func(migrationStatus string) {
		status, _, body := request(t, instance, http.MethodPost,
			volumePath+"/"+projectID+"/volumes/"+fixtureVolumeID+"/action",
			`{"os-reset_status":{"migration_status":"`+migrationStatus+`"}}`,
			map[string]string{"X-Auth-Token": admin})
		require.Equal(t, http.StatusAccepted, status, "%s", body)
	}
	swap := func(newVolumeID string) (int, []byte) {
		status, _, body := computeVersionCall(t, instance, admin, "2.85", http.MethodPut,
			collection+"/"+fixtureVolumeID, `{"volumeAttachment":{"volumeId":"`+newVolumeID+`"}}`)
		return status, body
	}

	reset("migrating")
	status, body = swap(replacementID)

	require.Equal(t, http.StatusConflict, status, "%s", body)
	assert.Contains(t, string(body), "Swapping a migrating volume is not supported.")

	reset("success")
	status, body = swap(replacementID)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	_, _, listed := computeVersionCall(t, instance, member, "2.1", http.MethodGet, collection, "")
	assert.Contains(t, string(listed), replacementID)
	assert.NotContains(t, string(listed), fixtureVolumeID)
	assert.Contains(t, string(listed), `"device":"/dev/vdb"`)
	old, err := volumes.Get(t.Context(), clients.volume, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", old.Status)
	replacement, err := volumes.Get(t.Context(), clients.volume, replacementID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "in-use", replacement.Status)
	_, _, actions := computeVersionCall(t, instance, member, "2.1", http.MethodGet,
		"/servers/"+fixtureServerID+"/os-instance-actions", "")
	assert.Contains(t, string(actions), "swap_volume")
}
