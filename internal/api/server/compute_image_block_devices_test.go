package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L954-L1067
func TestGophercloudBootsFromVolumeBackedSnapshotImage(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	imageClient, err := openstack.NewImageV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	rootID := createBootableVolume(t, instance, clients.volume)
	dataID := createBootableVolume(t, instance, clients.volume)
	disk, swap, ephemeral := 1, 16, 2
	_, err = flavors.Create(ctx, adminComputeClient(t, instance, "2.55"), flavors.CreateOpts{
		ID: "local", Name: "local", RAM: 512, VCPUs: 1, Disk: &disk, Swap: &swap, Ephemeral: &ephemeral,
	}).Extract()
	require.NoError(t, err)
	source, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "source", FlavorRef: "local",
		BlockDevice: []servers.BlockDevice{
			{SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: rootID, BootIndex: 0},
			{SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: dataID, BootIndex: -1},
		},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, source.ID, "ACTIVE")
	imageID, err := servers.CreateImage(ctx, clients.compute, source.ID, servers.CreateImageOpts{Name: "bfv"}).
		ExtractImageID()
	require.NoError(t, err)
	image, err := images.Get(ctx, imageClient, imageID).Extract()
	require.NoError(t, err)
	var mappings []map[string]any
	require.NoError(t, json.Unmarshal([]byte(image.Properties["block_device_mapping"].(string)), &mappings))
	require.Len(t, mappings, 4)
	assert.Equal(t, "/dev/vdb", mappings[0]["device_name"])
	assert.Nil(t, mappings[0]["guest_format"])
	assert.EqualValues(t, 2, mappings[0]["volume_size"])
	assert.Equal(t, "swap", mappings[1]["guest_format"])
	assert.EqualValues(t, 16, mappings[1]["volume_size"])
	for _, mapping := range mappings[2:] {
		status, _, body := request(t, instance, http.MethodPut,
			snapshotControlPath(mapping["snapshot_id"].(string), "complete-create"), "",
			map[string]string{"X-SandStack-Admin-Token": adminToken})
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}

	for name, opts := range map[string]servers.CreateOpts{
		"image reference": {Name: "from-image", FlavorRef: "local", ImageRef: imageID},
		"image to volume": {Name: "to-volume", FlavorRef: "local", BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceImage, DestinationType: servers.DestinationVolume, UUID: imageID,
			VolumeSize: 1, BootIndex: 0,
		}}},
	} {
		t.Run(name, func(t *testing.T) {
			created, err := servers.Create(ctx, clients.compute, opts, nil).Extract()

			require.NoError(t, err)
			waitForServer(t, clients.compute, created.ID, "ACTIVE")
			devices := serverDevices(t, clients.compute, created.ID)
			assert.Len(t, devices, 2)
			assert.Contains(t, devices, "/dev/vda")
			assert.Contains(t, devices, "/dev/vdd")
			require.NoError(t, servers.Delete(ctx, clients.compute, created.ID).ExtractErr())
			for _, volumeID := range devices {
				require.NoError(t, volumes.Delete(ctx, clients.volume, volumeID, nil).ExtractErr())
			}
		})
	}

	status, _, body := request(t, instance, http.MethodPost, computePath+"/servers",
		`{"server":{"name":"small","flavorRef":"1","imageRef":"`+imageID+`"}}`, auth)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, string(body), "Ephemeral disks requested are larger than the instance type allows.")

	overrideID := createBootableVolume(t, instance, clients.volume)
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "override", FlavorRef: "local", ImageRef: imageID,
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: overrideID,
			BootIndex: -1,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	assert.Len(t, serverDevices(t, clients.compute, created.ID), 3)

	replacementID := createBootableVolume(t, instance, clients.volume)
	status, _, body = request(t, instance, http.MethodPost, computePath+"/servers",
		`{"server":{"name":"replace","flavorRef":"local","imageRef":"`+imageID+`","block_device_mapping_v2":[`+
			`{"source_type":"volume","destination_type":"volume","uuid":"`+replacementID+
			`","boot_index":-1,"device_name":"vdd"}]}}`, auth)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var replaced struct {
		Server struct {
			ID string `json:"id"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &replaced))
	waitForServer(t, clients.compute, replaced.Server.ID, "ACTIVE")
	devices := serverDevices(t, clients.compute, replaced.Server.ID)
	assert.Len(t, devices, 2)
	assert.Equal(t, replacementID, devices["/dev/vdd"])
}

func TestNovaImageBlockDevicePropertiesWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	imageClient, err := openstack.NewImageV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	prepareBootNetwork(t, clients.network)
	disk, ephemeral := 1, 2
	_, err = flavors.Create(t.Context(), adminComputeClient(t, instance, "2.55"), flavors.CreateOpts{
		ID: "local", Name: "local", RAM: 512, VCPUs: 1, Disk: &disk, Ephemeral: &ephemeral,
	}).Extract()
	require.NoError(t, err)

	for name, test := range map[string]struct {
		properties map[string]string
		status     int
		message    string
	}{
		"two ephemeral mappings": {
			properties: map[string]string{"mappings": `[{"virtual":"ephemeral0","device":"vdb"},` +
				`{"virtual":"ephemeral1","device":"vdc"}]`},
			status: http.StatusBadRequest, message: "Ephemeral disks requested are larger",
		},
		"mapping overridden by device name": {
			properties: map[string]string{
				"mappings": `[{"virtual":"ephemeral0","device":"vdb"}]`, "bdm_v2": "True",
				"block_device_mapping": `[{"source_type":"blank","destination_type":"local",` +
					`"device_name":"/dev/vdb","boot_index":-1,"volume_size":2}]`,
			},
			status: http.StatusAccepted,
		},
		"unknown field": {
			properties: map[string]string{"bdm_v2": "True", "block_device_mapping": `[{"bogus":1}]`},
			status:     http.StatusBadRequest, message: "Block Device Mapping is Invalid: Following fields are invalid: bogus",
		},
		"missing source type": {
			properties: map[string]string{"bdm_v2": "True", "block_device_mapping": `[{"boot_index":0}]`},
			status:     http.StatusBadRequest, message: "Block Device Mapping is Invalid: Some required fields are missing",
		},
		"invalid legacy device name": {
			properties: map[string]string{
				"block_device_mapping": `[{"volume_id":"missing","device_name":"v da"}]`,
			},
			status: http.StatusBadRequest, message: "Block Device Mapping is Invalid: Device name contains spaces.",
		},
		"invalid destination type": {
			properties: map[string]string{"bdm_v2": "True", "block_device_mapping": `[{"source_type":"volume",` +
				`"destination_type":"tape","boot_index":-1}]`},
			status: http.StatusInternalServerError,
		},
		"unmapped entry without a source": {
			properties: map[string]string{
				"bdm_v2": "True", "block_device_mapping": `[{"source_type":"volume","boot_index":-1}]`,
			},
			status: http.StatusAccepted,
		},
		"unknown snapshot": {
			properties: map[string]string{"bdm_v2": "True", "block_device_mapping": `[{"source_type":"snapshot",` +
				`"destination_type":"volume","snapshot_id":"missing","boot_index":0}]`},
			status: http.StatusBadRequest, message: "Block Device Mapping is Invalid: failed to get snapshot missing.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			image, err := images.Create(t.Context(), imageClient, images.CreateOpts{
				Name: name, ContainerFormat: "bare", DiskFormat: "raw",
			}).Extract()
			require.NoError(t, err)
			var updates images.UpdateOpts
			for key, value := range test.properties {
				updates = append(updates, images.UpdateImageProperty{Op: images.AddOp, Name: key, Value: value})
			}
			for _, update := range updates {
				_, err = images.Update(t.Context(), imageClient, image.ID, images.UpdateOpts{update}).Extract()
				require.NoError(t, err)
			}
			require.NoError(t, imagedata.Upload(t.Context(), imageClient, image.ID, strings.NewReader("x")).ExtractErr())

			status, _, body := request(t, instance, http.MethodPost, computePath+"/servers",
				`{"server":{"name":"web","flavorRef":"local","imageRef":"`+image.ID+`"}}`, auth)

			assert.Equal(t, test.status, status, "%s", body)
			assert.Contains(t, string(body), test.message)
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/block_device.py#L875-L908
func TestNovaImageBlockDevicesWithoutSourceWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	imageClient, err := openstack.NewImageV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	prepareBootNetwork(t, clients.network)

	for name, test := range map[string]struct {
		entry  string
		status string
		disks  int
	}{
		"volume": {
			entry:  `{"source_type":"volume","destination_type":"volume","boot_index":-1}`,
			status: "ERROR",
		},
		"snapshot root": {
			entry:  `{"source_type":"snapshot","destination_type":"volume","boot_index":0,"volume_size":1}`,
			status: "ERROR",
		},
		"image without a size": {
			entry:  `{"source_type":"image","destination_type":"volume","boot_index":-1}`,
			status: "ERROR",
		},
		"image with a size": {
			entry:  `{"source_type":"image","destination_type":"volume","boot_index":-1,"volume_size":1}`,
			status: "ACTIVE", disks: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			image, err := images.Create(t.Context(), imageClient, images.CreateOpts{
				Name: name, ContainerFormat: "bare", DiskFormat: "raw",
				Properties: map[string]string{"bdm_v2": "True", "block_device_mapping": "[" + test.entry + "]"},
			}).Extract()
			require.NoError(t, err)
			require.NoError(t, imagedata.Upload(t.Context(), imageClient, image.ID, strings.NewReader("x")).ExtractErr())

			status, _, body := request(t, instance, http.MethodPost, computePath+"/servers",
				`{"server":{"name":"web","flavorRef":"1","imageRef":"`+image.ID+`"}}`, auth)

			require.Equal(t, http.StatusAccepted, status, "%s", body)
			var created struct {
				Server struct {
					ID string `json:"id"`
				} `json:"server"`
			}
			require.NoError(t, json.Unmarshal(body, &created))
			waitForServer(t, clients.compute, created.Server.ID, test.status)
			assert.Len(t, serverDevices(t, clients.compute, created.Server.ID), test.disks)
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1018-L1028
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1163-L1165
func TestNovaRootDeviceNameOfImageWire(t *testing.T) {
	for name, properties := range map[string]map[string]string{
		"bare property":   {"root_device_name": "vdb"},
		"full property":   {"root_device_name": "/dev/vdb"},
		"mappings entry":  {"mappings": `[{"virtual":"root","device":"vdb"}]`},
		"default ignored": {"root_device_name": "vda"},
	} {
		t.Run(name, func(t *testing.T) {
			instance := startServer(t, "")
			clients := newBootClients(t, instance)
			provider := authenticate(t, instance)
			auth := map[string]string{"X-Auth-Token": provider.Token()}
			imageClient, err := openstack.NewImageV2(provider, gophercloud.EndpointOpts{
				Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
			})
			require.NoError(t, err)
			prepareBootNetwork(t, clients.network)
			image, err := images.Create(t.Context(), imageClient, images.CreateOpts{
				Name: "rooted", ContainerFormat: "bare", DiskFormat: "raw", Properties: properties,
			}).Extract()
			require.NoError(t, err)
			require.NoError(t, imagedata.Upload(t.Context(), imageClient, image.ID, strings.NewReader("x")).ExtractErr())
			device := "vdb"
			if name == "default ignored" {
				device = "vda"
			}

			status, _, body := request(t, instance, http.MethodPost, computePath+"/servers",
				`{"server":{"name":"web","flavorRef":"1","imageRef":"`+image.ID+`","block_device_mapping_v2":[`+
					`{"source_type":"image","uuid":"`+image.ID+`","destination_type":"local","boot_index":0},`+
					`{"source_type":"blank","destination_type":"volume","volume_size":1,"device_name":"`+
					device+`"}]}}`, auth)

			require.Equal(t, http.StatusAccepted, status, "%s", body)
			var created struct {
				Server struct {
					ID string `json:"id"`
				} `json:"server"`
			}
			require.NoError(t, json.Unmarshal(body, &created))
			waitForServer(t, clients.compute, created.Server.ID, "ACTIVE")
		})
	}
}
