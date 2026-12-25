package server_test

import (
	"net/http"
)

func (s *crossServiceSuite) createFlavor(id, sizes string) {
	s.T().Helper()
	status, _, body := computeVersionCall(s.T(), s.instance, s.admin, "2.1", http.MethodPost, "/flavors",
		`{"flavor":{"id":"`+id+`","name":"`+id+`","ram":64,"vcpus":1,`+sizes+`}}`)
	s.Require().Equal(http.StatusOK, status, "%s", body)
}

// The compute host refuses the resize before it powers the guest off or
// touches a volume, so the server keeps its state.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L12735-L12753
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6333-L6396
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L11487-L11499
func (s *crossServiceSuite) TestResizeToASmallerLocalDiskFailsOnTheHost() {
	for _, status := range []string{"ACTIVE", "SHUTOFF"} {
		s.SetupTest()
		serverID := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
		volumeID := s.attachData(serverID, "data")
		s.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
		s.act(serverID, `{"confirmResize":null}`, http.StatusNoContent)
		if status == "SHUTOFF" {
			s.act(serverID, `{"os-stop":null}`, http.StatusAccepted)
		}
		before := s.attachmentIDs(serverID)

		s.act(serverID, `{"resize":{"flavorRef":"1"}}`, http.StatusAccepted)

		shown := s.state(serverID)
		s.Equal(status, shown.Status)
		s.Nil(shown.TaskState)
		_, body := s.call("2.1", http.MethodGet, "/servers/"+serverID, "")
		s.Contains(string(body), `"flavor":{"id":"2"`)
		s.Equal(before, s.attachmentIDs(serverID))
		s.Equal(map[string]string{volumeID: "in-use"}, s.volumes())
		message, events := s.newest(serverID, "resize")
		s.Require().NotNil(message)
		s.Equal("Error", *message)
		s.ElementsMatch([]recordedEvent{
			{"conductor_migrate_server", "Success"}, {"cold_migrate", "Success"},
			{"compute_prep_resize", "Success"}, {"compute_resize_instance", "Error"},
		}, events)
		_, _, body = computeVersionCall(
			s.T(), s.instance, s.admin, "2.59", http.MethodGet, "/os-migrations?status=error", "")
		s.Contains(string(body), `"instance_uuid":"`+serverID+`"`)

		s.actAsAdmin(serverID, `{"os-resetState":{"state":"error"}}`)

		s.Equal("Resize error: Unable to resize disk down.", s.server(serverID).Fault.Message)
	}
}

// Only the root disk of a volume-backed server may shrink. The size of its swap
// disk is never compared.
func (s *crossServiceSuite) TestResizeComparesTheEphemeralDiskOfAVolumeBackedServer() {
	s.createFlavor("wide", `"disk":20,"OS-FLV-EXT-DATA:ephemeral":4,"swap":5`)
	s.createFlavor("narrow", `"disk":20,"OS-FLV-EXT-DATA:ephemeral":2,"swap":5`)
	s.createFlavor("rootless", `"disk":0,"OS-FLV-EXT-DATA:ephemeral":4,"swap":1`)
	serverID := s.boot(`"networks":"none",` + imageRoot("false"))
	s.act(serverID, `{"resize":{"flavorRef":"wide"}}`, http.StatusAccepted)
	s.act(serverID, `{"confirmResize":null}`, http.StatusNoContent)

	s.act(serverID, `{"resize":{"flavorRef":"narrow"}}`, http.StatusAccepted)
	s.Equal("ACTIVE", s.state(serverID).Status)

	s.act(serverID, `{"resize":{"flavorRef":"rootless"}}`, http.StatusAccepted)
	s.Equal("VERIFY_RESIZE", s.state(serverID).Status)
}
