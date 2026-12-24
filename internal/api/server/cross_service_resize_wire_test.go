package server_test

import (
	"encoding/json"
	"net/http"
)

type resizedVolume struct {
	AttachmentID string `json:"attachment_id"`
	MappingID    string `json:"bdm_uuid"`
	Device       string `json:"device"`
	VolumeID     string `json:"volumeId"`
}

func (s *crossServiceSuite) onlyVolume(serverID string) resizedVolume {
	s.T().Helper()
	status, body := s.call("2.89", http.MethodGet, "/servers/"+serverID+"/os-volume_attachments", "")
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var listed struct {
		Attachments []resizedVolume `json:"volumeAttachments"`
	}
	s.Require().NoError(json.Unmarshal(body, &listed))
	s.Require().Len(listed.Attachments, 1)
	return listed.Attachments[0]
}

func (s *crossServiceSuite) attachmentStatus(id string) (int, string) {
	s.T().Helper()
	status, _, body := request(s.T(), s.instance, http.MethodGet,
		volumePath+"/"+s.projectID+"/attachments/"+id, "",
		map[string]string{"X-Auth-Token": s.token, "OpenStack-API-Version": "volume 3.27"})
	var shown struct {
		Attachment struct {
			Status string `json:"status"`
		} `json:"attachment"`
	}
	s.Require().NoError(json.Unmarshal(body, &shown), "%s", body)
	return status, shown.Attachment.Status
}

func (s *crossServiceSuite) act(serverID, action string, want int) {
	s.T().Helper()
	status, body := s.call("2.1", http.MethodPost, "/servers/"+serverID+"/action", action)
	s.Require().Equal(want, status, "%s", body)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6402
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5672
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6461-L6480
func (s *crossServiceSuite) TestResizeAndRevertReplaceTheVolumeAttachment() {
	serverID := s.boot(`"networks":"none",` + imageRoot("false"))
	booted := s.onlyVolume(serverID)

	s.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
	resized := s.onlyVolume(serverID)
	s.act(serverID, `{"revertResize":null}`, http.StatusAccepted)
	reverted := s.onlyVolume(serverID)
	s.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
	again := s.onlyVolume(serverID)
	s.act(serverID, `{"confirmResize":null}`, http.StatusNoContent)
	confirmed := s.onlyVolume(serverID)

	s.NotEqual(booted.AttachmentID, resized.AttachmentID)
	s.NotEqual(resized.AttachmentID, reverted.AttachmentID)
	s.NotEqual(reverted.AttachmentID, again.AttachmentID)
	s.Equal(again, confirmed)
	for _, moved := range []resizedVolume{resized, reverted, confirmed} {
		s.Equal(booted.MappingID, moved.MappingID)
		s.Equal(booted.Device, moved.Device)
		s.Equal(booted.VolumeID, moved.VolumeID)
	}
	gone, _ := s.attachmentStatus(booted.AttachmentID)
	s.Equal(http.StatusNotFound, gone)
	found, attached := s.attachmentStatus(confirmed.AttachmentID)
	s.Equal(http.StatusOK, found)
	s.Equal("attached", attached)
	s.Equal(map[string]string{booted.VolumeID: "in-use"}, s.volumes())
}

func (s *crossServiceSuite) TestHeldResizeKeepsTheVolumeAttachmentUntilItFinishes() {
	serverID := s.boot(`"networks":"none",` + imageRoot("false"))
	booted := s.onlyVolume(serverID)
	s.control("/hold-actions")

	s.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
	held := s.onlyVolume(serverID)
	s.control("/servers/" + serverID + "/fail-action")
	failed := s.onlyVolume(serverID)
	s.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
	s.control("/servers/" + serverID + "/complete-action")
	finished := s.onlyVolume(serverID)

	s.Equal(booted, held)
	s.Equal(booted, failed)
	s.NotEqual(booted.AttachmentID, finished.AttachmentID)
	s.Equal(booted.MappingID, finished.MappingID)
}

func (s *crossServiceSuite) extend(volumeID string) {
	s.T().Helper()
	status, _, body := request(s.T(), s.instance, http.MethodPost,
		volumePath+"/"+s.projectID+"/volumes/"+volumeID+"/action", `{"os-extend":{"new_size":5}}`,
		map[string]string{
			"X-Auth-Token": s.token, "Content-Type": "application/json",
			"OpenStack-API-Version": "volume 3.42",
		})
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2446-L2470
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6373-L6402
func (s *crossServiceSuite) TestResizeFailsWhileCinderExtendsAVolume() {
	for _, reverting := range []bool{false, true} {
		s.SetupTest()
		serverID := s.boot(`"networks":"none",` + imageRoot("false"))
		if reverting {
			s.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
		}
		before := s.onlyVolume(serverID)
		s.extend(before.VolumeID)

		action := `{"resize":{"flavorRef":"2"}}`
		if reverting {
			action = `{"revertResize":null}`
		}
		s.act(serverID, action, http.StatusAccepted)

		failed := s.server(serverID)
		s.Equal("ERROR", failed.Status)
		s.Equal("Invalid input received: Invalid volume: Volume "+before.VolumeID+" status must be available or "+
			"downloading to reserve, but the current status is extending. (HTTP 400)", failed.Fault.Message)
		s.Equal(before, s.onlyVolume(serverID))
		s.Equal(map[string]string{before.VolumeID: "extending"}, s.volumes())
		status, _, body := computeVersionCall(
			s.T(), s.instance, s.admin, "2.59", http.MethodGet, "/os-migrations", "")
		s.Require().Equal(http.StatusOK, status, "%s", body)
		var listed struct {
			Migrations []struct {
				Status string `json:"status"`
			} `json:"migrations"`
		}
		s.Require().NoError(json.Unmarshal(body, &listed))
		s.Require().Len(listed.Migrations, 1)
		s.Equal("error", listed.Migrations[0].Status)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L3355-L3363
func (s *crossServiceSuite) TestHeldShelveFailsWhenItsImageIsDeleted() {
	serverID := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	s.control("/hold-actions")
	s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
	headers := map[string]string{"X-Auth-Token": s.token}
	_, _, body := request(s.T(), s.instance, http.MethodGet, "/image/v2/images?name=guest-shelved", "", headers)
	var listed struct {
		Images []struct {
			ID string `json:"id"`
		} `json:"images"`
	}
	s.Require().NoError(json.Unmarshal(body, &listed), "%s", body)
	s.Require().Len(listed.Images, 1)
	removed, _, _ := request(
		s.T(), s.instance, http.MethodDelete, "/image/v2/images/"+listed.Images[0].ID, "", headers)
	s.Require().Equal(http.StatusNoContent, removed)

	s.control("/servers/" + serverID + "/complete-action")

	s.Equal("ACTIVE", s.server(serverID).Status)
	status, actions := s.call("2.1", http.MethodGet, "/servers/"+serverID+"/os-instance-actions", "")
	s.Require().Equal(http.StatusOK, status)
	var recorded struct {
		Actions []struct {
			Action  string  `json:"action"`
			Message *string `json:"message"`
		} `json:"instanceActions"`
	}
	s.Require().NoError(json.Unmarshal(actions, &recorded))
	s.Require().NotEmpty(recorded.Actions)
	s.Equal("shelve", recorded.Actions[0].Action)
	s.Require().NotNil(recorded.Actions[0].Message)
	s.Equal("Error", *recorded.Actions[0].Message)
}
