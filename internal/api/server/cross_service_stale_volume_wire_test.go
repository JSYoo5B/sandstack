package server_test

import (
	"net/http"
)

const resetToDetached = `{"os-reset_status":{"status":"available","attach_status":"detached"}}`

func (s *crossServiceSuite) attachStatus(serverID, volumeID string) int {
	s.T().Helper()
	status, _ := s.call("2.1", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+volumeID+`"}}`)
	return status
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/tests/functional/compute/test_attached_volumes.py
func (s *crossServiceSuite) TestARebootForgetsTheVolumesThatCinderDetached() {
	for _, kind := range []string{"SOFT", "HARD"} {
		s.Run(kind, func() {
			s.SetupTest()
			serverID := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
			lost, kept := s.attachData(serverID, "lost"), s.attachData(serverID, "kept")
			before := s.attachmentIDs(serverID)
			s.volumeAction(s.admin, lost, resetToDetached)
			s.Require().Contains(s.attachmentIDs(serverID), lost)
			s.Require().Equal(http.StatusBadRequest, s.attachStatus(serverID, lost))

			s.act(serverID, `{"reboot":{"type":"`+kind+`"}}`, http.StatusAccepted)

			s.Equal(map[string]string{kept: before[kept]}, s.attachmentIDs(serverID))
			shown := s.server(serverID).Volumes
			s.Require().Len(shown, 1)
			s.Equal(kept, shown[0].ID)
			status, body := s.call("2.1", http.MethodDelete,
				"/servers/"+serverID+"/os-volume_attachments/"+lost, "")
			s.Equal(http.StatusNotFound, status, "%s", body)
			s.Equal(http.StatusOK, s.attachStatus(serverID, lost))
		})
	}
}

func (s *crossServiceSuite) TestARebootDeletesTheAttachmentsThatNovaDoesNotKnow() {
	serverID := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	kept := s.attachData(serverID, "kept")
	reserved := createDataVolume(s.T(), s.instance, s.clients.volume, "reserved")
	status, _, body := request(s.T(), s.instance, http.MethodPost, volumePath+"/"+s.projectID+"/attachments",
		`{"attachment":{"volume_uuid":"`+reserved+`","instance_uuid":"`+serverID+`"}}`,
		map[string]string{
			"X-Auth-Token": s.token, "Content-Type": "application/json", "OpenStack-API-Version": "volume 3.27",
		})
	s.Require().Equal(http.StatusOK, status, "%s", body)
	s.Require().Equal(map[string]string{kept: "in-use", reserved: "reserved"}, s.volumes())

	s.act(serverID, `{"os-stop":null}`, http.StatusAccepted)
	s.Require().Equal("reserved", s.volumes()[reserved])
	s.act(serverID, `{"reboot":{"type":"HARD"}}`, http.StatusAccepted)

	s.Equal(map[string]string{kept: "in-use", reserved: "available"}, s.volumes())
}

// The volumes are settled before the reboot looks for the guest, but not
// before the compute service runs the action.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4442-L4526
func (s *crossServiceSuite) TestAFailedOrHeldRebootSettlesTheVolumes() {
	s.Run("guest gone", func() {
		s.SetupTest()
		serverID, lost := s.imageBackedWithoutGuest(`"none"`)
		s.volumeAction(s.admin, lost, resetToDetached)

		s.act(serverID, `{"reboot":{"type":"SOFT"}}`, http.StatusAccepted)

		s.Equal("ERROR", s.state(serverID).Status)
		s.Empty(s.attachmentIDs(serverID))
	})
	s.Run("held", func() {
		s.SetupTest()
		serverID := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
		lost := s.attachData(serverID, "lost")
		s.volumeAction(s.admin, lost, resetToDetached)
		s.control("/hold-actions")

		s.act(serverID, `{"reboot":{"type":"HARD"}}`, http.StatusAccepted)
		held := s.attachmentIDs(serverID)
		s.control("/servers/" + serverID + "/complete-action")

		s.Contains(held, lost)
		s.Empty(s.attachmentIDs(serverID))
	})
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/volume_attachments.py#L250-L251
func (s *crossServiceSuite) TestAnIDEBusTakesFourDisks() {
	imageID := uploadPropertyImage(s.T(), s.instance, s.token,
		`{"name":"ide","disk_format":"raw","container_format":"bare","hw_disk_bus":"ide"}`)
	serverID := s.boot(`"networks":"none","imageRef":"` + imageID + `"`)
	for _, name := range []string{"second", "third", "fourth"} {
		s.attachData(serverID, name)
	}
	fifth := createDataVolume(s.T(), s.instance, s.clients.volume, "fifth")

	status, body := s.call("2.1", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+fifth+`"}}`)

	s.Equal(http.StatusForbidden, status)
	s.JSONEq(`{"forbidden":{"code":403,"message":"The maximum allowed number of disk devices (4) to attach to `+
		`a single instance has been exceeded."}}`, string(body))
	s.Equal("available", s.volumes()[fifth])
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4400-L4412
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3886-L3904
func (s *crossServiceSuite) TestARebootTurnsALostRootIntoAnOrdinaryVolume() {
	serverID := s.boot(`"networks":"none",` + imageRoot("true"))
	root := s.onlyVolume(serverID).VolumeID
	s.volumeAction(s.admin, root, resetToDetached)
	s.act(serverID, `{"reboot":{"type":"HARD"}}`, http.StatusAccepted)
	s.Require().Empty(s.attachmentIDs(serverID))

	status, body := s.call("2.93", http.MethodPost, "/servers/"+serverID+"/action", rebuildWith(fixtureImageID))
	s.Equal(http.StatusInternalServerError, status, "%s", body)
	s.Contains(string(body), "nova.exception.NovaException")

	attachments := "/servers/" + serverID + "/os-volume_attachments"
	s.Require().Equal(http.StatusOK, s.attachStatus(serverID, root))
	status, body = s.call("2.79", http.MethodGet, attachments+"/"+root, "")
	s.Require().Equal(http.StatusOK, status, "%s", body)
	s.Contains(string(body), `"delete_on_termination":false`)
	status, body = s.call("2.1", http.MethodDelete, attachments+"/"+root, "")
	s.Equal(http.StatusAccepted, status, "%s", body)

	s.Require().Equal(http.StatusOK, s.attachStatus(serverID, root))
	status, body = s.call("2.1", http.MethodDelete, "/servers/"+serverID, "")
	s.Require().Equal(http.StatusNoContent, status, "%s", body)
	s.Equal(map[string]string{root: "available"}, s.volumes())
}
