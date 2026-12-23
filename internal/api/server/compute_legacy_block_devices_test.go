package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L305-L344
func TestNovaLegacyBlockDeviceMappingWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	imageClient, err := openstack.NewImageV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	prepareBootNetwork(t, clients.network)
	rootID := createBootableVolume(t, instance, clients.volume)
	dataID := createBootableVolume(t, instance, clients.volume)
	snapshotID := createVolumeSnapshot(
		t, instance, clients.volume, createBootableVolume(t, instance, clients.volume))
	create := func(fields string) (int, []byte) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPost, computePath+"/servers",
			`{"server":{"name":"web","flavorRef":"1",`+fields+`}}`, auth)
		return status, body
	}
	boot := func(fields string) map[string]string {
		t.Helper()
		status, body := create(fields)
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		var created struct {
			Server struct {
				ID string `json:"id"`
			} `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &created))
		waitForServer(t, clients.compute, created.Server.ID, "ACTIVE")
		return serverDevices(t, clients.compute, created.Server.ID)
	}

	for _, test := range []struct {
		fields  string
		message string
	}{
		{
			`"block_device_mapping":[{"volume_id":"` + rootID + `","device_name":"vda"}],` +
				`"block_device_mapping_v2":[{"source_type":"blank","destination_type":"volume","volume_size":1}]`,
			"Using different block_device_mapping syntaxes is not allowed in the same request.",
		},
		{
			`"block_device_mapping":[{"device_name":"vda"}]`,
			"Block Device Mapping is Invalid: Unrecognized legacy format.",
		},
		{
			`"block_device_mapping":[{"volume_id":"` + rootID + `","device_name":"vdb"}]`,
			"Boot sequence for the instance",
		},
		{
			`"block_device_mapping":[{"volume_id":"` + rootID + `","boot_index":0}]`,
			"Additional properties are not allowed ('boot_index' was unexpected)",
		},
	} {
		status, body := create(test.fields)

		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		assert.Contains(t, string(body), test.message)
	}

	devices := boot(`"block_device_mapping":[{"volume_id":"` + rootID + `","device_name":"/dev/vda"},` +
		`{"volume_id":"` + dataID + `","device_name":"vdb","delete_on_termination":"yes"}]`)
	assert.Equal(t, map[string]string{"/dev/vda": rootID, "/dev/vdb": dataID}, devices)

	devices = boot(`"imageRef":"` + fixtureImageID + `","block_device_mapping":[{"snapshot_id":"` + snapshotID +
		`","device_name":"vdb"}]`)
	assert.Len(t, devices, 1)
	assert.Contains(t, devices, "/dev/vdb")

	image, err := images.Create(t.Context(), imageClient, images.CreateOpts{
		Name: "legacy", ContainerFormat: "bare", DiskFormat: "raw",
	}).Extract()
	require.NoError(t, err)
	_, err = images.Update(t.Context(), imageClient, image.ID, images.UpdateOpts{images.UpdateImageProperty{
		Op: images.AddOp, Name: "block_device_mapping",
		Value: `[{"snapshot_id":"` + snapshotID + `","device_name":"vda","volume_size":1}]`,
	}}).Extract()
	require.NoError(t, err)
	require.NoError(t, imagedata.Upload(t.Context(), imageClient, image.ID, strings.NewReader("x")).ExtractErr())

	devices = boot(`"imageRef":"` + image.ID + `"`)
	assert.Len(t, devices, 1)
	assert.Contains(t, devices, "/dev/vda")

	devices = boot(`"block_device_mapping":[{"snapshot_id":"` + snapshotID + `","device_name":"vda"}]`)
	assert.Len(t, devices, 1)
	assert.Contains(t, devices, "/dev/vda")
}
