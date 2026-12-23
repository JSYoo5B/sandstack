package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func serverDevices(t *testing.T, client *gophercloud.ServiceClient, serverID string) map[string]string {
	t.Helper()
	pages, err := volumeattach.List(client, serverID).AllPages(t.Context())
	require.NoError(t, err)
	attachments, err := volumeattach.ExtractVolumeAttachments(pages)
	require.NoError(t, err)
	devices := map[string]string{}
	for _, attachment := range attachments {
		devices[attachment.Device] = attachment.VolumeID
	}
	return devices
}

func createVolumeSnapshot(
	t *testing.T, instance *httptest.Server, client *gophercloud.ServiceClient, volumeID string,
) string {
	t.Helper()
	snapshot, err := snapshots.Create(t.Context(), client, snapshots.CreateOpts{VolumeID: volumeID}).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut, snapshotControlPath(snapshot.ID, "complete-create"), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	return snapshot.ID
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/block_device.py#L870-L933
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/block_device.py#L963-L971
func TestGophercloudBootsImageServerWithDataVolumes(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	existingID := createBootableVolume(t, instance, clients.volume)
	snapshotID := createVolumeSnapshot(
		t, instance, clients.volume, createBootableVolume(t, instance, clients.volume))

	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "web", FlavorRef: "1", ImageRef: fixtureImageID,
		BlockDevice: []servers.BlockDevice{
			{
				SourceType: servers.SourceImage, DestinationType: servers.DestinationLocal, UUID: fixtureImageID,
				BootIndex: 0, DeleteOnTermination: true,
			},
			{
				SourceType: servers.SourceBlank, DestinationType: servers.DestinationVolume, VolumeSize: 1,
				BootIndex: -1, DeleteOnTermination: true,
			},
			{
				SourceType: servers.SourceSnapshot, DestinationType: servers.DestinationVolume, UUID: snapshotID,
				BootIndex: -1,
			},
			{
				SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: existingID,
				BootIndex: -1,
			},
		},
	}, nil).Extract()

	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	server, err := servers.Get(ctx, clients.compute, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, fixtureImageID, server.Image["id"])
	devices := serverDevices(t, clients.compute, created.ID)
	require.Len(t, devices, 3)
	assert.Equal(t, existingID, devices["/dev/vdb"])
	fromSnapshot, err := volumes.Get(ctx, clients.volume, devices["/dev/vdc"]).Extract()
	require.NoError(t, err)
	assert.Equal(t, snapshotID, fromSnapshot.SnapshotID)
	assert.Equal(t, "in-use", fromSnapshot.Status)
	blank, err := volumes.Get(ctx, clients.volume, devices["/dev/vdd"]).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.ID+"-blank-vol", blank.Name)
	assert.Equal(t, "in-use", blank.Status)

	require.NoError(t, servers.Delete(ctx, clients.compute, created.ID).ExtractErr())

	_, err = volumes.Get(ctx, clients.volume, blank.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	for _, id := range []string{existingID, fromSnapshot.ID} {
		volume, err := volumes.Get(ctx, clients.volume, id).Extract()
		require.NoError(t, err)
		assert.Equal(t, "available", volume.Status)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L615-L667
func TestGophercloudBootsServerFromSnapshotWithImageDataVolume(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	snapshotID := createVolumeSnapshot(
		t, instance, clients.volume, createBootableVolume(t, instance, clients.volume))

	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "web", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{
			{
				SourceType: servers.SourceSnapshot, DestinationType: servers.DestinationVolume, UUID: snapshotID,
				BootIndex: 0, DeleteOnTermination: true,
			},
			{
				SourceType: servers.SourceImage, DestinationType: servers.DestinationVolume, UUID: fixtureImageID,
				VolumeSize: 2, BootIndex: 1, DeleteOnTermination: true,
			},
		},
	}, nil).Extract()

	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	devices := serverDevices(t, clients.compute, created.ID)
	require.Len(t, devices, 2)
	root, err := volumes.Get(ctx, clients.volume, devices["/dev/vda"]).Extract()
	require.NoError(t, err)
	assert.Equal(t, snapshotID, root.SnapshotID)
	assert.Equal(t, "true", root.Bootable)
	data, err := volumes.Get(ctx, clients.volume, devices["/dev/vdb"]).Extract()
	require.NoError(t, err)
	assert.Equal(t, 2, data.Size)
	assert.Equal(t, fixtureImageID, data.VolumeImageMetadata["image_id"])

	require.NoError(t, servers.Delete(ctx, clients.compute, created.ID).ExtractErr())

	for _, id := range []string{root.ID, data.ID} {
		_, err = volumes.Get(ctx, clients.volume, id).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1984-L2074
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L858-L900
func TestNovaDataBlockDeviceRefusalsWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	prepareBootNetwork(t, clients.network)
	volumeID := createBootableVolume(t, instance, clients.volume)
	const missing = "00000000-0000-4000-8000-000000000000"
	local := `{"source_type":"image","destination_type":"local","uuid":"` + fixtureImageID + `","boot_index":0}`
	data := `{"source_type":"volume","destination_type":"volume","uuid":"` + volumeID + `"}`
	create := func(imageRef, devices string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, http.MethodPost, computePath+"/servers",
			`{"server":{"name":"web","flavorRef":"1","imageRef":"`+imageRef+`","block_device_mapping_v2":[`+
				devices+`]}}`, auth)
	}

	for _, test := range []struct {
		imageRef string
		devices  string
		message  string
	}{
		{fixtureImageID, data, "Boot sequence for the instance and image/block device mapping combination"},
		{fixtureImageID, local + `,{"source_type":"blank","destination_type":"volume"}`,
			"Blank volumes (source: 'blank', dest: 'volume') need to have non-zero size"},
		{fixtureImageID, local + `,{"source_type":"snapshot","destination_type":"volume","uuid":"` + missing + `"}`,
			"Block Device Mapping is Invalid: failed to get snapshot " + missing + "."},
		{fixtureImageID, local + "," + data + "," + data, "but the current status is reserved."},
	} {
		status, headers, body := create(test.imageRef, test.devices)

		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
		assert.Contains(t, string(body), test.message)
	}

	status, headers, body := create("",
		`{"source_type":"snapshot","destination_type":"volume","uuid":"`+missing+`","boot_index":0}`)

	requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
	assert.Contains(t, string(body), "Snapshot "+missing+" could not be found.")
	volume, err := volumes.Get(t.Context(), clients.volume, volumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", volume.Status)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L2956-L2969
func TestNovaHeldBuildWithDataVolumesWire(t *testing.T) {
	for _, test := range []struct {
		name     string
		size     int
		expected string
	}{
		{"completed", 1, "ACTIVE"},
		{"data volume smaller than its image", 0, "ERROR"},
	} {
		t.Run(test.name, func(t *testing.T) {
			instance := startServer(t, "")
			provider := authenticate(t, instance)
			clients := newBootClients(t, instance)
			auth := map[string]string{"X-Auth-Token": provider.Token()}
			admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
			prepareBootNetwork(t, clients.network)
			volumeID := createBootableVolume(t, instance, clients.volume)
			snapshotID := createVolumeSnapshot(
				t, instance, clients.volume, createBootableVolume(t, instance, clients.volume))
			second := `{"source_type":"blank","destination_type":"volume","volume_size":1,` +
				`"delete_on_termination":true}`
			if test.size == 0 {
				second = `{"source_type":"snapshot","destination_type":"volume","uuid":"` + snapshotID + `",` +
					`"volume_size":1000000}`
			}
			status, _, body := request(t, instance, http.MethodPut, "/_sandstack/compute/hold-builds", "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", body)
			status, _, body = request(t, instance, http.MethodPost, computePath+"/servers",
				`{"server":{"name":"web","flavorRef":"1","imageRef":"`+fixtureImageID+`","block_device_mapping_v2":[`+
					`{"source_type":"image","destination_type":"local","uuid":"`+fixtureImageID+`","boot_index":0},`+
					`{"source_type":"volume","destination_type":"volume","uuid":"`+volumeID+`"},`+second+`]}}`, auth)
			require.Equal(t, http.StatusAccepted, status, "%s", body)
			var created struct {
				Server struct {
					ID string `json:"id"`
				} `json:"server"`
			}
			require.NoError(t, json.Unmarshal(body, &created))
			reserved, err := volumes.Get(t.Context(), clients.volume, volumeID).Extract()
			require.NoError(t, err)
			assert.Equal(t, "reserved", reserved.Status)

			status, _, body = request(t, instance, http.MethodPut,
				"/_sandstack/compute/servers/"+created.Server.ID+"/complete-create", "", admin)

			require.Equal(t, http.StatusNoContent, status, "%s", body)
			server, err := servers.Get(t.Context(), clients.compute, created.Server.ID).Extract()
			require.NoError(t, err)
			assert.Equal(t, test.expected, server.Status)
			volume, err := volumes.Get(t.Context(), clients.volume, volumeID).Extract()
			require.NoError(t, err)
			if test.expected == "ACTIVE" {
				assert.Equal(t, "in-use", volume.Status)
				assert.Len(t, server.AttachedVolumes, 2)
				return
			}
			assert.Equal(t, "available", volume.Status)
			assert.Equal(t, []servers.AttachedVolume{{ID: volumeID}}, server.AttachedVolumes)
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1739-L1830
func TestGophercloudBootsFromVolumeRootWithImageRefOrBlankSource(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	rootID := createBootableVolume(t, instance, clients.volume)
	for _, test := range []struct {
		name   string
		image  string
		device servers.BlockDevice
	}{
		{"volume root beside imageRef", fixtureImageID, servers.BlockDevice{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: rootID,
		}},
		{"blank root", "", servers.BlockDevice{
			SourceType: servers.SourceBlank, DestinationType: servers.DestinationVolume, VolumeSize: 1,
			DeleteOnTermination: true,
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
				Name: "web", FlavorRef: "1", ImageRef: test.image, BlockDevice: []servers.BlockDevice{test.device},
			}, nil).Extract()

			require.NoError(t, err)
			waitForServer(t, clients.compute, created.ID, "ACTIVE")
			server, err := servers.Get(ctx, clients.compute, created.ID).Extract()
			require.NoError(t, err)
			if test.image == "" {
				assert.Nil(t, server.Image)
			} else {
				assert.Equal(t, test.image, server.Image["id"])
			}
			assert.Contains(t, serverDevices(t, clients.compute, created.ID), "/dev/vda")
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L80-L131
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2043-L2058
func TestNovaBlockDeviceAttributesWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	prepareBootNetwork(t, clients.network)
	rootID := createBootableVolume(t, instance, clients.volume)
	local := `{"source_type":"image","destination_type":"local","uuid":"` + fixtureImageID + `","boot_index":0}`
	blank := func(fields string) string {
		return `{"source_type":"blank","destination_type":"volume","volume_size":1` + fields + `}`
	}
	create := func(imageRef, devices string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, http.MethodPost, computePath+"/servers",
			`{"server":{"name":"web","flavorRef":"1","imageRef":"`+imageRef+`","block_device_mapping_v2":[`+
				devices+`]}}`, auth)
	}

	for _, test := range []struct {
		fields  string
		message string
	}{
		{`,"disk_bus":"nvme"`, "Block Device Mapping is Invalid."},
		{`,"device_name":"vda"`, "The volume cannot be assigned the same device name as the root device vda"},
		{`,"device_name":""`, "Invalid input for field"},
		{`,"device_type":null`, "Invalid input for field"},
	} {
		status, headers, body := create(fixtureImageID, local+","+blank(test.fields))

		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
		assert.Contains(t, string(body), test.message)
	}

	status, _, body := create("", `{"source_type":"volume","destination_type":"volume","uuid":"`+rootID+
		`","boot_index":0,"device_name":"/dev/vdz","disk_bus":"scsi","device_type":"cdrom"},`+
		`{"no_device":true,"device_name":"vdb"}`)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created struct {
		Server struct {
			ID string `json:"id"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	devices := serverDevices(t, clients.compute, created.Server.ID)
	assert.Equal(t, map[string]string{"/dev/sda": rootID}, devices)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/libvirt/blockinfo.py#L567-L706
func TestNovaDeviceNamesFollowDiskBusWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	prepareBootNetwork(t, clients.network)
	rootID := createBootableVolume(t, instance, clients.volume)
	boot := func(imageRef, devices string) map[string]string {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPost, computePath+"/servers",
			`{"server":{"name":"web","flavorRef":"1","imageRef":"`+imageRef+`","block_device_mapping_v2":[`+
				devices+`]}}`, auth)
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
	blank := func(fields string) string {
		return `{"source_type":"blank","destination_type":"volume","volume_size":1` + fields + `}`
	}

	devices := boot("", `{"source_type":"volume","destination_type":"volume","uuid":"`+rootID+
		`","boot_index":0,"disk_bus":"scsi"},`+blank(`,"disk_bus":"sata"`)+","+blank(""))

	assert.Len(t, devices, 3)
	assert.Equal(t, rootID, devices["/dev/sda"])
	assert.Contains(t, devices, "/dev/sdb")
	assert.Contains(t, devices, "/dev/vda")

	for _, root := range []string{
		`{"no_device":true,"boot_index":0}`,
		`{"source_type":"blank","destination_type":"local","boot_index":0}`,
	} {
		devices = boot(fixtureImageID, root+","+blank(`,"disk_bus":"ide"`))

		assert.Len(t, devices, 1)
		assert.Contains(t, devices, "/dev/hda")
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L977-L992
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2089-L2117
func TestNovaSwapAndEphemeralDisksWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	ctx := t.Context()
	admin := adminComputeClient(t, instance, "2.55")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	prepareBootNetwork(t, clients.network)
	disk, swap, ephemeral := 1, 128, 5
	flavor, err := flavors.Create(ctx, admin, flavors.CreateOpts{
		Name: "local.disks", RAM: 512, VCPUs: 1, Disk: &disk, Swap: &swap, Ephemeral: &ephemeral,
	}).Extract()
	require.NoError(t, err)
	local := `{"source_type":"image","destination_type":"local","uuid":"` + fixtureImageID + `","boot_index":0}`
	blank := func(fields string) string {
		return `{"source_type":"blank","destination_type":"local","boot_index":-1` + fields + `}`
	}
	create := func(devices string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, http.MethodPost, computePath+"/servers",
			`{"server":{"name":"web","flavorRef":"`+flavor.ID+`","imageRef":"`+fixtureImageID+
				`","block_device_mapping_v2":[`+devices+`]}}`, auth)
	}

	for _, test := range []struct {
		devices string
		message string
	}{
		{blank(`,"volume_size":6`), "Ephemeral disks requested are larger than the instance type allows."},
		{blank(`,"volume_size":3`) + "," + blank(""), "Ephemeral disks requested are larger"},
		{blank(`,"guest_format":"swap"`) + "," + blank(`,"guest_format":"swap"`),
			"Block Device Mapping is Invalid: More than one swap drive requested."},
		{blank(`,"guest_format":"swap","volume_size":129`),
			"Swap drive requested is larger than instance type allows."},
		{blank(`,"volume_size":1`) + "," + blank(`,"volume_size":1`), "You specified more local devices"},
	} {
		status, headers, body := create(local + "," + test.devices)

		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
		assert.Contains(t, string(body), test.message)
	}

	status, _, body := create(local + "," + blank(`,"volume_size":2`) + "," +
		`{"source_type":"blank","destination_type":"volume","volume_size":1}`)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created struct {
		Server struct {
			ID string `json:"id"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	devices := serverDevices(t, clients.compute, created.Server.ID)
	require.Len(t, devices, 1)
	assert.Contains(t, devices, "/dev/vdd")
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L201-L254
func TestNovaBlockDevicesOutsideVolumesAndDisksWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	prepareBootNetwork(t, clients.network)
	rootID := createBootableVolume(t, instance, clients.volume)
	dataID := createBootableVolume(t, instance, clients.volume)
	create := func(imageRef, devices string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, http.MethodPost, computePath+"/servers",
			`{"server":{"name":"web","flavorRef":"1","imageRef":"`+imageRef+`","block_device_mapping_v2":[`+
				devices+`]}}`, auth)
	}

	for _, fields := range []string{`"virtual_name":"swap","source_type":"blank"`, `"virtual_name":"root","no_device":true`} {
		status, headers, body := create(fixtureImageID, "{"+fields+"}")

		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, body)
		assert.Contains(t, string(body), "Block Device Mapping is Invalid: Following fields are invalid: virtual_name")
	}

	for _, root := range []string{
		`{"no_device":true,"boot_index":0}`,
		`{"source_type":"blank","destination_type":"local","boot_index":0}`,
		`{"source_type":"blank","boot_index":0,"connection_info":"{}"}`,
	} {
		status, _, body := create("", root)

		require.Equal(t, http.StatusAccepted, status, "%s: %s", root, body)
		id := createdServerID(t, body)
		waitForServer(t, clients.compute, id, "ACTIVE")
		assert.Empty(t, serverDevices(t, clients.compute, id))
		server, err := servers.Get(t.Context(), clients.compute, id).Extract()
		require.NoError(t, err)
		assert.Empty(t, server.Image)
	}

	status, _, body := create("", `{"source_type":"volume","destination_type":"volume","uuid":"`+rootID+
		`","boot_index":0},{"source_type":"volume","destination_type":"local","uuid":"`+dataID+`"}`)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	id := createdServerID(t, body)
	assert.Equal(t, map[string]string{"/dev/vda": rootID}, serverDevices(t, clients.compute, id))
	data, err := volumes.Get(t.Context(), clients.volume, dataID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "reserved", data.Status)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/block_device.py#L152-L206
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2036-L2080
func TestNovaBlockDeviceSourceKeysWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	prepareBootNetwork(t, clients.network)
	rootID := createBootableVolume(t, instance, clients.volume)
	const missing = "7d3a3c4e-2f55-4a3e-9d55-0e5b0c1f8a11"
	create := func(devices string) (int, []byte) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPost, computePath+"/servers",
			`{"server":{"name":"web","flavorRef":"1","block_device_mapping_v2":[`+devices+`]}}`, auth)
		return status, body
	}
	root := `{"source_type":"volume","destination_type":"volume","boot_index":0,"uuid":"` + rootID + `"`
	blank := `{"source_type":"blank","destination_type":"volume","volume_size":1`
	noVolume := "Volume " + missing + " could not be found."
	noImage := "Block Device Mapping is Invalid: failed to get image " + missing + "."

	for name, test := range map[string]struct {
		devices string
		message string
	}{
		"volume beside another source": {
			devices: root + `},` + blank + `,"volume_id":"` + missing + `"}`, message: noVolume,
		},
		"volume of a suppressed entry": {
			devices: root + `},{"no_device":true,"volume_id":"` + missing + `"}`, message: noVolume,
		},
		"image of the root volume": {devices: root + `,"image_id":"` + missing + `"}`, message: noImage},
		"image of a blank volume":  {devices: root + `},` + blank + `,"image_id":"` + missing + `"}`, message: noImage},
		"snapshot of a blank volume": {
			devices: root + `},` + blank + `,"snapshot_id":"` + missing + `"}`,
			message: "Block Device Mapping is Invalid: failed to get snapshot " + missing + ".",
		},
		"snapshot of the root volume": {
			devices: root + `,"snapshot_id":"` + missing + `"}`, message: "Snapshot " + missing + " could not be found.",
		},
		"volume id that is no UUID": {
			devices: root + `,"volume_id":"x"}`, message: "Invalid input for field",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, body := create(test.devices)

			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
			assert.Contains(t, string(body), test.message)
		})
	}

	dataID := createBootableVolume(t, instance, clients.volume)
	status, body := create(root + `,"volume_id":"` + missing + `"},` +
		blank + `,"volume_id":"` + dataID + `","snapshot_id":"` + missing + `"}`)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created struct {
		Server struct {
			ID string `json:"id"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	waitForServer(t, clients.compute, created.Server.ID, "ACTIVE")
	var attached []string
	for _, volumeID := range serverDevices(t, clients.compute, created.Server.ID) {
		attached = append(attached, volumeID)
	}
	assert.ElementsMatch(t, []string{rootID, dataID}, attached)

	status, body = create(`{"source_type":"image","destination_type":"local","boot_index":0,"uuid":"` +
		fixtureImageID + `"},{"source_type":"blank","destination_type":"volume","image_id":"` + fixtureImageID + `"}`)
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Contains(t, string(body), "Mapping image to local is not supported.")

	status, body = create(`{"source_type":"volume","destination_type":"volume","boot_index":0,"uuid":"` +
		createBootableVolume(t, instance, clients.volume) + `"},` +
		`{"source_type":"blank","destination_type":"volume","image_id":"` + fixtureImageID + `"}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	require.NoError(t, json.Unmarshal(body, &created))
	waitForServer(t, clients.compute, created.Server.ID, "ERROR")
}
