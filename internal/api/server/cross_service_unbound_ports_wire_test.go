package server_test

import (
	"encoding/json"
	"net/http"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
)

// bootWithRefusedShelve shelves a volume-backed server while Cinder refuses its
// root volume, which leaves the server on its host with unbound ports.
func (s *crossServiceSuite) bootWithRefusedShelve(before string) (serverID, volumeID string) {
	s.T().Helper()
	serverID = s.boot(`"networks":[{"uuid":"` + fixtureNetworkID + `"}],` + imageRoot("true"))
	volumeID = s.onlyVolume(serverID).VolumeID
	if before != "" {
		s.act(serverID, before, http.StatusAccepted)
	}
	s.volumeAction(s.admin, volumeID, `{"os-reset_status":{"status":"error_extending"}}`)
	s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
	s.Require().Equal("DOWN", s.devicePorts(serverID)[0].Status)
	return serverID, volumeID
}

// Both create the guest again with the ports as they are, and only the reboot
// puts the server in ERROR.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3544-L3605
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4517-L4549
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/vif.py#L595-L638
func (s *crossServiceSuite) TestPoweringOnFailsUntilTheRefusedShelveIsRepeated() {
	for _, test := range []struct {
		before, action, recorded, event, status string
	}{
		{`{"os-stop":null}`, `{"os-start":null}`, "start", "compute_start_instance", "SHUTOFF"},
		{"", `{"reboot":{"type":"HARD"}}`, "reboot", "compute_reboot_instance", "ERROR"},
	} {
		s.SetupTest()
		prepareBootNetwork(s.T(), s.clients.network)
		serverID, volumeID := s.bootWithRefusedShelve(test.before)

		s.act(serverID, test.action, http.StatusAccepted)

		s.Equal(test.status, s.state(serverID).Status)
		message, events := s.newest(serverID, test.recorded)
		s.Require().NotNil(message)
		s.Equal("Error", *message)
		s.Equal([]recordedEvent{{test.event, "Error"}}, events)
		s.Equal("DOWN", s.devicePorts(serverID)[0].Status)

		s.volumeAction(s.admin, volumeID, `{"os-reset_status":{"status":"in-use"}}`)
		s.actAsAdmin(serverID, `{"os-resetState":{"state":"active"}}`)
		s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
		s.act(serverID, `{"unshelve":null}`, http.StatusAccepted)
		s.act(serverID, `{"reboot":{"type":"HARD"}}`, http.StatusAccepted)

		s.Equal("ACTIVE", s.state(serverID).Status)
		s.Equal("ACTIVE", s.devicePorts(serverID)[0].Status)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2545-L2560
func (s *crossServiceSuite) TestDeletingAfterARefusedShelveLeavesNothingBehind() {
	prepareBootNetwork(s.T(), s.clients.network)
	volumeBacked, _ := s.bootWithRefusedShelve("")
	imageBacked := s.boot(`"networks":[{"uuid":"` + fixtureNetworkID + `"}],"imageRef":"` + fixtureImageID + `"`)
	data := s.attachData(imageBacked, "data")
	s.volumeAction(s.admin, data, `{"os-reset_status":{"status":"error_extending"}}`)
	s.act(imageBacked, `{"shelve":null}`, http.StatusAccepted)
	imageClient := newSnapshotImageClient(s.T(), s.clients.compute.ProviderClient)
	s.Require().Len(imagesNamed(s.T(), imageClient, "guest-shelved"), 1)

	for _, serverID := range []string{volumeBacked, imageBacked} {
		status, body := s.call("2.1", http.MethodDelete, "/servers/"+serverID, "")
		s.Require().Equal(http.StatusNoContent, status, "%s", body)
		s.Empty(s.devicePorts(serverID))
	}

	s.Equal(map[string]string{data: "available"}, s.volumes())
	s.Empty(imagesNamed(s.T(), imageClient, "guest-shelved"))
}

// The failed unshelve puts the server in ERROR, but it is still offloaded and
// has no availability zone. The port is looked up before the address.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L1068-L1090
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L2725-L2756
func (s *crossServiceSuite) TestFloatingIPIsRefusedAfterAnUnshelveWithoutItsImage() {
	prepareBootNetwork(s.T(), s.clients.network)
	serverID := s.boot(`"networks":[{"uuid":"` + fixtureNetworkID + `"}],"imageRef":"` + fixtureImageID + `"`)
	s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
	imageClient := newSnapshotImageClient(s.T(), s.clients.compute.ProviderClient)
	shelved := imagesNamed(s.T(), imageClient, "guest-shelved")
	s.Require().Len(shelved, 1)
	s.Require().NoError(images.Delete(s.T().Context(), imageClient, shelved[0].ID).ExtractErr())
	s.act(serverID, `{"unshelve":null}`, http.StatusAccepted)
	s.Require().Equal("ERROR", s.state(serverID).Status)

	status, body := s.call("2.1", http.MethodPost, "/servers/"+serverID+"/action",
		`{"addFloatingIp":{"address":"198.51.100.200"}}`)

	s.Equal(http.StatusBadRequest, status, "%s", body)
	s.Contains(string(body), "Error: Fixed IP not found for address "+
		s.devicePorts(serverID)[0].FixedIPs[0].IPAddress+".")
}

// The failed restore leaves the server SOFT_DELETED without a deletion time, so
// the next reclaim deletes it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2844-L2853
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3658-L3681
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L11444-L11448
func (s *softDeleteSuite) TestRestoreFailsWithThePortsOfARefusedShelve() {
	id := s.boot()
	_, err := volumeattach.Create(s.T().Context(), s.clients.compute, id, volumeattach.CreateOpts{
		VolumeID: fixtureVolumeID,
	}).Extract()
	s.Require().NoError(err)
	_, projectID := primaryComputeToken(s.T(), s.instance)
	status, _, body := request(s.T(), s.instance, http.MethodPost,
		volumePath+"/"+projectID+"/volumes/"+fixtureVolumeID+"/action",
		`{"os-reset_status":{"status":"error_extending"}}`,
		map[string]string{"X-Auth-Token": s.admin, "Content-Type": "application/json"})
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	status, body = s.call(s.token, http.MethodPost, "/servers/"+id+"/action", `{"shelve":null}`)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	s.remove(id)

	status, body = s.call(s.admin, http.MethodPost, "/servers/"+id+"/action", `{"restore":null}`)

	s.Equal(http.StatusAccepted, status, "%s", body)
	_, err = servers.Get(s.T().Context(), s.clients.compute, id).Extract()
	s.True(gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, _, body = computeVersionCall(
		s.T(), s.instance, s.token, "2.21", http.MethodGet, "/servers/"+id+"/os-instance-actions", "")
	var listed struct {
		Actions []struct {
			Action  string `json:"action"`
			Message string `json:"message"`
		} `json:"instanceActions"`
	}
	s.Require().NoError(json.Unmarshal(body, &listed))
	s.Require().NotEmpty(listed.Actions)
	s.Equal("restore", listed.Actions[0].Action)
	s.Equal("Error", listed.Actions[0].Message)
	s.Empty(serverPorts(s.T(), s.clients.network, id))
}
