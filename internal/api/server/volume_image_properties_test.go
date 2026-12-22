package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L5398-L5462
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_utils.py#L1149-L1179
func TestVolumeReimageCapturesImagePropertiesWire(t *testing.T) {
	wire, provider, project := newCreateSourcesWire(t)
	imageStore := newReimageImages(t, provider)
	imageID := imageStore.create(images.CreateOpts{Name: "tagged", MinRAM: 64}, []byte("data"),
		map[string]string{"os_distro": "cirros", "image_name": "spoofed"})
	volume := project + "/volumes/" + fixtureVolumeID
	status, _, data := wire.send(http.MethodPost, volume+"/action",
		`{"os-reimage":{"image_id":"`+imageID+`"}}`, wire.auth("3.68"))
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	wire.control(volumeReimageControlPath(fixtureVolumeID, "complete-reimage"))

	metadata, ok := wire.read(volume)["volume_image_metadata"].(map[string]any)

	require.True(t, ok)
	assert.Equal(t, "cirros", metadata["os_distro"])
	assert.Equal(t, "tagged", metadata["image_name"])
	assert.Equal(t, "64", metadata["min_ram"])
	assert.Equal(t, imageID, metadata["image_id"])
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L670-L695
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3640-L3663
func TestGophercloudVolumeBackedCreateImageInheritsVolumeImageProperties(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	imageClient := newReimageImages(t, authenticate(t, instance)).client
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	volumeID := createBootableVolume(t, instance, clients.volume)
	require.NoError(t, volumes.SetImageMetadata(ctx, clients.volume, volumeID, volumes.ImageMetadataOpts{
		Metadata: map[string]string{
			"os_distro": "cirros", "cache_in_nova": "true", "img_signature": "secret",
			"mappings": "[]", "disk_format": "qcow2", "min_ram": "32",
		},
	}).ExtractErr())
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "db", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume,
			UUID: volumeID, BootIndex: 0,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")

	imageID, err := servers.CreateImage(ctx, clients.compute, created.ID,
		servers.CreateImageOpts{Name: "copy"}).ExtractImageID()
	require.NoError(t, err)
	image, err := images.Get(ctx, imageClient, imageID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "cirros", image.Properties["os_distro"])
	assert.Equal(t, 32, image.MinRAMMegabytes)
	for _, key := range []string{"cache_in_nova", "img_signature", "mappings", "image_name", "checksum", "size"} {
		assert.NotContains(t, image.Properties, key)
	}
	assert.NotEqual(t, "qcow2", image.DiskFormat)
}
