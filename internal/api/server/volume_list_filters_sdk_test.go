package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L154-L189
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/snapshots.py#L122-L146
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/backups.py#L109-L111
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L455-L526
func TestGophercloudListsFilterAndSortByMicroversion(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	tagged, err := volumes.Create(ctx, storage, volumes.CreateOpts{
		Size: 1, Name: "tagged", Metadata: map[string]string{"tier": "gold"},
	}, nil).Extract()
	require.NoError(t, err)
	var snapshotIDs []string
	for _, name := range []string{"b-snapshot", "a-snapshot"} {
		snapshot, err := snapshots.Create(ctx, storage, snapshots.CreateOpts{VolumeID: fixtureVolumeID, Name: name}).Extract()
		require.NoError(t, err)
		snapshotIDs = append(snapshotIDs, snapshot.ID)
	}
	backup, err := backups.Create(ctx, storage, backups.CreateOpts{VolumeID: fixtureVolumeID, Name: "only"}).Extract()
	require.NoError(t, err)
	listVolumes := func(opts volumes.ListOpts) ([]string, error) {
		pages, err := volumes.List(storage, opts).AllPages(ctx)
		if err != nil {
			return nil, err
		}
		found, err := volumes.ExtractVolumes(pages)
		require.NoError(t, err)
		ids := []string{}
		for _, volume := range found {
			ids = append(ids, volume.ID)
		}
		return ids, nil
	}
	listSnapshots := func(opts snapshots.ListOpts) ([]string, error) {
		pages, err := snapshots.ListDetail(storage, opts).AllPages(ctx)
		if err != nil {
			return nil, err
		}
		found, err := snapshots.ExtractSnapshots(pages)
		require.NoError(t, err)
		ids := []string{}
		for _, snapshot := range found {
			ids = append(ids, snapshot.ID)
		}
		return ids, nil
	}
	listBackups := func(opts backups.ListDetailOpts) ([]string, error) {
		pages, err := backups.ListDetail(storage, opts).AllPages(ctx)
		if err != nil {
			return nil, err
		}
		found, err := backups.ExtractBackups(pages)
		require.NoError(t, err)
		ids := []string{}
		for _, item := range found {
			ids = append(ids, item.ID)
		}
		return ids, nil
	}
	notBootable := false

	storage.Microversion = "3.0"
	legacyMetadata, legacyMetadataErr := listVolumes(volumes.ListOpts{Metadata: map[string]string{"tier": "gold"}})
	legacyProject, legacyProjectErr := listVolumes(volumes.ListOpts{TenantID: "other"})
	_, legacySnapshotSortErr := listSnapshots(snapshots.ListOpts{Sort: "name:asc"})
	storage.Microversion = "3.44"
	metadata, metadataErr := listVolumes(volumes.ListOpts{
		Metadata: map[string]string{"tier": "gold"}, Bootable: &notBootable, Name: "tagged",
	})
	_, projectErr := listVolumes(volumes.ListOpts{TenantID: "other"})
	sortedSnapshots, snapshotErr := listSnapshots(snapshots.ListOpts{Sort: "name:asc", VolumeID: fixtureVolumeID})
	namedBackups, backupErr := listBackups(backups.ListDetailOpts{Sort: "name:desc"})
	storage.Microversion = "3.36"
	_, earlyBackupSortErr := listBackups(backups.ListDetailOpts{Sort: "name:desc"})

	require.NoError(t, legacyMetadataErr)
	assert.Equal(t, []string{tagged.ID}, legacyMetadata)
	require.NoError(t, legacyProjectErr)
	assert.ElementsMatch(t, []string{fixtureVolumeID, tagged.ID}, legacyProject)
	assert.True(t, gophercloud.ResponseCodeIs(legacySnapshotSortErr, http.StatusBadRequest), "%v", legacySnapshotSortErr)
	require.NoError(t, metadataErr)
	assert.Equal(t, []string{tagged.ID}, metadata)
	assert.True(t, gophercloud.ResponseCodeIs(projectErr, http.StatusBadRequest), "%v", projectErr)
	require.NoError(t, snapshotErr)
	assert.Equal(t, []string{snapshotIDs[1], snapshotIDs[0]}, sortedSnapshots)
	require.NoError(t, backupErr)
	assert.Equal(t, []string{backup.ID}, namedBackups)
	assert.True(t, gophercloud.ResponseCodeIs(earlyBackupSortErr, http.StatusBadRequest), "%v", earlyBackupSortErr)
}
