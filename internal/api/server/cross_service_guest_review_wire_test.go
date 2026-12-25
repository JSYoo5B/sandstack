package server_test

import (
	"encoding/json"
	"net/http"
)

// The refusal names the power state that Nova stored, not the one it found, and
// becomes the fault of a server that is in ERROR.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L192-L216
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7117-L7150
func (s *crossServiceSuite) TestDiagnosticsNeedARunningGuest() {
	diagnostics := func(serverID, version string) (int, string) {
		s.T().Helper()
		status, _, body := computeVersionCall(
			s.T(), s.instance, s.admin, version, http.MethodGet, "/servers/"+serverID+"/diagnostics", "")
		return status, string(body)
	}
	for _, test := range []struct{ name, version, state string }{
		{"guest gone", "2.1", "running"},
		{"guest gone", "2.48", "running"},
		{"stopped", "2.1", "shutdown"},
	} {
		s.Run(test.name+" "+test.version, func() {
			s.SetupTest()
			var serverID string
			if test.name == "stopped" {
				serverID = s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
				s.act(serverID, `{"os-stop":null}`, http.StatusAccepted)
			} else {
				prepareBootNetwork(s.T(), s.clients.network)
				serverID, _ = s.bootWithRefusedShelve("")
			}

			status, body := diagnostics(serverID, test.version)

			s.Equal(http.StatusConflict, status)
			s.Contains(body,
				"Cannot 'get_diagnostics' instance "+serverID+" while it is in power state "+test.state)
			s.actAsAdmin(serverID, `{"os-resetState":{"state":"error"}}`)
			s.Equal("Instance "+serverID+" in power state "+test.state+
				". Cannot get_diagnostics while the instance is in this state.", s.server(serverID).Fault.Message)
		})
	}

	s.Run("guest created again", func() {
		s.SetupTest()
		serverID := s.boot(`"networks":"none",` + imageRoot("true"))
		volumeID := s.onlyVolume(serverID).VolumeID
		s.volumeAction(s.admin, volumeID, `{"os-reset_status":{"status":"error_extending"}}`)
		s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
		s.volumeAction(s.admin, volumeID, `{"os-reset_status":{"status":"in-use"}}`)
		status, body := diagnostics(serverID, "2.1")
		s.Require().Equal(http.StatusConflict, status, "%s", body)

		s.act(serverID, `{"reboot":{"type":"HARD"}}`, http.StatusAccepted)

		status, body = diagnostics(serverID, "2.1")
		s.Equal(http.StatusOK, status, "%s", body)
	})
}

// Only the ports are cleaned up after a violation, so the server keeps its
// volumes until it is deleted.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2540-L2556
func (s *crossServiceSuite) TestDeletingAServerRefusedByItsGroupReleasesItsVolume() {
	status, body := s.call("2.1", http.MethodPost, "/os-server-groups",
		`{"server_group":{"name":"apart-with-volumes","policies":["anti-affinity"]}}`)
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var groupID string
	s.Require().NoError(json.Unmarshal(decodeComputeObject(s.T(), body, "server_group")["id"], &groupID))
	hints := `,"os:scheduler_hints":{"group":"` + groupID + `"}`
	s.Require().Equal("ACTIVE", s.state(s.bootAt("nova:sandstack", "", hints)).Status)
	kept := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	volumeID := s.attachData(kept, "data")
	s.act(kept, `{"os-stop":null}`, http.StatusAccepted)
	status, body = s.call("2.1", http.MethodDelete, "/servers/"+kept+"/os-volume_attachments/"+volumeID, "")
	s.Require().Equal(http.StatusAccepted, status, "%s", body)

	refused := s.bootAt("nova:sandstack", `,"block_device_mapping_v2":[
		{"boot_index":0,"uuid":"`+fixtureImageID+`","source_type":"image","destination_type":"local"},
		{"boot_index":-1,"uuid":"`+volumeID+`","source_type":"volume","destination_type":"volume"}]`, hints)
	s.Require().Equal("ERROR", s.state(refused).Status)
	s.Require().NotEqual("available", s.volumes()[volumeID])
	status, body = s.call("2.1", http.MethodDelete, "/servers/"+refused, "")

	s.Equal(http.StatusNoContent, status, "%s", body)
	s.Equal(map[string]string{volumeID: "available"}, s.volumes())
}

// Nova reads a server that no cell holds yet from its build request, which any
// token finds. The policy then refuses a token that does not own the server.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3143-L3188
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/build_request.py#L172-L185
func (s *crossServiceSuite) TestPolicyRefusesOtherScopesAServerHeldInBuild() {
	domain := domainScopedComputeToken(s.T(), s.instance)
	system := issueAdminToken(s.T(), s.instance, `{"scope":"system"}`).ID
	s.control("/hold-builds")
	serverID := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	s.Require().Equal("BUILD", s.state(serverID).Status)
	path := "/servers/" + serverID

	for _, token := range []string{domain, system} {
		status, headers, body := computeCall(s.T(), s.instance, token, http.MethodGet, path, "")
		requireNovaPolicyRefusal(s.T(), "os_compute_api:servers:show", status, headers, body)
	}
	for _, call := range []struct{ rule, method, path, body string }{
		{"os_compute_api:servers:delete", http.MethodDelete, path, ""},
		{"os_compute_api:os-volumes-attachments:swap", http.MethodPut, path + "/os-volume_attachments/" + fixtureImageID,
			`{"volumeAttachment":{"volumeId":"` + fixtureImageID + `"}}`},
	} {
		status, headers, body := computeCall(s.T(), s.instance, domain, call.method, call.path, call.body)
		requireNovaPolicyRefusal(s.T(), call.rule, status, headers, body)
	}
	s.Equal("BUILD", s.state(serverID).Status)

	s.control("/servers/" + serverID + "/complete-create")

	status, _, body := computeCall(s.T(), s.instance, domain, http.MethodGet, path, "")
	s.Equal(http.StatusForbidden, status)
	s.JSONEq(`{"forbidden":{"code":403,"message":"Forbidden"}}`, string(body))
}
