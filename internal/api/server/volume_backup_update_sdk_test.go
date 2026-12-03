package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

type backupUpdateEnvelope backups.UpdateOpts

func (opts backupUpdateEnvelope) ToBackupUpdateMap() (map[string]any, error) {
	return gophercloud.BuildRequestBody(backups.UpdateOpts(opts), "backup")
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/backups.py#L37-L61
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/backups.py#L145-L202
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/backups.py#L59-L78
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/backups.py#L24-L40
func TestGophercloudUpdatesBackupAndKeepsMetadata(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	storage.Microversion = "3.43"
	created, err := backups.Create(ctx, storage, backups.CreateOpts{
		VolumeID: fixtureVolumeID, Name: "nightly", Metadata: map[string]string{"tier": "gold"},
	}).Extract()
	require.NoError(t, err)
	shown, err := backups.Get(ctx, storage, created.ID).Extract()
	require.NoError(t, err)

	require.NotNil(t, shown.Metadata)
	assert.Equal(t, map[string]string{"tier": "gold"}, *shown.Metadata)

	name, description := "weekly", "  rotated  "
	unwrappedErr := backups.Update(ctx, storage, created.ID, backups.UpdateOpts{Name: &name}).Err
	updated, err := backups.Update(ctx, storage, created.ID, backupUpdateEnvelope{
		Name: &name, Description: &description, Metadata: map[string]string{"tier": "silver", "owner": "ops"},
	}).Extract()
	require.NoError(t, err)
	reread, err := backups.Get(ctx, storage, created.ID).Extract()
	require.NoError(t, err)
	pages, err := backups.ListDetail(storage, backups.ListDetailOpts{}).AllPages(ctx)
	require.NoError(t, err)
	detailed, err := backups.ExtractBackups(pages)
	require.NoError(t, err)

	assert.True(t, gophercloud.ResponseCodeIs(unwrappedErr, http.StatusBadRequest), "%v", unwrappedErr)
	assert.Equal(t, created.ID, updated.ID)
	assert.Equal(t, "weekly", updated.Name)
	assert.Equal(t, "creating", reread.Status)
	assert.Equal(t, "weekly", reread.Name)
	assert.Equal(t, "rotated", reread.Description)
	require.NotNil(t, reread.Metadata)
	assert.Equal(t, map[string]string{"tier": "silver", "owner": "ops"}, *reread.Metadata)
	require.Len(t, detailed, 1)
	require.NotNil(t, detailed[0].Metadata)
	assert.Equal(t, *reread.Metadata, *detailed[0].Metadata)

	storage.Microversion = "3.42"
	older, err := backups.Get(ctx, storage, created.ID).Extract()
	require.NoError(t, err)
	_, metadataErr := backups.Update(ctx, storage, created.ID, backupUpdateEnvelope{
		Metadata: map[string]string{"tier": "bronze"},
	}).Extract()
	storage.Microversion = "3.8"
	_, unsupportedErr := backups.Update(ctx, storage, created.ID, backupUpdateEnvelope{Name: &name}).Extract()

	assert.Nil(t, older.Metadata)
	assert.True(t, gophercloud.ResponseCodeIs(metadataErr, http.StatusBadRequest), "%v", metadataErr)
	assert.True(t, gophercloud.ResponseCodeIs(unsupportedErr, http.StatusNotFound), "%v", unsupportedErr)
}
