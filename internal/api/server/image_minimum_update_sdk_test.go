package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudUpdatesImageMinimumsUsedByCinder(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	ownFixtureImage(t, instance)
	hideFixtureImage(t, instance)
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client := imageClients(t, provider)[0]
	foreign := imageClients(t, second)[0]
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	baseline, err := images.Get(t.Context(), client, fixtureImageID).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/image/images/"+fixtureImageID+"/unavailable-detail", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	update := func(operation images.Patch, disk, ram int) *images.Image {
		t.Helper()
		current, err := images.Update(t.Context(), client, fixtureImageID, images.UpdateOpts{operation}).Extract()
		require.NoError(t, err)
		want := *baseline
		want.MinDiskGigabytes, want.MinRAMMegabytes, want.UpdatedAt = disk, ram, current.UpdatedAt
		assert.Equal(t, &want, current)
		pages, err := images.List(client, images.ListOpts{ID: fixtureImageID}).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := images.ExtractImages(pages)
		require.NoError(t, err)
		assert.Equal(t, []images.Image{*current}, listed)
		return current
	}
	update(images.ReplaceImageMinDisk{NewMinDisk: 2}, 2, baseline.MinRAMMegabytes)
	update(images.ReplaceImageMinRam{NewMinRam: 4096}, 2, 4096)
	_, err = images.Update(t.Context(), foreign, fixtureImageID, images.UpdateOpts{
		images.ReplaceImageMinDisk{NewMinDisk: 0},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = volumes.Create(t.Context(), storage, volumes.CreateOpts{
		Name: "minimum image choice", Size: 1, ImageID: fixtureImageID,
	}, nil).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	pages, err := volumes.List(storage, volumes.ListOpts{Name: "minimum image choice"}).AllPages(t.Context())
	require.NoError(t, err)
	rejected, err := volumes.ExtractVolumes(pages)
	require.NoError(t, err)
	assert.Empty(t, rejected)

	update(images.ReplaceImageMinDisk{NewMinDisk: 0}, 0, 4096)
	current := update(images.ReplaceImageMinRam{NewMinRam: 0}, 0, 0)
	created, err := volumes.Create(t.Context(), storage, volumes.CreateOpts{
		Name: "minimum image choice", Size: 1, ImageID: fixtureImageID,
	}, nil).Extract()
	require.NoError(t, err)
	assert.Equal(t, "creating", created.Status)
	status, _, body = request(t, instance, http.MethodPut, volumeCompleteCreatePath(created.ID), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	available, err := volumes.Get(t.Context(), storage, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", available.Status)
	assert.Equal(t, "true", available.Bootable)
	assert.Equal(t, fixtureImageID, available.VolumeImageMetadata["image_id"])
	assert.Equal(t, baseline.Name, available.VolumeImageMetadata["image_name"])
	assert.Equal(t, baseline.Checksum, available.VolumeImageMetadata["checksum"])
	assert.Equal(t, baseline.DiskFormat, available.VolumeImageMetadata["disk_format"])
	assert.Equal(t, baseline.ContainerFormat, available.VolumeImageMetadata["container_format"])

	// PATCH, list, and Cinder's internal image lookup leave the detail outage pending.
	_, err = images.Get(t.Context(), client, fixtureImageID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := images.Get(t.Context(), client, fixtureImageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, current, recovered)
}
