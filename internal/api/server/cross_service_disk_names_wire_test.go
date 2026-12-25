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
