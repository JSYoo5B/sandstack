package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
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

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5041-L5087
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L442
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/tests/functional/test_server_rescue.py#L73-L168
func TestNovaRescueVolumeBackedServerChecksWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	stable := createRescueImage(t, clients.compute.ProviderClient, "hw_rescue_bus", "hw_rescue_device")
	busOnly := createRescueImage(t, clients.compute.ProviderClient, "hw_rescue_bus")
	deviceOnly := createRescueImage(t, clients.compute.ProviderClient, "hw_rescue_device")
	missing := "00000000-0000-4000-8000-0000000000ff"
	rootID := createBootableVolume(t, instance, clients.volume)
	serverID := bootVolumeServer(t, clients.compute, rootID)
	rescue := func(version, imageID string) (int, http.Header, []byte) {
		return computeVersionCall(t, instance, token, version, http.MethodPost, "/servers/"+serverID+"/action",
			`{"rescue":{"adminPass":"chosen","rescue_image_ref":"`+imageID+`"}}`)
	}
	refuse := func(version, imageID string, code int, kind, message string) {
		t.Helper()
		status, headers, body := rescue(version, imageID)
		requireNovaFault(t, code, kind, status, headers, body)
		var faults map[string]struct {
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(body, &faults))
		assert.Equal(t, message, faults[kind].Message)
	}
	unsupportedImage := "Requested rescue image '" + missing + "' is not supported"
	volumeBacked := "Instance " + serverID + " cannot be rescued: Cannot rescue a volume-backed instance"

	refuse("2.86", stable, http.StatusBadRequest, "badRequest", volumeBacked)
	refuse("2.87", busOnly, http.StatusBadRequest, "badRequest", volumeBacked)
	refuse("2.87", deviceOnly, http.StatusBadRequest, "badRequest", volumeBacked)

	require.NoError(t, volumes.BeginDetaching(t.Context(), clients.volume, rootID).ExtractErr())
	refuse("2.87", missing, http.StatusBadRequest, "badRequest", unsupportedImage)
	for _, version := range []string{"2.86", "2.87"} {
		refuse(version, busOnly, http.StatusConflict, "conflictingRequest",
			"Invalid volume: volume '"+rootID+"' status must be 'in-use'. Currently in 'detaching' status")
	}
	require.NoError(t, rollDetaching(t, clients.volume, rootID))

	for _, version := range []string{"2.87", "2.104"} {
		status, headers, body := rescue(version, stable)

		require.Equal(t, http.StatusOK, status, "%s", body)
		requireComputeVersion(t, version, headers)
		assert.JSONEq(t, `{"adminPass":"chosen"}`, string(body))
		waitForServer(t, clients.compute, serverID, "RESCUE")
		status, _, body = computeVersionCall(t, instance, token, version, http.MethodPost,
			"/servers/"+serverID+"/action", `{"unrescue":null}`)
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		assert.Empty(t, body)
		waitForServer(t, clients.compute, serverID, "ACTIVE")
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4890-L4973
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5452-L5462
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/volume_attachments.py#L426-L440
func TestNovaRescueKeepsVolumeAttachments(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	rescueImage := createRescueImage(t, clients.compute.ProviderClient, "hw_rescue_bus", "hw_rescue_device")
	rootID := createBootableVolume(t, instance, clients.volume)
	dataID := createDataVolume(t, instance, clients.volume, "data")
	serverID := bootVolumeServer(t, clients.compute, rootID)
	clients.compute.Microversion = "2.89"
	_, err := volumeattach.Create(ctx, clients.compute, serverID, volumeattach.CreateOpts{VolumeID: dataID}).Extract()
	require.NoError(t, err)
	attachments := func() string {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, clients.compute.ProviderClient.Token(), "2.89",
			http.MethodGet, "/servers/"+serverID+"/os-volume_attachments", "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		return string(body)
	}
	requireInUse := func() {
		t.Helper()
		for _, volumeID := range []string{rootID, dataID} {
			volume, err := volumes.Get(ctx, clients.volume, volumeID).Extract()
			require.NoError(t, err)
			assert.Equal(t, "in-use", volume.Status)
			require.Len(t, volume.Attachments, 1)
			assert.Equal(t, serverID, volume.Attachments[0].ServerID)
		}
	}
	before := attachments()

	rescueErr := servers.Rescue(ctx, clients.compute, serverID, servers.RescueOpts{RescueImageRef: rescueImage}).Err

	require.NoError(t, rescueErr)
	waitForServer(t, clients.compute, serverID, "RESCUE")
	assert.JSONEq(t, before, attachments())
	requireInUse()
	detachErr := volumeattach.Delete(ctx, clients.compute, serverID, dataID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(detachErr, http.StatusConflict), "%v", detachErr)

	require.NoError(t, servers.Unrescue(ctx, clients.compute, serverID).ExtractErr())

	waitForServer(t, clients.compute, serverID, "ACTIVE")
	assert.JSONEq(t, before, attachments())
	requireInUse()
	require.NoError(t, volumeattach.Delete(ctx, clients.compute, serverID, dataID).ExtractErr())
}

func bootVolumeServer(t *testing.T, client *gophercloud.ServiceClient, volumeID string) string {
	t.Helper()
	created, err := servers.Create(t.Context(), client, servers.CreateOpts{
		Name: "db", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume,
			UUID: volumeID, BootIndex: 0,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, client, created.ID, "ACTIVE")
	return created.ID
}

func createRescueImage(t *testing.T, provider *gophercloud.ProviderClient, properties ...string) string {
	t.Helper()
	client, err := openstack.NewImageV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	values := map[string]string{"hw_rescue_bus": "virtio", "hw_rescue_device": "disk"}
	opts := images.CreateOpts{Name: "rescue", Properties: map[string]string{}}
	for _, name := range properties {
		opts.Properties[name] = values[name]
	}
	image, err := images.Create(t.Context(), client, opts).Extract()
	require.NoError(t, err)
	return image.ID
}
