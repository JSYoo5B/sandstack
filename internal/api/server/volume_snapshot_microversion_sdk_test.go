package server_test

import (
	"encoding/json"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/snapshots.py#L23-L37
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L1030-L1044
func TestGophercloudReadsSnapshotUserByMicroversion(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	userID := tokenUserID(t, provider)

	for _, test := range []struct {
		microversion string
		userID       string
	}{
		{microversion: "3.0"},
		{microversion: "3.40"},
		{microversion: "3.41", userID: userID},
		{microversion: "latest", userID: userID},
	} {
		t.Run(test.microversion, func(t *testing.T) {
			storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
				Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
			})
			require.NoError(t, err)
			storage.Microversion = test.microversion
			ctx := t.Context()

			created, err := snapshots.Create(ctx, storage, snapshots.CreateOpts{
				VolumeID: fixtureVolumeID, Name: "versioned-" + test.microversion,
			}).Extract()
			require.NoError(t, err)
			read, err := snapshots.Get(ctx, storage, created.ID).Extract()
			require.NoError(t, err)
			name := "renamed-" + test.microversion
			updated, err := snapshots.Update(ctx, storage, created.ID, snapshots.UpdateOpts{Name: &name}).Extract()
			require.NoError(t, err)
			pages, err := snapshots.ListDetail(storage, nil).AllPages(ctx)
			require.NoError(t, err)
			detailed, err := snapshots.ExtractSnapshots(pages)
			require.NoError(t, err)
			pages, err = snapshots.List(storage, nil).AllPages(ctx)
			require.NoError(t, err)
			summaries, err := snapshots.ExtractSnapshots(pages)
			require.NoError(t, err)

			assert.Equal(t, test.userID, created.UserID)
			assert.Equal(t, test.userID, read.UserID)
			assert.Equal(t, test.userID, updated.UserID)
			require.NotEmpty(t, detailed)
			for _, snapshot := range detailed {
				assert.Equal(t, test.userID, snapshot.UserID, snapshot.ID)
				assert.Empty(t, snapshot.GroupSnapshotID, snapshot.ID)
			}
			require.NotEmpty(t, summaries)
			for _, snapshot := range summaries {
				assert.Empty(t, snapshot.UserID, snapshot.ID)
			}
			assert.Empty(t, read.GroupSnapshotID)
		})
	}
}

// https://github.com/openstack/nova/blob/18898d20148c48b4671dbae0a461d723859380c5/nova/compute/api.py#L3513-L3653
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/snapshots.py#L33-L34
func TestGophercloudReadsNovaSnapshotUserAtMicroversion341(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	userID := tokenUserID(t, authenticate(t, instance))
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
	clients.volume.Microversion = "3.41"

	snapshot, err := snapshots.Get(ctx, clients.volume, mappings[0].SnapshotID).Extract()

	require.NoError(t, err)
	assert.Equal(t, rootID, snapshot.VolumeID)
	assert.Equal(t, userID, snapshot.UserID)
}
