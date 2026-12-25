package server_test

import "net/http"

// Nova builds the guest from the ports in its cache. A port that only names the
// server as its device never enters it, since the periodic refresh is off by
// default and Neutron reports changes of compute ports only.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L2071-L2075
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conf/compute.py#L1132-L1133
func (s *crossServiceSuite) TestAPortThatNovaDoesNotKnowLeavesTheGuestAlone() {
	prepareBootNetwork(s.T(), s.clients.network)
	serverID := s.boot(`"networks":` + fixtureNetworkList + `,"imageRef":"` + fixtureImageID + `"`)
	status, _, body := request(s.T(), s.instance, http.MethodPost, "/network/v2.0/ports",
		`{"port":{"name":"foreign","network_id":"`+fixtureNetworkID+`","project_id":"`+s.projectID+
			`","device_id":"`+serverID+`"}}`,
		map[string]string{"X-Auth-Token": s.admin, "Content-Type": "application/json"})
	s.Require().Equal(http.StatusCreated, status, "%s", body)
	s.Require().Len(s.devicePorts(serverID), 2)

	for _, step := range []struct {
		action string
		status int
		want   string
	}{
		{`{"rescue":{}}`, http.StatusOK, "RESCUE"},
		{`{"unrescue":null}`, http.StatusAccepted, "ACTIVE"},
		{`{"os-stop":null}`, http.StatusAccepted, "SHUTOFF"},
		{`{"os-start":null}`, http.StatusAccepted, "ACTIVE"},
		{`{"reboot":{"type":"HARD"}}`, http.StatusAccepted, "ACTIVE"},
	} {
		s.act(serverID, step.action, step.status)

		s.Require().Equal(step.want, s.state(serverID).Status, step.action)
	}
}

func (s *crossServiceSuite) TestVolumesOfAShelvedServerSurviveItsOffload() {
	serverID, kept := s.shelvedWithoutGuest(`"none"`)
	refused := s.attachData(serverID, "refused")

	s.actAsAdmin(serverID, `{"shelveOffload":null}`)
	s.Require().Equal("SHELVED_OFFLOADED", s.state(serverID).Status)
	offloaded := s.attachmentIDs(serverID)
	status, body := s.call("2.89", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+refused+`"}}`)
	s.Require().Equal(http.StatusOK, status, "%s", body)
	s.act(serverID, `{"unshelve":null}`, http.StatusAccepted)

	s.Contains(offloaded, kept)
	s.NotContains(offloaded, refused)
	s.Equal("ACTIVE", s.state(serverID).Status)
	s.Equal(map[string]string{kept: "in-use", refused: "in-use"}, s.volumes())
	s.Len(s.attachmentIDs(serverID), 2)

	status, body = s.call("2.1", http.MethodDelete, "/servers/"+serverID, "")

	s.Require().Equal(http.StatusNoContent, status, "%s", body)
	s.Equal(map[string]string{kept: "available", refused: "available"}, s.volumes())
}

func (s *crossServiceSuite) TestDeletingAShelvedServerFreesItsVolumes() {
	serverID, kept := s.shelvedWithoutGuest(`"none"`)
	refused := s.attachData(serverID, "refused")

	status, body := s.call("2.1", http.MethodDelete, "/servers/"+serverID, "")

	s.Require().Equal(http.StatusNoContent, status, "%s", body)
	s.Equal(map[string]string{kept: "available", refused: "available"}, s.volumes())
}

// The rotation counts the images that are left, so a lost backup replaces none.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4576-L4587
func (s *crossServiceSuite) TestALostBackupRotatesNoOlderOneOut() {
	serverID := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	backup := func(name string) string {
		return `{"createBackup":{"name":"` + name + `","backup_type":"daily","rotation":1}}`
	}
	s.act(serverID, backup("older"), http.StatusAccepted)
	s.loseGuest(serverID)
	s.actAsAdmin(serverID, `{"os-resetState":{"state":"active"}}`)

	s.act(serverID, backup("lost"), http.StatusAccepted)

	imageClient := newSnapshotImageClient(s.T(), s.clients.compute.ProviderClient)
	s.Empty(imagesNamed(s.T(), imageClient, "lost"))
	s.Len(imagesNamed(s.T(), imageClient, "older"), 1)
}
