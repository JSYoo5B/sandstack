package server_test

import (
	"encoding/json"
	"net/http"
)

// bootAt creates servers as an administrator and returns the ID of the first.
func (s *crossServiceSuite) bootAt(zone, fields, hints string) string {
	s.T().Helper()
	status, _, body := computeVersionCall(s.T(), s.instance, s.admin, "2.37", http.MethodPost, "/servers",
		`{"server":{"name":"guest","flavorRef":"1","networks":"none","availability_zone":"`+zone+
			`","imageRef":"`+fixtureImageID+`"`+fields+`}`+hints+`}`)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	var id string
	s.Require().NoError(json.Unmarshal(decodeComputeObject(s.T(), body, "server")["id"], &id))
	return id
}

func (s *crossServiceSuite) changeService(action, fields string) {
	s.T().Helper()
	status, _, body := computeVersionCall(s.T(), s.instance, s.admin, "2.11", http.MethodPut,
		"/os-services/"+action, `{"host":"sandstack","binary":"nova-compute"`+fields+`}`)
	s.Require().Equal(http.StatusOK, status, "%s", body)
}

// The scheduler runs no filter for a forced host. A disabled service still has
// no allocation candidate, because the Placement query comes first.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/host_manager.py#L589-L612
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/request_filter.py#L247-L260
func (s *crossServiceSuite) TestForcedHostIgnoresAForcedDownService() {
	s.changeService("force-down", `,"forced_down":true`)
	forced, chosen := s.bootAt("nova:sandstack", "", ""), s.bootAt("nova", "", "")

	s.Equal("ACTIVE", s.state(forced).Status)
	s.Equal("ERROR", s.state(chosen).Status)

	s.changeService("disable", "")
	disabled := s.bootAt("nova:sandstack", "", "")

	s.Equal("No valid host was found. ", s.server(disabled).Fault.Message)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L1863-L1945
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2540-L2556
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2806-L2815
func (s *crossServiceSuite) TestForcedServerFailsOnTheHostOfAFullGroup() {
	status, body := s.call("2.1", http.MethodPost, "/os-server-groups",
		`{"server_group":{"name":"apart","policies":["anti-affinity"]}}`)
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var group struct {
		ServerGroup struct {
			ID string `json:"id"`
		} `json:"server_group"`
	}
	s.Require().NoError(json.Unmarshal(body, &group))
	hints := `,"os:scheduler_hints":{"group":"` + group.ServerGroup.ID + `"}`
	requireViolation := func(serverID string) {
		s.T().Helper()
		s.Equal("ERROR", s.state(serverID).Status)
		s.Equal("Anti-affinity instance group policy was violated", s.server(serverID).Fault.Message)
		_, events := s.newest(serverID, "create")
		s.Equal([]recordedEvent{{"compute__do_build_and_run_instance", "Success"}}, events)
	}

	first := s.bootAt("nova:sandstack", `,"max_count":2`, hints)

	s.Equal("ACTIVE", s.state(first).Status)
	_, body = s.call("2.1", http.MethodGet, "/servers?status=ERROR", "")
	failed := decodeComputeList(s.T(), body, "servers")
	s.Require().Len(failed, 1)
	var second string
	s.Require().NoError(json.Unmarshal(failed[0]["id"], &second))
	requireViolation(second)

	s.control("/hold-builds")
	held := s.bootAt("nova:sandstack", "", hints)
	s.Require().Equal("BUILD", s.state(held).Status)
	s.control("/servers/" + held + "/complete-create")

	requireViolation(held)
}
