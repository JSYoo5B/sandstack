package server_test

import (
	"encoding/json"
	"net/http"
)

type refusedVolumeServer struct {
	Status     string `json:"status"`
	VMState    string `json:"OS-EXT-STS:vm_state"`
	TaskState  any    `json:"OS-EXT-STS:task_state"`
	PowerState int    `json:"OS-EXT-STS:power_state"`
	Zone       string `json:"OS-EXT-AZ:availability_zone"`
	Fault      any    `json:"fault"`
}

func (s *crossServiceSuite) state(serverID string) refusedVolumeServer {
	s.T().Helper()
	status, body := s.call("2.1", http.MethodGet, "/servers/"+serverID, "")
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var shown struct {
		Server refusedVolumeServer `json:"server"`
	}
	s.Require().NoError(json.Unmarshal(body, &shown))
	return shown.Server
}

type recordedEvent struct {
	Event  string `json:"event"`
	Result string `json:"result"`
}

// newest returns the message and the events of the server's newest action.
func (s *crossServiceSuite) newest(serverID, action string) (*string, []recordedEvent) {
	s.T().Helper()
	path := "/servers/" + serverID + "/os-instance-actions"
	_, body := s.call("2.1", http.MethodGet, path, "")
	var listed struct {
		Actions []struct {
			Action    string `json:"action"`
			RequestID string `json:"request_id"`
		} `json:"instanceActions"`
	}
	s.Require().NoError(json.Unmarshal(body, &listed))
	s.Require().NotEmpty(listed.Actions)
	s.Require().Equal(action, listed.Actions[0].Action)
	_, _, body = computeVersionCall(
		s.T(), s.instance, s.admin, "2.51", http.MethodGet, path+"/"+listed.Actions[0].RequestID, "")
	var shown struct {
		Action struct {
			Message *string         `json:"message"`
			Events  []recordedEvent `json:"events"`
		} `json:"instanceAction"`
	}
	s.Require().NoError(json.Unmarshal(body, &shown), "%s", body)
	return shown.Action.Message, shown.Action.Events
}

func (s *crossServiceSuite) actAsAdmin(serverID, action string) {
	s.T().Helper()
	status, _, body := computeVersionCall(
		s.T(), s.instance, s.admin, "2.1", http.MethodPost, "/servers/"+serverID+"/action", action)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
}

func (s *crossServiceSuite) volumeAction(token, volumeID, action string) {
	s.T().Helper()
	status, _, body := request(s.T(), s.instance, http.MethodPost,
		volumePath+"/"+s.projectID+"/volumes/"+volumeID+"/action", action,
		map[string]string{"X-Auth-Token": token, "Content-Type": "application/json"})
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
}

func (s *crossServiceSuite) attachData(serverID, name string) string {
	s.T().Helper()
	id := createDataVolume(s.T(), s.instance, s.clients.volume, name)
	status, body := s.call("2.1", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+id+`"}}`)
	s.Require().Equal(http.StatusOK, status, "%s", body)
	return id
}

func (s *crossServiceSuite) attachmentIDs(serverID string) map[string]string {
	s.T().Helper()
	_, body := s.call("2.89", http.MethodGet, "/servers/"+serverID+"/os-volume_attachments", "")
	var listed struct {
		Attachments []resizedVolume `json:"volumeAttachments"`
	}
	s.Require().NoError(json.Unmarshal(body, &listed), "%s", body)
	ids := map[string]string{}
	for _, attachment := range listed.Attachments {
		ids[attachment.VolumeID] = attachment.AttachmentID
	}
	return ids
}

// The middle volume is refused, so only the one before it has been renewed.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6461-L6487
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L2234-L2287
func (s *crossServiceSuite) TestResizeRenewsTheVolumesBeforeTheRefusedOneAndCanBeRepeated() {
	serverID := s.boot(`"networks":"none",` + imageRoot("false"))
	root := s.onlyVolume(serverID).VolumeID
	refused, last := s.attachData(serverID, "refused"), s.attachData(serverID, "last")
	before := s.attachmentIDs(serverID)
	s.volumeAction(s.admin, refused, `{"os-reset_status":{"status":"error_extending"}}`)

	s.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)

	s.Contains(s.server(serverID).Fault.Message, "Invalid input received: Invalid volume: Volume attachments can not "+
		"be created if the volume is in an error state.")
	failed := s.attachmentIDs(serverID)
	s.NotEqual(before[root], failed[root])
	s.Equal(before[refused], failed[refused])
	s.Equal(before[last], failed[last])
	s.Equal(map[string]string{root: "reserved", refused: "error_extending", last: "in-use"}, s.volumes())

	s.volumeAction(s.admin, refused, `{"os-reset_status":{"status":"in-use"}}`)
	s.actAsAdmin(serverID, `{"os-resetState":{"state":"active"}}`)
	s.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)

	s.Equal("VERIFY_RESIZE", s.server(serverID).Status)
	s.Equal(map[string]string{root: "in-use", refused: "in-use", last: "in-use"}, s.volumes())
	_, attached := s.attachmentStatus(s.attachmentIDs(serverID)[root])
	s.Equal("attached", attached)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/volume/cinder.py#L788-L808
func (s *crossServiceSuite) TestResizeRestoresAnAttachmentThatCinderLost() {
	for _, deleted := range []bool{false, true} {
		s.SetupTest()
		serverID := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
		volumeID := s.attachData(serverID, "lost")
		mapped := s.onlyVolume(serverID)
		s.volumeAction(s.admin, volumeID, `{"os-reset_status":{"status":"available","attach_status":"detached"}}`)
		if deleted {
			status, _, body := request(s.T(), s.instance, http.MethodDelete,
				volumePath+"/"+s.projectID+"/volumes/"+volumeID, "", map[string]string{"X-Auth-Token": s.token})
			s.Require().Equal(http.StatusAccepted, status, "%s", body)
		}

		s.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)

		resized := s.server(serverID)
		if deleted {
			s.Equal("ERROR", resized.Status)
			s.Equal("Volume "+volumeID+" could not be found.", resized.Fault.Message)
			continue
		}
		s.Equal("VERIFY_RESIZE", resized.Status)
		s.Equal(map[string]string{volumeID: "in-use"}, s.volumes())
		s.Equal(mapped.MappingID, s.onlyVolume(serverID).MappingID)
		s.NotEqual(mapped.AttachmentID, s.onlyVolume(serverID).AttachmentID)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7247-L7422
func (s *crossServiceSuite) TestShelveStopsAtAVolumeThatCinderExtends() {
	for _, volumeBacked := range []bool{false, true} {
		s.SetupTest()
		prepareBootNetwork(s.T(), s.clients.network)
		source, status, event := `"imageRef":"`+fixtureImageID+`"`, "SHELVED", "compute_shelve_instance"
		vmState, power := "shelved", 4
		if volumeBacked {
			source, status, event = imageRoot("false"), "ACTIVE", "compute_shelve_offload_instance"
			vmState, power = "active", 1
		}
		serverID := s.boot(`"networks":[{"uuid":"` + fixtureNetworkID + `"}],` + source)
		volumeID := ""
		if volumeBacked {
			volumeID = s.onlyVolume(serverID).VolumeID
		} else {
			volumeID = s.attachData(serverID, "data")
		}
		before := s.attachmentIDs(serverID)
		s.extend(volumeID)

		s.act(serverID, `{"shelve":null}`, http.StatusAccepted)

		s.Equal(refusedVolumeServer{Status: status, VMState: vmState, PowerState: power, Zone: "nova"}, s.state(serverID))
		message, events := s.newest(serverID, "shelve")
		s.Require().NotNil(message)
		s.Equal("Error", *message)
		s.Equal([]recordedEvent{{event, "Error"}}, events)
		s.Equal(before, s.attachmentIDs(serverID))
		s.Equal(map[string]string{volumeID: "extending"}, s.volumes())
		port := s.devicePorts(serverID)
		s.Require().Len(port, 1)
		s.Equal("DOWN", port[0].Status)

		s.volumeAction(s.admin, volumeID, `{"os-reset_status":{"status":"in-use"}}`)
		if volumeBacked {
			s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
		} else {
			zoned, body := s.call("2.77", http.MethodPost, "/servers/"+serverID+"/action",
				`{"unshelve":{"availability_zone":"nova"}}`)
			s.Equal(http.StatusConflict, zoned, "%s", body)
			s.act(serverID, `{"unshelve":null}`, http.StatusAccepted)
			s.Equal("SHELVED", s.state(serverID).Status)
			_, events = s.newest(serverID, "unshelve")
			s.Equal([]recordedEvent{{"compute_start_instance", "Error"}}, events)
			s.actAsAdmin(serverID, `{"shelveOffload":null}`)
			_, events = s.newest(serverID, "shelveOffload")
			s.Equal([]recordedEvent{{"compute_shelve_offload_instance", "Success"}}, events)
		}
		s.Equal("SHELVED_OFFLOADED", s.state(serverID).Status)
		s.Equal(map[string]string{volumeID: "reserved"}, s.volumes())

		s.act(serverID, `{"unshelve":null}`, http.StatusAccepted)

		s.Equal("ACTIVE", s.state(serverID).Status)
		s.Equal(map[string]string{volumeID: "in-use"}, s.volumes())
		s.Equal("ACTIVE", s.devicePorts(serverID)[0].Status)
	}
}

// Another server holds the shared volume, so it stays in use when the resize
// stops at the next volume.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2446-L2470
func (s *crossServiceSuite) TestRefusedResizeKeepsASharedVolumeInUse() {
	fields := `"networks":"none","imageRef":"` + fixtureImageID + `"`
	first, second := s.boot(fields), s.boot(fields)
	shared := createMultiattachVolume(s.T(), s.instance, s.clients.volume)
	for _, serverID := range []string{first, second} {
		status, body := s.call("2.60", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
			`{"volumeAttachment":{"volumeId":"`+shared+`"}}`)
		s.Require().Equal(http.StatusOK, status, "%s", body)
	}
	refused := s.attachData(first, "refused")
	before, other := s.attachmentIDs(first), s.attachmentIDs(second)
	s.extend(refused)

	s.act(first, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)

	s.Equal("ERROR", s.server(first).Status)
	failed := s.attachmentIDs(first)
	s.NotEqual(before[shared], failed[shared])
	s.Equal(before[refused], failed[refused])
	s.Equal(other, s.attachmentIDs(second))
	_, renewed := s.attachmentStatus(failed[shared])
	s.Equal("reserved", renewed)
	s.Equal(map[string]string{shared: "in-use", refused: "extending"}, s.volumes())
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2446-L2470
func (s *crossServiceSuite) TestReservingAVolumeAgainForItsServerKeepsItInUse() {
	serverID := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	volumeID := s.attachData(serverID, "data")

	status, _, body := request(s.T(), s.instance, http.MethodPost,
		volumePath+"/"+s.projectID+"/attachments",
		`{"attachment":{"volume_uuid":"`+volumeID+`","instance_uuid":"`+serverID+`"}}`,
		map[string]string{
			"X-Auth-Token": s.token, "Content-Type": "application/json", "OpenStack-API-Version": "volume 3.27",
		})

	s.Require().Equal(http.StatusOK, status, "%s", body)
	s.Equal(map[string]string{volumeID: "in-use"}, s.volumes())
}
