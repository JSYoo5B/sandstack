package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_actions.py#L371-L391
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L5398-L5436
func TestGophercloudReimagesVolumeAt368(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	imageID := newReimageImages(t, provider).create(images.CreateOpts{Name: "gophercloud"}, []byte("data"), nil)
	earlier := microversionVolumeClient(t, provider, "3.67")
	client := microversionVolumeClient(t, provider, "3.68")

	err := volumes.ReImage(t.Context(), earlier, fixtureVolumeID, volumes.ReImageOpts{ImageID: imageID}).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	require.NoError(t, volumes.ReImage(t.Context(), client, fixtureVolumeID,
		volumes.ReImageOpts{ImageID: imageID}).ExtractErr())
	downloading, err := volumes.Get(t.Context(), client, fixtureVolumeID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		volumeReimageControlPath(fixtureVolumeID, "complete-reimage"), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	restored, err := volumes.Get(t.Context(), client, fixtureVolumeID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "downloading", downloading.Status)
	assert.Equal(t, "available", restored.Status)
	assert.Equal(t, "true", restored.Bootable)
	assert.Equal(t, imageID, restored.VolumeImageMetadata["image_id"])
}
