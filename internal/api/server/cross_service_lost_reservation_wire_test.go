package server_test

import (
	"net/http"
)

// heldVolumeServer holds the build of a server that boots from the root volume
// and maps the data volume.
func (s *crossServiceSuite) heldVolumeServer(deleteData string) (serverID, root, data string) {
	s.T().Helper()
	root = createBootableVolume(s.T(), s.instance, s.clients.volume)
	data = createDataVolume(s.T(), s.instance, s.clients.volume, "data")
	s.control("/hold-builds")
	serverID = s.boot(`"networks":"none","block_device_mapping_v2":[` +
		`{"boot_index":0,"uuid":"` + root + `","source_type":"volume","destination_type":"volume"},` +
		`{"boot_index":-1,"uuid":"` + data + `","source_type":"volume","destination_type":"volume",` +
		`"delete_on_termination":` + deleteData + `}]`)
	return serverID, root, data
}

func (s *crossServiceSuite) attachRefusal(serverID, volumeID string) string {
	s.T().Helper()
	status, body := s.call("2.1", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+volumeID+`"}}`)
	s.Equal(http.StatusBadRequest, status, "%s", body)
	return string(body)
}

// Nova updates the attachment that the build reserved, aborts the build when
// Cinder no longer has it, and does not try another host.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2215-L2240
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2590-L2606
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3340-L3368
func (s *crossServiceSuite) TestABuildAbortsWhenCinderLostItsReservation() {
	for _, lostRoot := range []bool{true, false} {
		s.SetupTest()
		other := s.boot(localGuest)
		serverID, root, data := s.heldVolumeServer("false")
		lost := data
		if lostRoot {
			lost = root
		}
		mapped := s.attachmentIDs(serverID)
		s.volumeAction(s.token, lost, `{"os-detach":{}}`)

		s.control("/servers/" + serverID + "/complete-create")

		built := s.server(serverID)
		s.Equal("ERROR", built.Status)
		s.Equal("Build of instance "+serverID+" aborted: Volume attachment "+mapped[lost]+" could not be found.",
			built.Fault.Message)
		s.Equal(map[string]string{root: "available", data: "available"}, s.volumes())
		s.Equal(mapped, s.attachmentIDs(serverID))
		s.Contains(s.attachRefusal(other, data),
			"volume "+data+" is already attached to instances: "+serverID)
		s.act(serverID, `{"shelve":null}`, http.StatusConflict)

		s.actAsAdmin(serverID, `{"os-resetState":{"state":"active"}}`)
		status, body := s.call("2.1", http.MethodDelete, "/servers/"+serverID+"/os-volume_attachments/"+data, "")
		s.Equal(http.StatusConflict, status, "%s", body)
		s.Contains(string(body), "is in an invalid state for 'detach_volume'")

		status, body = s.call("2.1", http.MethodDelete, "/servers/"+serverID, "")
		s.Require().Equal(http.StatusNoContent, status, "%s", body)
		s.Equal(map[string]string{root: "available", data: "available"}, s.volumes())
		s.Equal(http.StatusOK, s.attachStatus(other, data))
	}
}

func (s *crossServiceSuite) TestAnAbortedBuildDeletesAVolumeWhoseReservationIsLost() {
	serverID, root, data := s.heldVolumeServer("true")
	mapped := s.attachmentIDs(serverID)
	s.volumeAction(s.token, data, `{"os-detach":{}}`)

	s.control("/servers/" + serverID + "/complete-create")

	s.Equal("ERROR", s.server(serverID).Status)
	s.Equal(map[string]string{root: "available"}, s.volumes())
	s.Equal(map[string]string{root: mapped[root]}, s.attachmentIDs(serverID))
}

// Nova reads the volume before it updates the attachment, and it cannot clean up
// the mapping of a volume that is gone.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/block_device.py#L605-L613
func (s *crossServiceSuite) TestABuildAbortsWhenItsVolumeIsGone() {
	serverID, root, data := s.heldVolumeServer("true")
	mapped := s.attachmentIDs(serverID)
	s.volumeAction(s.token, data, `{"os-detach":{}}`)
	s.deleteVolume(data)

	s.control("/servers/" + serverID + "/complete-create")

	built := s.server(serverID)
	s.Equal("ERROR", built.Status)
	s.Equal("Build of instance "+serverID+" aborted: Volume "+data+" could not be found.", built.Fault.Message)
	s.Equal(map[string]string{root: "available"}, s.volumes())
	s.Equal(mapped, s.attachmentIDs(serverID))
}

// Nova keeps a server that found no host apart from the others, so its mappings
// do not stop another server.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L1599-L1690
func (s *crossServiceSuite) TestAServerWithoutAHostKeepsItsLostReservation() {
	other := s.boot(localGuest)
	serverID, root, data := s.heldVolumeServer("false")
	mapped := s.attachmentIDs(serverID)
	s.volumeAction(s.token, data, `{"os-detach":{}}`)

	s.control("/servers/" + serverID + "/fail-create")

	s.Equal("ERROR", s.server(serverID).Status)
	s.Equal(map[string]string{root: "reserved", data: "available"}, s.volumes())
	s.Equal(mapped, s.attachmentIDs(serverID))
	s.Equal(http.StatusOK, s.attachStatus(other, data))
	status, body := s.call("2.1", http.MethodDelete, "/servers/"+serverID, "")
	s.Require().Equal(http.StatusNoContent, status, "%s", body)
	s.Equal(map[string]string{root: "available", data: "in-use"}, s.volumes())
}

// Nova looks for the mappings of a volume only when it attaches or swaps one,
// so the volumes of a failed build can boot another server.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L1984-L2073
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2694-L2732
func (s *crossServiceSuite) TestVolumesOfAFailedBuildBootAnotherServer() {
	failed, root, data := s.heldVolumeServer("true")
	s.volumeAction(s.token, root, `{"os-detach":{}}`)
	s.control("/servers/" + failed + "/complete-create")
	s.Require().Equal("ERROR", s.server(failed).Status)
	s.Require().Equal(map[string]string{root: "available"}, s.volumes(), "the data volume is deleted: %s", data)

	replacement := s.boot(`"networks":"none","block_device_mapping_v2":[{"boot_index":0,"uuid":"` + root +
		`","source_type":"volume","destination_type":"volume"}]`)
	s.control("/servers/" + replacement + "/complete-create")

	s.Equal("ACTIVE", s.server(replacement).Status)
	s.Contains(s.attachmentIDs(failed), root)
	status, body := s.call("2.1", http.MethodDelete, "/servers/"+failed, "")
	s.Require().Equal(http.StatusNoContent, status, "%s", body)
	s.Equal(map[string]string{root: "in-use"}, s.volumes())
	s.Equal("ACTIVE", s.server(replacement).Status)
}
