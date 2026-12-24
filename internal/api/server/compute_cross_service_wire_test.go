package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/suite"
)

type crossServiceSuite struct {
	suite.Suite
	instance  *httptest.Server
	clients   bootClients
	token     string
	admin     string
	projectID string
}

func TestCrossServiceSuite(t *testing.T) {
	suite.Run(t, new(crossServiceSuite))
}

func (s *crossServiceSuite) SetupTest() {
	s.instance = startServer(s.T(), "")
	s.clients = newBootClients(s.T(), s.instance)
	s.token, s.projectID = primaryComputeToken(s.T(), s.instance)
	s.admin = computeRoleToken(s.T(), s.instance, s.projectID, "admin")
}

func (s *crossServiceSuite) control(path string) {
	s.T().Helper()
	status, _, body := request(s.T(), s.instance, http.MethodPut, "/_sandstack/compute"+path, "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	s.Require().Equal(http.StatusNoContent, status, "%s", body)
}

func (s *crossServiceSuite) call(version, method, path, body string) (int, []byte) {
	s.T().Helper()
	status, _, response := computeVersionCall(s.T(), s.instance, s.token, version, method, path, body)
	return status, response
}

func (s *crossServiceSuite) boot(fields string) string {
	s.T().Helper()
	status, body := s.call("2.37", http.MethodPost, "/servers",
		`{"server":{"name":"guest","flavorRef":"1",`+fields+`}}`)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	var id string
	s.Require().NoError(json.Unmarshal(decodeComputeObject(s.T(), body, "server")["id"], &id))
	return id
}

type crossServiceServer struct {
	Status string `json:"status"`
	Fault  struct {
		Message string `json:"message"`
	} `json:"fault"`
	Volumes []struct {
		ID string `json:"id"`
	} `json:"os-extended-volumes:volumes_attached"`
}

func (s *crossServiceSuite) server(id string) crossServiceServer {
	s.T().Helper()
	status, body := s.call("2.1", http.MethodGet, "/servers/"+id, "")
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var response struct {
		Server crossServiceServer `json:"server"`
	}
	s.Require().NoError(json.Unmarshal(body, &response))
	return response.Server
}

func (s *crossServiceSuite) volumes() map[string]string {
	s.T().Helper()
	status, _, body := request(s.T(), s.instance, http.MethodGet, volumePath+"/"+s.projectID+"/volumes/detail", "",
		map[string]string{"X-Auth-Token": s.token})
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var listed struct {
		Volumes []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"volumes"`
	}
	s.Require().NoError(json.Unmarshal(body, &listed))
	statuses := map[string]string{}
	for _, volume := range listed.Volumes {
		statuses[volume.ID] = volume.Status
	}
	delete(statuses, fixtureVolumeID)
	return statuses
}

func (s *crossServiceSuite) createPort() string {
	s.T().Helper()
	port, err := ports.Create(s.T().Context(), s.clients.network, ports.CreateOpts{
		NetworkID: fixtureNetworkID,
	}).Extract()
	s.Require().NoError(err)
	return port.ID
}

func (s *crossServiceSuite) devicePorts(device string) []ports.Port {
	s.T().Helper()
	pages, err := ports.List(s.clients.network, ports.ListOpts{DeviceID: device}).AllPages(s.T().Context())
	s.Require().NoError(err)
	found, err := ports.ExtractPorts(pages)
	s.Require().NoError(err)
	return found
}

func imageRoot(deleteOnTermination string) string {
	return `"block_device_mapping_v2":[{"boot_index":0,"uuid":"` + fixtureImageID +
		`","source_type":"image","destination_type":"volume","volume_size":1,"delete_on_termination":` +
		deleteOnTermination + `}]`
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2906-L2998
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3340-L3368
func (s *crossServiceSuite) TestNetworkFailureComesAfterTheVolumesAreCreated() {
	for _, test := range []struct {
		name, deleteOnTermination string
		kept                      int
	}{
		{"kept", "false", 1},
		{"deleted", "true", 0},
	} {
		s.Run(test.name, func() {
			s.SetupTest()
			status, body := s.call("2.1", http.MethodPost, "/servers",
				`{"server":{"name":"guest","flavorRef":"1",`+imageRoot(test.deleteOnTermination)+`}}`)
			s.Require().Equal(http.StatusAccepted, status, "%s", body)
			var serverID string
			s.Require().NoError(json.Unmarshal(decodeComputeObject(s.T(), body, "server")["id"], &serverID))

			server := s.server(serverID)

			s.Equal("ERROR", server.Status)
			s.Equal("Build of instance "+serverID+" aborted: Network requires port_security_enabled and subnet "+
				"associated in order to apply security groups.", server.Fault.Message)
			s.Require().Len(server.Volumes, test.kept)
			expected := map[string]string{}
			for _, volume := range server.Volumes {
				expected[volume.ID] = "available"
			}
			s.Equal(expected, s.volumes())
		})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L1599-L1697
func (s *crossServiceSuite) TestUnscheduledServerHoldsNoPorts() {
	prepareBootNetwork(s.T(), s.clients.network)
	supplied := s.createPort()
	s.control("/hold-builds")
	serverID := s.boot(`"networks":[{"port":"` + supplied + `"},{"uuid":"` + fixtureNetworkID + `"}],"imageRef":"` +
		fixtureImageID + `"`)

	s.control("/servers/" + serverID + "/fail-create")

	s.Equal("ERROR", s.server(serverID).Status)
	s.Empty(s.devicePorts(serverID))
	port, err := ports.Get(s.T().Context(), s.clients.network, supplied).Extract()
	s.Require().NoError(err)
	s.Empty(port.DeviceOwner)
	s.Require().NoError(servers.Delete(s.T().Context(), s.clients.compute, serverID).ExtractErr())
	_, err = ports.Get(s.T().Context(), s.clients.network, supplied).Extract()
	s.Require().NoError(err)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5408-L5435
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2694-L2732
func (s *crossServiceSuite) TestDetachFromAnOffloadedServerHonorsDeleteOnTermination() {
	serverID := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	attachments := "/servers/" + serverID + "/os-volume_attachments"
	attach := func(name, deleteOnTermination string) string {
		id := createDataVolume(s.T(), s.instance, s.clients.volume, name)
		status, body := s.call("2.79", http.MethodPost, attachments,
			`{"volumeAttachment":{"volumeId":"`+id+`","delete_on_termination":`+deleteOnTermination+`}}`)
		s.Require().Equal(http.StatusOK, status, "%s", body)
		return id
	}
	early := attach("early", "true")
	removed := attach("removed", "true")
	kept := attach("kept", "false")
	status, body := s.call("2.79", http.MethodDelete, attachments+"/"+early, "")
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	status, body = s.call("2.79", http.MethodPost, "/servers/"+serverID+"/action", `{"shelve":null}`)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)

	for _, id := range []string{removed, kept} {
		status, body = s.call("2.79", http.MethodDelete, attachments+"/"+id, "")
		s.Require().Equal(http.StatusAccepted, status, "%s", body)
	}

	s.Equal(map[string]string{early: "available", kept: "available"}, s.volumes())
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L1834-L1858
func (s *crossServiceSuite) TestDeleteRemovesThePortsNeutronListsForTheServer() {
	prepareBootNetwork(s.T(), s.clients.network)
	serverID := s.boot(`"networks":[{"uuid":"` + fixtureNetworkID + `"},{"uuid":"` + fixtureNetworkID +
		`"}],"imageRef":"` + fixtureImageID + `"`)
	created := s.devicePorts(serverID)
	s.Require().Len(created, 2)
	marked := s.createPort()
	service := imagePolicyToken(s.T(), s.instance, s.projectID, "service")
	for portID, device := range map[string]string{marked: serverID, created[0].ID: ""} {
		status, body := networkPolicySend(s.T(), s.instance, http.MethodPut, portsPath+"/"+portID,
			`{"port":{"device_id":"`+device+`"}}`, service)
		s.Require().Equal(http.StatusOK, status, "%s", body)
	}

	s.Require().NoError(servers.Delete(s.T().Context(), s.clients.compute, serverID).ExtractErr())

	_, err := ports.Get(s.T().Context(), s.clients.network, created[0].ID).Extract()
	s.Require().NoError(err)
	s.Empty(s.devicePorts(serverID))
	_, err = ports.Get(s.T().Context(), s.clients.network, marked).Extract()
	s.Require().ErrorContains(err, "404")
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2215-L2240
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2956-L2962
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/volume/cinder.py#L276-L289
func (s *crossServiceSuite) TestVolumeQuotaRefusalIsTheBuildFault() {
	status, _, body := request(s.T(), s.instance, http.MethodPut,
		volumePath+"/"+s.projectID+"/os-quota-sets/"+s.projectID, `{"quota_set":{"volumes":1}}`,
		map[string]string{"X-Auth-Token": s.admin})
	s.Require().Equal(http.StatusOK, status, "%s", body)

	serverID := s.boot(`"networks":"none",` + imageRoot("true"))

	server := s.server(serverID)
	s.Equal("ERROR", server.Status)
	s.Equal("Build of instance "+serverID+" aborted: VolumeLimitExceeded: Maximum number of volumes allowed (1) "+
		"exceeded for quota 'volumes'.", server.Fault.Message)
	s.Empty(server.Volumes)
	s.Empty(s.volumes())
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/volume_attachments.py#L416-L428
func (s *crossServiceSuite) TestRootVolumeWithoutACinderAttachmentStaysTheRoot() {
	serverID := s.boot(`"networks":"none",` + imageRoot("false"))
	attached := s.server(serverID).Volumes
	s.Require().Len(attached, 1)
	status, _, body := request(s.T(), s.instance, http.MethodPost,
		volumePath+"/"+s.projectID+"/volumes/"+attached[0].ID+"/action",
		`{"os-reset_status":{"status":"available","attach_status":"detached"}}`,
		map[string]string{"X-Auth-Token": s.admin})
	s.Require().Equal(http.StatusAccepted, status, "%s", body)

	status, body = s.call("2.1", http.MethodDelete, "/servers/"+serverID+"/os-volume_attachments/"+attached[0].ID, "")

	s.Equal(http.StatusBadRequest, status, "%s", body)
	s.JSONEq(`{"badRequest":{"code":400,"message":"Cannot detach a root device volume"}}`, string(body))
	s.Equal(attached, s.server(serverID).Volumes)
}
