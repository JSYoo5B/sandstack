package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L350-L359
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L443-L455
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L155-L223
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/manager/create_volume.py#L1163-L1210
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/manager.py#L645-L768
func TestGophercloudCreatesVolumeFromBackupAtMicroversion347(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := func(id, action string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPut, backupControlPath(id, action), "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	_, err = storage.Put(ctx, storage.ServiceURL("volumes", fixtureVolumeID, "metadata"),
		map[string]any{"metadata": map[string]string{"team": "storage"}}, nil,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	require.NoError(t, err)
	backup, err := backups.Create(ctx, storage, backups.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)
	control(backup.ID, "complete-create")
	storage.Microversion = "3.47"

	created, err := volumes.Create(ctx, storage, volumes.CreateOpts{
		BackupID: backup.ID, Name: "from-backup",
	}, nil).Extract()
	require.NoError(t, err)
	creating, err := volumes.Get(ctx, storage, created.ID).Extract()
	require.NoError(t, err)
	restoring, err := backups.Get(ctx, storage, backup.ID).Extract()
	require.NoError(t, err)
	_, busyErr := volumes.Create(ctx, storage, volumes.CreateOpts{BackupID: backup.ID}, nil).Extract()
	control(backup.ID, "complete-restore")
	available, err := volumes.Get(ctx, storage, created.ID).Extract()
	require.NoError(t, err)
	restored, err := backups.Get(ctx, storage, backup.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "creating", created.Status)
	assert.Equal(t, 1, created.Size)
	assert.Equal(t, "from-backup", created.Name)
	assert.Empty(t, created.SnapshotID)
	assert.Equal(t, "creating", creating.Status)
	assert.Equal(t, "restoring", restoring.Status)
	assert.True(t, gophercloud.ResponseCodeIs(busyErr, http.StatusBadRequest), "%v", busyErr)
	assert.Equal(t, "available", available.Status)
	assert.Equal(t, "from-backup", available.Name)
	assert.Equal(t, map[string]string{"team": "storage", "src_backup_id": backup.ID}, available.Metadata)
	assert.Equal(t, "available", restored.Status)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L325-L348
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L432-L441
// https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L3513-L3653
func TestGophercloudCreatesVolumeFromComputeSnapshotImageAtMicroversion346(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	imageClient := newSnapshotImageClient(t, authenticate(t, instance))
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	rootID := createBootableVolume(t, instance, clients.volume)
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "db", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: rootID,
			BootIndex: 0, DeleteOnTermination: false,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	imageID, err := servers.CreateImage(ctx, clients.compute, created.ID, servers.CreateImageOpts{
		Name: "db-snap",
	}).ExtractImageID()
	require.NoError(t, err)
	image := waitForImage(t, imageClient, imageID)
	encoded, ok := image.Properties["block_device_mapping"].(string)
	require.True(t, ok)
	var mappings []struct {
		SnapshotID string `json:"snapshot_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(encoded), &mappings))
	require.Len(t, mappings, 1)
	status, _, body := request(t, instance, http.MethodPut, snapshotControlPath(mappings[0].SnapshotID, "complete-create"),
		"", map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	snapshot, err := snapshots.Get(ctx, clients.volume, mappings[0].SnapshotID).Extract()
	require.NoError(t, err)
	require.Equal(t, "available", snapshot.Status)

	clients.volume.Microversion = "3.45"
	_, legacyErr := volumes.Create(ctx, clients.volume, volumes.CreateOpts{ImageID: imageID}, nil).Extract()
	clients.volume.Microversion = "3.46"
	fromImage, err := volumes.Create(ctx, clients.volume, volumes.CreateOpts{
		ImageID: imageID, Name: "restored-root",
	}, nil).Extract()
	require.NoError(t, err)
	read, err := volumes.Get(ctx, clients.volume, fromImage.ID).Extract()
	require.NoError(t, err)

	assert.True(t, gophercloud.ResponseCodeIs(legacyErr, http.StatusBadRequest), "%v", legacyErr)
	assert.Equal(t, snapshot.ID, fromImage.SnapshotID)
	assert.Equal(t, snapshot.Size, fromImage.Size)
	assert.Equal(t, "creating", fromImage.Status)
	assert.Equal(t, snapshot.ID, read.SnapshotID)
	assert.Nil(t, read.VolumeImageMetadata)
}
