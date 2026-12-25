package server_test

import (
	"encoding/json"
	"net/http"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
)

// The workflows of these tests come from Nova's functional tests.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/tests/functional/test_servers.py#L527-L564
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/tests/functional/test_images.py
func (s *crossServiceSuite) TestAShelvedServerRefusesMetadataAndSnapshots() {
	serverID, _ := s.shelvedWithoutGuest(`"none"`)
	for _, test := range []struct{ method, path, body, action string }{
		{http.MethodPost, "/metadata", `{"metadata":{"key":"value"}}`, "update_server_metadata"},
		{http.MethodPost, "/action", `{"createImage":{"name":"refused"}}`, "create_image"},
	} {
		status, body := s.call("2.1", test.method, "/servers/"+serverID+test.path, test.body)

		s.Equal(http.StatusConflict, status, test.path)
		s.Contains(string(body), "while it is in vm_state shelved", test.path)
	}
	s.Empty(imagesNamed(s.T(), newSnapshotImageClient(s.T(), s.clients.compute.ProviderClient), "refused"))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/tests/functional/wsgi/test_interfaces.py
func (s *crossServiceSuite) TestASuspendedServerKeepsItsInterface() {
	prepareBootNetwork(s.T(), s.clients.network)
	serverID := s.boot(`"networks":` + fixtureNetworkList + `,"imageRef":"` + fixtureImageID + `"`)
	attached := s.devicePorts(serverID)
	s.Require().Len(attached, 1)
	s.act(serverID, `{"suspend":null}`, http.StatusAccepted)

	status, body := s.call("2.1", http.MethodDelete, "/servers/"+serverID+"/os-interface/"+attached[0].ID, "")

	s.Equal(http.StatusConflict, status)
	s.Contains(string(body), "while it is in vm_state suspended")
	port, err := ports.Get(s.T().Context(), s.clients.network, attached[0].ID).Extract()
	s.Require().NoError(err)
	s.Equal(serverID, port.DeviceID)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/tests/functional/test_servers.py#L2274-L2309
func (s *crossServiceSuite) TestAPrivateFlavorOfOthersCannotBeUsedForAResize() {
	status, _, body := computeVersionCall(s.T(), s.instance, s.admin, "2.1", http.MethodPost, "/flavors",
		`{"flavor":{"id":"private","name":"private","ram":1024,"vcpus":1,"disk":10,"os-flavor-access:is_public":false}}`)
	s.Require().Equal(http.StatusOK, status, "%s", body)
	serverID := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)

	s.act(serverID, `{"resize":{"flavorRef":"private"}}`, http.StatusBadRequest)

	s.Equal("ACTIVE", s.state(serverID).Status)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/tests/functional/regressions/test_bug_1849409.py
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/tests/functional/wsgi/test_servers.py
func (s *crossServiceSuite) TestListsContinueAfterDeletedAndUnscheduledServers() {
	list := func(query string) []string {
		status, _, body := computeVersionCall(
			s.T(), s.instance, s.admin, "2.1", http.MethodGet, "/servers?"+query, "")
		s.Require().Equal(http.StatusOK, status, "%s", body)
		var listed struct {
			Servers []struct {
				ID string `json:"id"`
			} `json:"servers"`
		}
		s.Require().NoError(json.Unmarshal(body, &listed))
		ids := []string{}
		for _, server := range listed.Servers {
			ids = append(ids, server.ID)
		}
		return ids
	}
	deleted := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	status, _ := s.call("2.1", http.MethodDelete, "/servers/"+deleted, "")
	s.Require().Equal(http.StatusNoContent, status)
	s.control("/hold-builds")
	building := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)

	s.Equal([]string{deleted}, list("deleted=True"))
	s.Empty(list("deleted=True&marker=" + deleted))
	s.Empty(list("marker=" + building + "&ip=192.168.159.150"))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/tests/functional/wsgi/test_secgroup.py
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/tests/functional/regressions/test_bug_1522536.py
func (s *crossServiceSuite) TestMalformedServerRequestsAreRefusedCleanly() {
	created, _ := s.call("2.1", http.MethodPost, "/servers", `{"server":{"name":"guest","flavorRef":"1","imageRef":"`+
		fixtureImageID+`","security_groups":{"name":"sec"}}}`)
	shown, _ := s.call("2.1", http.MethodGet, "/servers/1", "")

	s.Equal(http.StatusBadRequest, created)
	s.Equal(http.StatusNotFound, shown)
}
