package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L282-L323
func TestGophercloudCreatesVolumeFromImageName(t *testing.T) {
	instance := startServer(t, "")
	storage, err := openstack.NewBlockStorageV3(authenticate(t, instance), gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)

	created, err := volumes.Create(t.Context(), storage, volumes.CreateOpts{Size: 1, ImageID: "fixture-image"}, nil).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(created.ID), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	available, err := volumes.Get(t.Context(), storage, created.ID).Extract()
	require.NoError(t, err)
	_, missing := volumes.Create(t.Context(), storage, volumes.CreateOpts{Size: 1, ImageID: "absent"}, nil).Extract()

	assert.Equal(t, fixtureImageID, available.VolumeImageMetadata["image_id"])
	assert.True(t, gophercloud.ResponseCodeIs(missing, http.StatusBadRequest), "%v", missing)
}
