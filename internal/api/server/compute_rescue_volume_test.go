package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/rescue.py#L62-L67
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5065-L5087
func TestNovaRescueVolumeBackedServerFromMicroversion287(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	imageClient, err := openstack.NewImageV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	rescueImage, err := images.Create(ctx, imageClient, images.CreateOpts{Name: "rescue"}).Extract()
	require.NoError(t, err)
	for name, value := range map[string]string{"hw_rescue_bus": "virtio", "hw_rescue_device": "disk"} {
		_, err = images.Update(ctx, imageClient, rescueImage.ID, images.UpdateOpts{
			images.UpdateImageProperty{Op: images.AddOp, Name: name, Value: value},
		}).Extract()
		require.NoError(t, err)
	}
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "db", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume,
			UUID: createBootableVolume(t, instance, clients.volume), BootIndex: 0,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	rescue := func(version, imageID string) error {
		clients.compute.Microversion = version
		return servers.Rescue(ctx, clients.compute, created.ID, servers.RescueOpts{RescueImageRef: imageID}).Err
	}

	olderErr := rescue("2.86", rescueImage.ID)
	plainImageErr := rescue("2.87", fixtureImageID)
	noImageErr := rescue("2.87", "")

	for _, rejected := range []error{olderErr, plainImageErr, noImageErr} {
		assert.True(t, gophercloud.ResponseCodeIs(rejected, http.StatusBadRequest), "%v", rejected)
		assert.ErrorContains(t, rejected, "Cannot rescue a volume-backed instance")
	}

	require.NoError(t, rescue("2.87", rescueImage.ID))

	waitForServer(t, clients.compute, created.ID, "RESCUE")
	require.NoError(t, servers.Unrescue(ctx, clients.compute, created.ID).ExtractErr())
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L670-L695
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5062-L5087
func TestNovaRescueReadsVolumeImageProperties(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	volumeID := createBootableVolume(t, instance, clients.volume)
	require.NoError(t, volumes.SetImageMetadata(ctx, clients.volume, volumeID, volumes.ImageMetadataOpts{
		Metadata: map[string]string{"hw_rescue_bus": "virtio", "hw_rescue_device": "disk"},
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
	clients.compute.Microversion = "2.87"

	err = servers.Rescue(ctx, clients.compute, created.ID, servers.RescueOpts{}).Err

	require.NoError(t, err)
}
