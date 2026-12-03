package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

func revertVolume(t *testing.T, client *gophercloud.ServiceClient, volumeID, snapshotID string) error {
	t.Helper()
	body := map[string]any{"revert": map[string]any{"snapshot_id": snapshotID}}
	_, err := client.Post(t.Context(), client.ServiceURL("volumes", volumeID, "action"), body, nil,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusAccepted}})
	return err
}

func createAvailableSnapshot(
	t *testing.T, send func(method, path string) int,
	client *gophercloud.ServiceClient, volumeID, name string,
) *snapshots.Snapshot {
	t.Helper()
	created, err := snapshots.Create(t.Context(), client, snapshots.CreateOpts{VolumeID: volumeID, Name: name}).Extract()
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, send(http.MethodPut, snapshotControlPath(created.ID, "complete-create")))
	return created
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L247-L279
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L390-L415
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/manager.py#L1158-L1244
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L3947-L3961
func TestGophercloudRevertsVolumeToLatestSnapshot(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	storage.Microversion = "3.40"
	ctx := t.Context()
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	send := func(method, path string) int {
		t.Helper()
		status, _, body := request(t, instance, method, path, "", admin)
		require.Less(t, status, http.StatusBadRequest, "%s", body)
		return status
	}
	older := createAvailableSnapshot(t, send, storage, fixtureVolumeID, "older")
	latest := createAvailableSnapshot(t, send, storage, fixtureVolumeID, "latest")
	before, err := volumes.Get(ctx, storage, fixtureVolumeID).Extract()
	require.NoError(t, err)
	storage.Microversion = "3.39"
	unsupportedErr := revertVolume(t, storage, fixtureVolumeID, latest.ID)
	storage.Microversion = "3.40"

	olderErr := revertVolume(t, storage, fixtureVolumeID, older.ID)
	require.Equal(t, http.StatusNoContent, send(http.MethodPut, "/_sandstack/volume/volumes/"+fixtureVolumeID+"/fault"))
	faultErr := revertVolume(t, storage, fixtureVolumeID, latest.ID)
	require.Equal(t, http.StatusNoContent, send(http.MethodDelete, "/_sandstack/volume/volumes/"+fixtureVolumeID+"/fault"))
	revertErr := revertVolume(t, storage, fixtureVolumeID, latest.ID)
	reverted, err := volumes.Get(ctx, storage, fixtureVolumeID).Extract()
	require.NoError(t, err)
	snapshot, err := snapshots.Get(ctx, storage, latest.ID).Extract()
	require.NoError(t, err)

	assert.True(t, gophercloud.ResponseCodeIs(unsupportedErr, http.StatusNotFound), "%v", unsupportedErr)
	assert.True(t, gophercloud.ResponseCodeIs(olderErr, http.StatusBadRequest), "%v", olderErr)
	assert.True(t, gophercloud.ResponseCodeIs(faultErr, http.StatusConflict), "%v", faultErr)
	assert.NoError(t, revertErr)
	assert.Equal(t, "available", reverted.Status)
	assert.Equal(t, before.Size, reverted.Size)
	assert.Equal(t, before.Metadata, reverted.Metadata)
	assert.Equal(t, before.Bootable, reverted.Bootable)
	assert.False(t, reverted.UpdatedAt.Before(before.UpdatedAt))
	assert.Equal(t, "available", snapshot.Status)
	assert.Equal(t, fixtureVolumeID, snapshot.VolumeID)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L390-L415
func TestGophercloudRevertToPendingSnapshotLeavesVolumeReverting(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	storage.Microversion = "3.40"
	ctx := t.Context()
	pending, err := snapshots.Create(ctx, storage, snapshots.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)

	revertErr := revertVolume(t, storage, fixtureVolumeID, pending.ID)
	volume, err := volumes.Get(ctx, storage, fixtureVolumeID).Extract()
	require.NoError(t, err)
	snapshot, err := snapshots.Get(ctx, storage, pending.ID).Extract()
	require.NoError(t, err)
	retryErr := revertVolume(t, storage, fixtureVolumeID, pending.ID)

	assert.True(t, gophercloud.ResponseCodeIs(revertErr, http.StatusConflict), "%v", revertErr)
	assert.Equal(t, "reverting", volume.Status)
	assert.Equal(t, "creating", snapshot.Status)
	assert.True(t, gophercloud.ResponseCodeIs(retryErr, http.StatusConflict), "%v", retryErr)
}
