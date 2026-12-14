package server_test

import (
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/transfers"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volume_transfer.py#L34-L69
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/views/transfers.py#L100-L113
func TestGophercloudPagesTransfersAt359(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client := microversionVolumeClient(t, provider, "3.59")
	var created []string
	for range 3 {
		transfer, err := transfers.Create(t.Context(), client, transfers.CreateOpts{
			VolumeID: availableSDKVolume(t, instance, client),
		}).Extract()
		require.NoError(t, err)
		created = append(created, transfer.ID)
	}

	pages, err := transfers.List(client, transfers.ListOpts{Limit: 1}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := transfers.ExtractTransfers(pages)
	require.NoError(t, err)

	require.Len(t, listed, 3)
	assert.Equal(t, []string{created[2], created[1], created[0]},
		[]string{listed[0].ID, listed[1].ID, listed[2].ID})
	assert.False(t, listed[0].CreatedAt.IsZero())
	assert.Equal(t, time.Time{}, listed[1].CreatedAt)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/snapshots.py#L183-L233
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/views/snapshots.py#L24-L37
func TestGophercloudSnapshotsInUseVolumeWithoutForceAt366(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	attachFixtureVolumeToServer(t, provider)
	client := microversionVolumeClient(t, provider, "3.66")
	volume, err := volumes.Get(t.Context(), client, fixtureVolumeID).Extract()
	require.NoError(t, err)
	require.Equal(t, "in-use", volume.Status)

	created, err := snapshots.Create(t.Context(), client, snapshots.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)
	shown, err := snapshots.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "creating", shown.Status)
	assert.Equal(t, fixtureVolumeID, shown.VolumeID)
	assert.True(t, shown.ConsumesQuota)
}
