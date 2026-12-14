package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/attachments"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func availableSDKVolume(t *testing.T, instance *httptest.Server, client *gophercloud.ServiceClient) string {
	t.Helper()
	volume, err := volumes.Create(t.Context(), client, volumes.CreateOpts{Size: 1}, nil).Extract()
	require.NoError(t, err)
	status, _, data := request(t, instance, http.MethodPut, volumeCompleteCreatePath(volume.ID), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	return volume.ID
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/volumes.py#L195-L207
func TestGophercloudReadsVolumeServiceFields(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	var volume struct {
		SharedTargets *bool   `json:"shared_targets"`
		ServiceUUID   *string `json:"service_uuid"`
	}

	err := volumes.Get(t.Context(), microversionVolumeClient(t, provider, "3.48"), fixtureVolumeID).ExtractInto(&volume)

	require.NoError(t, err)
	require.NotNil(t, volume.SharedTargets)
	assert.False(t, *volume.SharedTargets)
	require.NotNil(t, volume.ServiceUUID)
	assert.Equal(t, emulatedVolumeServiceUUID, *volume.ServiceUUID)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/backups.py#L147-L202
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py#L637-L661
func TestGophercloudCreatesBackupInAvailabilityZone(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := microversionVolumeClient(t, provider, "3.51")
	standard := availableSDKVolume(t, instance, client)
	elsewhere := availableSDKVolume(t, instance, client)

	created, standardErr := backups.Create(t.Context(), client,
		backups.CreateOpts{VolumeID: standard, AvailabilityZone: "nova"}).Extract()
	failed, elsewhereErr := backups.Create(t.Context(), client,
		backups.CreateOpts{VolumeID: elsewhere, AvailabilityZone: "elsewhere"}).Extract()

	require.NoError(t, standardErr)
	require.NoError(t, elsewhereErr)
	backup, err := backups.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "creating", backup.Status)
	require.NotNil(t, backup.AvailabilityZone)
	assert.Equal(t, "nova", *backup.AvailabilityZone)
	backup, err = backups.Get(t.Context(), client, failed.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "error", backup.Status)
	assert.Equal(t, "Service not found for creating backup.", backup.FailReason)
	require.NotNil(t, backup.AvailabilityZone)
	assert.Equal(t, "elsewhere", *backup.AvailabilityZone)
	volume, err := volumes.Get(t.Context(), client, elsewhere).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", volume.Status)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/attachments.py#L108-L211
func TestGophercloudCreatesAttachmentWithMode(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := microversionVolumeClient(t, provider, "3.54")
	volumeID := availableSDKVolume(t, instance, client)

	attachment, err := attachments.Create(t.Context(), client, attachments.CreateOpts{
		VolumeUUID: volumeID, InstanceUUID: "4a3b2c1d-0e9f-4a8b-9c7d-6e5f4a3b2c1d", Mode: "ro",
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, "ro", attachment.AttachMode)
	shown, err := attachments.Get(t.Context(), client, attachment.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "ro", shown.AttachMode)
}
