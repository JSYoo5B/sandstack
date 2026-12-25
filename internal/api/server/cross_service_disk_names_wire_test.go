package server_test

import (
	"encoding/json"
	"net/http"
)

const imageGuest = `"networks":"none","imageRef":"` + fixtureImageID + `"`

func (s *crossServiceSuite) attachOffloaded(serverID, name string) string {
	s.T().Helper()
	id := createDataVolume(s.T(), s.instance, s.clients.volume, name)
	status, body := s.call("2.20", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+id+`"}}`)
	s.Require().Equal(http.StatusOK, status, "%s", body)
	return id
}

// Nova maps every unnamed volume, the one to name included, before it looks for
// a free name.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2204-L2213
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L13569-L13587
func (s *crossServiceSuite) TestVolumesAttachedWhileOffloadedAreNamedAtUnshelve() {
	serverID := s.boot(imageGuest)
	before := s.attachData(serverID, "before")
	s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
	first, second := s.attachOffloaded(serverID, "first"), s.attachOffloaded(serverID, "second")

	s.act(serverID, `{"unshelve":null}`, http.StatusAccepted)
	after := s.attachData(serverID, "after")

	s.Equal(map[string]string{"/dev/vdb": before, "/dev/vde": first, "/dev/vdd": second, "/dev/vdc": after},
		serverDevices(s.T(), s.clients.compute, serverID))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2215-L2240
func (s *crossServiceSuite) TestUnshelveStopsWhenTheVolumesExceedTheIDEDisks() {
	serverID := s.boot(`"networks":"none","imageRef":"` + s.imageWith(`"hw_disk_bus":"ide"`) + `"`)
	s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
	volumes := []string{
		s.attachOffloaded(serverID, "a"), s.attachOffloaded(serverID, "b"), s.attachOffloaded(serverID, "c"),
	}

	s.act(serverID, `{"unshelve":null}`, http.StatusAccepted)

	s.Equal("SHELVED_OFFLOADED", s.state(serverID).Status)
	s.Nil(s.state(serverID).TaskState)
	_, events := s.newest(serverID, "unshelve")
	s.ElementsMatch([]recordedEvent{
		{"get_image_info", "Success"}, {"schedule_instances", "Success"}, {"compute_unshelve_instance", "Error"},
	}, events)
	for _, volumeID := range volumes {
		s.Equal("in-use", s.volumes()[volumeID])
	}

	status, body := s.call("2.20", http.MethodDelete, "/servers/"+serverID+"/os-volume_attachments/"+volumes[2], "")
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	s.act(serverID, `{"unshelve":null}`, http.StatusAccepted)

	s.Equal("ACTIVE", s.state(serverID).Status)
	s.Equal(map[string]string{"/dev/hdd": volumes[0], "/dev/hdc": volumes[1]},
		serverDevices(s.T(), s.clients.compute, serverID))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5316-L5358
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L615-L648
func (s *crossServiceSuite) TestAResizeChangesTheNamesHeldByLocalDisks() {
	plain, swap := `"disk":1,"swap":0`, `"disk":1,"swap":64`
	both, ephemeral := `"disk":1,"swap":64,"OS-FLV-EXT-DATA:ephemeral":1`, `"disk":1,"OS-FLV-EXT-DATA:ephemeral":1`
	for _, test := range []struct{ name, from, to, finish, device string }{
		{"swap is added", plain, swap, `{"confirmResize":null}`, "/dev/vdc"},
		{"swap is removed", swap, plain, `{"confirmResize":null}`, "/dev/vdb"},
		{"swap is kept", swap, swap, `{"confirmResize":null}`, "/dev/vdc"},
		{"ephemeral is added", plain, ephemeral, `{"confirmResize":null}`, "/dev/vdc"},
		{"both are added", plain, both, `{"confirmResize":null}`, "/dev/vdd"},
		{"the added swap is reverted", plain, swap, `{"revertResize":null}`, "/dev/vdb"},
		{"the removed swap returns", swap, plain, `{"revertResize":null}`, "/dev/vdc"},
	} {
		s.Run(test.name, func() {
			s.SetupTest()
			s.createFlavor("from", test.from)
			s.createFlavor("to", test.to)
			status, body := s.call("2.37", http.MethodPost, "/servers",
				`{"server":{"name":"guest","flavorRef":"from",`+imageGuest+`}}`)
			s.Require().Equal(http.StatusAccepted, status, "%s", body)
			serverID := createdServerID(s.T(), body)

			s.act(serverID, `{"resize":{"flavorRef":"to"}}`, http.StatusAccepted)
			want := http.StatusNoContent
			if test.finish == `{"revertResize":null}` {
				want = http.StatusAccepted
			}
			s.act(serverID, test.finish, want)
			volumeID := s.attachData(serverID, "data")

			s.Equal(map[string]string{test.device: volumeID}, serverDevices(s.T(), s.clients.compute, serverID))
		})
	}
}

// The added swap disk takes /dev/vdb in Nova's mapping while Nova looks for its
// name, so it is saved as /dev/vdc and /dev/vdb becomes free.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2204-L2232
func (s *crossServiceSuite) TestSpawningAgainNamesTheSwapDiskAddedByAResize() {
	for name, actions := range map[string][]string{
		"unshelve": {`{"shelve":null}`, `{"unshelve":null}`},
		"rebuild":  {`{"rebuild":{"imageRef":"` + fixtureImageID + `"}}`},
	} {
		s.Run(name, func() {
			s.SetupTest()
			s.createFlavor("to", `"disk":1,"swap":64`)
			serverID := s.boot(imageGuest)
			s.act(serverID, `{"resize":{"flavorRef":"to"}}`, http.StatusAccepted)
			s.act(serverID, `{"confirmResize":null}`, http.StatusNoContent)

			for _, action := range actions {
				s.act(serverID, action, http.StatusAccepted)
			}
			first, second := s.attachData(serverID, "first"), s.attachData(serverID, "second")

			s.Equal("ACTIVE", s.state(serverID).Status)
			s.Equal(map[string]string{"/dev/vdb": first, "/dev/vdd": second},
				serverDevices(s.T(), s.clients.compute, serverID))
		})
	}
}

// Nova leaves the added ephemeral disk out when a volume has its name.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L477-L486
func (s *crossServiceSuite) TestAnAddedEphemeralDiskGivesWayToAVolume() {
	s.createFlavor("to", `"disk":1,"swap":64,"OS-FLV-EXT-DATA:ephemeral":1`)
	serverID := s.boot(imageGuest)
	before := s.attachData(serverID, "before")
	s.act(serverID, `{"resize":{"flavorRef":"to"}}`, http.StatusAccepted)
	s.act(serverID, `{"confirmResize":null}`, http.StatusNoContent)

	after := s.attachData(serverID, "after")

	s.Equal(map[string]string{"/dev/vdb": before, "/dev/vdc": after},
		serverDevices(s.T(), s.clients.compute, serverID))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5344-L5353
func (s *crossServiceSuite) TestASwapDiskAddedByAResizeIsMappedWithoutAName() {
	s.createFlavor("from", `"disk":1`)
	s.createFlavor("to", `"disk":1,"swap":64`)
	rootID := createBootableVolume(s.T(), s.instance, s.clients.volume)
	status, body := s.call("2.37", http.MethodPost, "/servers", `{"server":{"name":"guest","flavorRef":"from",`+
		`"networks":"none","block_device_mapping_v2":[{"boot_index":"0","uuid":"`+rootID+
		`","source_type":"volume","destination_type":"volume"}]}}`)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	serverID := createdServerID(s.T(), body)
	s.act(serverID, `{"resize":{"flavorRef":"to"}}`, http.StatusAccepted)
	s.act(serverID, `{"confirmResize":null}`, http.StatusNoContent)

	s.act(serverID, `{"createImage":{"name":"resized"}}`, http.StatusAccepted)

	images := imagesNamed(s.T(), newSnapshotImageClient(s.T(), s.clients.compute.ProviderClient), "resized")
	s.Require().Len(images, 1)
	var mappings []map[string]any
	s.Require().NoError(json.Unmarshal([]byte(images[0].Properties["block_device_mapping"].(string)), &mappings))
	s.Require().Len(mappings, 2)
	s.Equal("swap", mappings[0]["guest_format"])
	s.EqualValues(64, mappings[0]["volume_size"])
	s.EqualValues(-1, mappings[0]["boot_index"])
	s.Equal("disk", mappings[0]["device_type"])
	s.Contains(mappings[0], "device_name")
	s.Nil(mappings[0]["device_name"])
	s.Nil(mappings[0]["disk_bus"])

	s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
	s.act(serverID, `{"unshelve":null}`, http.StatusAccepted)
	s.act(serverID, `{"createImage":{"name":"unshelved"}}`, http.StatusAccepted)

	images = imagesNamed(s.T(), newSnapshotImageClient(s.T(), s.clients.compute.ProviderClient), "unshelved")
	s.Require().Len(images, 1)
	s.Require().NoError(json.Unmarshal([]byte(images[0].Properties["block_device_mapping"].(string)), &mappings))
	s.Equal("/dev/vdc", mappings[0]["device_name"])
	s.Nil(mappings[0]["disk_bus"])
}

// The added ephemeral disk gives way to a volume on its name, and the added
// swap disk does not.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L477-L485
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L615-L648
func (s *crossServiceSuite) TestDisksAddedByAResizeShareTheNameOfAnAttachedVolume() {
	s.createFlavor("plain", `"disk":1`)
	s.createFlavor("both", `"disk":1,"swap":64,"OS-FLV-EXT-DATA:ephemeral":1`)
	status, body := s.call("2.37", http.MethodPost, "/servers",
		`{"server":{"name":"guest","flavorRef":"plain",`+imageGuest+`}}`)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	serverID := createdServerID(s.T(), body)
	first := s.attachData(serverID, "first")
	s.act(serverID, `{"resize":{"flavorRef":"both"}}`, http.StatusAccepted)
	s.act(serverID, `{"confirmResize":null}`, http.StatusNoContent)

	second := s.attachData(serverID, "second")

	s.Equal(map[string]string{"/dev/vdb": first, "/dev/vdc": second},
		serverDevices(s.T(), s.clients.compute, serverID))

	status, body = s.call("2.1", http.MethodDelete, "/servers/"+serverID+"/os-volume_attachments/"+first, "")
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	third := s.attachData(serverID, "third")

	s.Equal(map[string]string{"/dev/vdc": second, "/dev/vdd": third},
		serverDevices(s.T(), s.clients.compute, serverID))
}

// Nova keeps the mapping of a volume whose attachment Cinder lost.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L13569-L13587
func (s *crossServiceSuite) TestALostAttachmentKeepsItsDeviceName() {
	serverID := s.boot(imageGuest)
	lost := s.attachData(serverID, "lost")
	s.loseAttachment(lost)

	attached := s.attachData(serverID, "attached")

	s.Equal(map[string]string{"/dev/vdb": lost, "/dev/vdc": attached},
		serverDevices(s.T(), s.clients.compute, serverID))
}

// The names are saved before the lost attachment stops the unshelve.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2204-L2240
func (s *crossServiceSuite) TestAnUnshelveNamesAVolumeWhoseAttachmentIsLost() {
	serverID := s.boot(imageGuest)
	s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
	lost, kept := s.attachOffloaded(serverID, "lost"), s.attachOffloaded(serverID, "kept")
	s.loseAttachment(lost)

	s.act(serverID, `{"unshelve":null}`, http.StatusAccepted)

	s.Equal("SHELVED_OFFLOADED", s.state(serverID).Status)
	s.Equal(map[string]string{"/dev/vdd": lost, "/dev/vdc": kept},
		serverDevices(s.T(), s.clients.compute, serverID))

	status, body := s.call("2.20", http.MethodDelete, "/servers/"+serverID+"/os-volume_attachments/"+lost, "")
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	s.act(serverID, `{"unshelve":null}`, http.StatusAccepted)

	s.Equal("ACTIVE", s.state(serverID).Status)
	s.Equal(map[string]string{"/dev/vdc": kept}, serverDevices(s.T(), s.clients.compute, serverID))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3663-L3745
func (s *crossServiceSuite) TestAnImageOfAVolumeBackedServerCoversALostAttachment() {
	serverID := s.boot(`"networks":"none",` + imageRoot("false"))
	lost := s.attachData(serverID, "lost")
	s.loseAttachment(lost)

	s.act(serverID, `{"createImage":{"name":"covered"}}`, http.StatusAccepted)

	images := imagesNamed(s.T(), newSnapshotImageClient(s.T(), s.clients.compute.ProviderClient), "covered")
	s.Require().Len(images, 1)
	var mappings []map[string]any
	s.Require().NoError(json.Unmarshal([]byte(images[0].Properties["block_device_mapping"].(string)), &mappings))
	devices := []any{}
	for _, mapping := range mappings {
		devices = append(devices, mapping["device_name"])
	}
	s.Equal([]any{"/dev/vda", "/dev/vdb"}, devices)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L6115-L6169
func (s *crossServiceSuite) TestAnAssistedSnapshotFindsALostAttachment() {
	serverID := s.boot(imageGuest)
	lost := s.attachData(serverID, "lost")
	s.loseAttachment(lost)

	status, _, body := computeVersionCall(s.T(), s.instance, s.admin, "2.1", http.MethodPost,
		"/os-assisted-volume-snapshots", `{"snapshot":{"volume_id":"`+lost+
			`","create_info":{"snapshot_id":"s","type":"qcow2","new_file":"f"}}}`)

	s.Equal(http.StatusOK, status, "%s", body)
	s.JSONEq(`{"snapshot":{"id":null,"volumeId":"`+lost+`"}}`, string(body))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L364-L396
func (s *crossServiceSuite) TestAnUnknownDeviceTypeIsSavedAsADisk() {
	data := createDataVolume(s.T(), s.instance, s.clients.volume, "data")
	serverID := s.boot(`"networks":"none","block_device_mapping_v2":[{"boot_index":0,"uuid":"` + fixtureImageID +
		`","source_type":"image","destination_type":"volume","volume_size":1,"device_type":"tape"},{"uuid":"` + data +
		`","source_type":"volume","destination_type":"volume","device_type":"tape"}]`)

	s.act(serverID, `{"createImage":{"name":"typed"}}`, http.StatusAccepted)

	images := imagesNamed(s.T(), newSnapshotImageClient(s.T(), s.clients.compute.ProviderClient), "typed")
	s.Require().Len(images, 1)
	var mappings []map[string]any
	s.Require().NoError(json.Unmarshal([]byte(images[0].Properties["block_device_mapping"].(string)), &mappings))
	s.Require().Len(mappings, 2)
	s.Equal("disk", mappings[0]["device_type"])
	s.Equal("disk", mappings[1]["device_type"])
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L219-L285
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L364-L396
func (s *crossServiceSuite) TestADeviceTypeChoosesTheBusOfAVolume() {
	for _, test := range []struct{ name, image, hints, device string }{
		{"floppy", `"hw_disk_bus":"scsi"`, `"device_type":"floppy"`, "/dev/fda"},
		{"floppy on the bus of the image", `"hw_floppy_bus":"usb"`, `"device_type":"floppy"`, "/dev/sda"},
		{"floppy on its own bus", `"hw_floppy_bus":"usb"`, `"device_type":"floppy","disk_bus":"ide"`, "/dev/hda"},
		{"lun on its own bus", `"hw_disk_bus":"virtio"`, `"device_type":"lun","disk_bus":"scsi"`, "/dev/sda"},
		{"unknown type", `"hw_disk_bus":"virtio"`, `"device_type":"tape"`, "/dev/vdb"},
	} {
		s.Run(test.name, func() {
			s.SetupTest()
			serverID, volumeID := s.bootWithTypedDisk(test.image, test.hints)

			s.Equal("ACTIVE", s.server(serverID).Status)
			s.Equal(map[string]string{test.device: volumeID}, serverDevices(s.T(), s.clients.compute, serverID))
		})
	}
}

// Nova looks for an image property hw_lun_bus, which it does not define.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/blockinfo.py#L235-L240
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2927-L2966
func (s *crossServiceSuite) TestALUNWithoutABusAbortsTheBuild() {
	for _, held := range []bool{false, true} {
		s.SetupTest()
		if held {
			s.control("/hold-builds")
		}

		serverID, volumeID := s.bootWithTypedDisk(`"hw_disk_bus":"scsi"`, `"device_type":"lun"`)
		if held {
			s.control("/servers/" + serverID + "/complete-create")
		}

		shown := s.server(serverID)
		s.Equal("ERROR", shown.Status)
		s.Equal("Build of instance "+serverID+" aborted: Failure prepping block device.", shown.Fault.Message)
		s.Equal(map[string]string{volumeID: "available"}, s.volumes())
	}
}

func (s *crossServiceSuite) bootWithTypedDisk(imageProperty, hints string) (serverID, volumeID string) {
	s.T().Helper()
	imageID := s.imageWith(imageProperty)
	volumeID = createDataVolume(s.T(), s.instance, s.clients.volume, "typed")
	return s.boot(`"networks":"none","imageRef":"` + imageID + `","block_device_mapping_v2":[` +
		`{"boot_index":0,"uuid":"` + imageID + `","source_type":"image","destination_type":"local"},` +
		`{"uuid":"` + volumeID + `","source_type":"volume","destination_type":"volume",` + hints + `}]`), volumeID
}
