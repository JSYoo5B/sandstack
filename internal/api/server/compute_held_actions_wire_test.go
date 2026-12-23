package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/instanceactions"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/suite"
)

type heldActionSuite struct {
	suite.Suite
	instance *httptest.Server
	clients  bootClients
	serverID string
}

func TestHeldActionSuite(t *testing.T) {
	suite.Run(t, new(heldActionSuite))
}

func (s *heldActionSuite) SetupTest() {
	s.instance = startServer(s.T(), "")
	s.clients = newBootClients(s.T(), s.instance)
	prepareBootNetwork(s.T(), s.clients.network)
	created, err := servers.Create(s.T().Context(), s.clients.compute, servers.CreateOpts{
		Name: "web", FlavorRef: "1", ImageRef: fixtureImageID,
	}, nil).Extract()
	s.Require().NoError(err)
	s.serverID = created.ID
	s.Require().Equal(http.StatusNoContent, s.control(http.MethodPut, "/hold-actions"))
}

func (s *heldActionSuite) control(method, path string) int {
	status, _, _ := request(s.T(), s.instance, method, "/_sandstack/compute"+path, "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	return status
}

func (s *heldActionSuite) finish(outcome string) int {
	return s.control(http.MethodPut, "/servers/"+s.serverID+"/"+outcome)
}

func (s *heldActionSuite) act(body string) (int, []byte) {
	status, _, response := computeVersionCall(s.T(), s.instance, s.clients.compute.ProviderClient.Token(),
		"2.1", http.MethodPost, "/servers/"+s.serverID+"/action", body)
	return status, response
}

func (s *heldActionSuite) accept(body string) {
	status, response := s.act(body)
	s.Require().Less(status, 300, "%s", response)
}

func (s *heldActionSuite) server() *servers.Server {
	server, err := servers.Get(s.T().Context(), s.clients.compute, s.serverID).Extract()
	s.Require().NoError(err)
	return server
}

func (s *heldActionSuite) expect(status, vmState, taskState string, power servers.PowerState) {
	server := s.server()
	s.Equal(status, server.Status)
	s.Equal(vmState, server.VmState)
	s.Equal(taskState, server.TaskState)
	s.Equal(power, server.PowerState)
}

func (s *heldActionSuite) TestActionsStayInNovasTransientStates() {
	type state struct {
		status, vm, task string
		power            servers.PowerState
	}
	active := state{"ACTIVE", "active", "", servers.RUNNING}
	stopped := state{"SHUTOFF", "stopped", "", servers.SHUTDOWN}
	held := func(from state, status, task string) state {
		return state{status, from.vm, task, from.power}
	}
	resized := state{"VERIFY_RESIZE", "resized", "", servers.RUNNING}
	rebuild := `{"rebuild":{"imageRef":"` + fixtureImageID + `"}}`

	for _, step := range []struct {
		body         string
		during, then state
	}{
		{`{"reboot":{"type":"SOFT"}}`, held(active, "REBOOT", "rebooting"), active},
		{`{"reboot":{"type":"HARD"}}`, held(active, "HARD_REBOOT", "rebooting_hard"), active},
		{rebuild, held(active, "REBUILD", "rebuilding"), active},
		{`{"changePassword":{"adminPass":"example"}}`, held(active, "PASSWORD", "updating_password"), active},
		{`{"pause":null}`, held(active, "ACTIVE", "pausing"), state{"PAUSED", "paused", "", servers.PAUSED}},
		{`{"unpause":null}`, state{"PAUSED", "paused", "unpausing", servers.PAUSED}, active},
		{`{"suspend":null}`, held(active, "ACTIVE", "suspending"),
			state{"SUSPENDED", "suspended", "", servers.SHUTDOWN}},
		{`{"resume":null}`, state{"SUSPENDED", "suspended", "resuming", servers.SHUTDOWN}, active},
		{`{"rescue":null}`, held(active, "ACTIVE", "rescuing"), state{"RESCUE", "rescued", "", servers.RUNNING}},
		{`{"unrescue":null}`, state{"RESCUE", "rescued", "unrescuing", servers.RUNNING}, active},
		{`{"os-stop":null}`, held(active, "ACTIVE", "powering-off"), stopped},
		{rebuild, held(stopped, "REBUILD", "rebuilding"), stopped},
		{`{"os-start":null}`, held(stopped, "SHUTOFF", "powering-on"), active},
		{`{"resize":{"flavorRef":"2"}}`, held(active, "RESIZE", "resize_prep"), resized},
		{`{"revertResize":null}`, held(resized, "REVERT_RESIZE", "resize_reverting"), active},
		{`{"resize":{"flavorRef":"2"}}`, held(active, "RESIZE", "resize_prep"), resized},
		{`{"confirmResize":null}`, resized, active},
		{`{"migrate":null}`, held(active, "RESIZE", "resize_prep"), active},
		{`{"shelve":null}`, held(active, "ACTIVE", "shelving"),
			state{"SHELVED_OFFLOADED", "shelved_offloaded", "", servers.SHUTDOWN}},
		{`{"unshelve":null}`,
			state{"SHELVED_OFFLOADED", "shelved_offloaded", "unshelving", servers.SHUTDOWN}, active},
	} {
		if step.body == `{"migrate":null}` {
			s.Require().NoError(servers.Migrate(s.T().Context(),
				adminComputeClient(s.T(), s.instance, "2.1"), s.serverID).ExtractErr())
		} else {
			s.accept(step.body)
		}
		s.expect(step.during.status, step.during.vm, step.during.task, step.during.power)

		s.Require().Equal(http.StatusNoContent, s.finish("complete-action"), step.body)

		s.expect(step.then.status, step.then.vm, step.then.task, step.then.power)
	}
}

func (s *heldActionSuite) TestHeldActionRefusesOthersAndRecordsItsOutcome() {
	status, headers, body := computeVersionCall(s.T(), s.instance, s.clients.compute.ProviderClient.Token(),
		"2.1", http.MethodPost, "/servers/"+s.serverID+"/action", `{"os-stop":null}`)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	requestID := headers.Get("X-Openstack-Request-Id")

	for action, method := range map[string]string{
		`{"os-stop":null}`: "stop", `{"reboot":{"type":"SOFT"}}`: "reboot", `{"pause":null}`: "pause",
	} {
		status, response := s.act(action)

		s.Equal(http.StatusConflict, status)
		s.Contains(string(response),
			"Cannot '"+method+"' instance "+s.serverID+" while it is in task_state powering-off")
	}

	events := func() []instanceactions.Event {
		admin := adminComputeClient(s.T(), s.instance, "2.1")
		action, err := instanceactions.Get(s.T().Context(), admin, s.serverID, requestID).Extract()
		s.Require().NoError(err)
		s.Require().NotNil(action.Events)
		return *action.Events
	}
	s.Empty(events())

	s.Require().Equal(http.StatusNoContent, s.finish("complete-action"))

	s.Require().Len(events(), 1)
	s.Equal("compute_stop_instance", events()[0].Event)
	s.Equal("Success", events()[0].Result)
	s.False(events()[0].FinishTime.Before(events()[0].StartTime))
	s.Equal(http.StatusNoContent, s.finish("complete-action"))
	s.Equal(http.StatusConflict, s.finish("fail-action"))
}

func (s *heldActionSuite) TestFailedActionsLeaveNovasOutcome() {
	for _, step := range []struct {
		body, status, message string
	}{
		{`{"os-stop":null}`, "ACTIVE", ""},
		{`{"pause":null}`, "ACTIVE", ""},
		{`{"resize":{"flavorRef":"2"}}`, "ACTIVE", ""},
		{`{"reboot":{"type":"SOFT"}}`, "ERROR", "Injected action failure"},
		{`{"rebuild":{"imageRef":"` + fixtureImageID + `"}}`, "ERROR", "Injected action failure"},
		{`{"reboot":{"type":"HARD"}}`, "ERROR", "Injected action failure"},
	} {
		s.accept(step.body)

		s.Require().Equal(http.StatusNoContent, s.finish("fail-action"), step.body)

		server := s.server()
		s.Equal(step.status, server.Status, step.body)
		s.Empty(server.TaskState)
		s.Equal(step.message, server.Fault.Message)
		actions := s.actions()
		s.Equal("Error", actions[0].Message, step.body)
	}
	s.accept(`{"reboot":{"type":"HARD"}}`)
	s.Require().Equal(http.StatusNoContent, s.finish("complete-action"))
	s.expect("ACTIVE", "active", "", servers.RUNNING)
}

func (s *heldActionSuite) actions() []instanceactions.InstanceAction {
	pages, err := instanceactions.List(s.clients.compute, s.serverID, nil).AllPages(s.T().Context())
	s.Require().NoError(err)
	actions, err := instanceactions.ExtractInstanceActions(pages)
	s.Require().NoError(err)
	return actions
}

func (s *heldActionSuite) TestHardRebootAndDeleteSupersedeAHeldAction() {
	s.accept(`{"reboot":{"type":"SOFT"}}`)
	s.accept(`{"reboot":{"type":"HARD"}}`)
	s.expect("HARD_REBOOT", "active", "rebooting_hard", servers.RUNNING)

	for range 2 {
		s.Require().NoError(servers.Delete(s.T().Context(), s.clients.compute, s.serverID).ExtractErr())
	}

	s.expect("ACTIVE", "active", "deleting", servers.RUNNING)
	status, response := s.act(`{"os-stop":null}`)
	s.Equal(http.StatusConflict, status, "%s", response)
	s.Require().Equal(http.StatusNoContent, s.finish("complete-action"))
	_, err := servers.Get(s.T().Context(), s.clients.compute, s.serverID).Extract()
	s.ErrorContains(err, "404")
	s.Equal(http.StatusNotFound, s.finish("complete-action"))
}

func (s *heldActionSuite) TestConfirmResizeIsAcceptedOnce() {
	s.accept(`{"resize":{"flavorRef":"2"}}`)
	s.Require().Equal(http.StatusNoContent, s.finish("complete-action"))
	s.accept(`{"confirmResize":null}`)

	for _, action := range []string{`{"confirmResize":null}`, `{"revertResize":null}`} {
		status, response := s.act(action)

		s.Equal(http.StatusBadRequest, status)
		s.JSONEq(`{"badRequest":{"code":400,"message":"Instance has not been resized."}}`, string(response))
	}
	s.Require().Equal(http.StatusNoContent, s.finish("fail-action"))
	s.Equal("ERROR", s.server().Status)
}

func (s *heldActionSuite) TestStatusFilterMatchesTransientStatus() {
	s.accept(`{"reboot":{"type":"SOFT"}}`)

	for status, want := range map[string]int{"REBOOT": 1, "ACTIVE": 2, "HARD_REBOOT": 0, "REBUILD": 0} {
		pages, err := servers.List(s.clients.compute, servers.ListOpts{Status: status}).AllPages(s.T().Context())
		s.Require().NoError(err)
		listed, err := servers.ExtractServers(pages)
		s.Require().NoError(err)

		s.Len(listed, want, status)
	}
}

func (s *heldActionSuite) TestControlRefusalsAndReset() {
	s.Equal(http.StatusConflict, s.finish("complete-action"))
	s.Equal(http.StatusNotFound, s.control(http.MethodPut, "/servers/unknown/fail-action"))
	status, _, _ := request(s.T(), s.instance, http.MethodPut, "/_sandstack/compute/hold-actions", "", nil)
	s.Equal(http.StatusUnauthorized, status)

	s.Require().Equal(http.StatusNoContent, s.control(http.MethodDelete, "/hold-actions"))
	s.accept(`{"os-stop":null}`)
	s.expect("SHUTOFF", "stopped", "", servers.SHUTDOWN)

	s.Require().Equal(http.StatusNoContent, s.control(http.MethodPut, "/hold-actions"))
	status, _, body := request(s.T(), s.instance, http.MethodPost, "/_sandstack/reset", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	s.Require().Equal(http.StatusNoContent, status, "%s", body)
	s.clients = newBootClients(s.T(), s.instance)
	s.serverID = fixtureServerID
	s.accept(`{"os-stop":null}`)
	s.expect("SHUTOFF", "stopped", "", servers.SHUTDOWN)
}

func (s *heldActionSuite) TestImageOutcomeKeepsHeldDeletePending() {
	for _, outcome := range []string{"complete-image", "fail-image"} {
		s.SetupTest()
		s.Require().Equal(http.StatusNoContent, s.control(http.MethodPut, "/hold-images"))
		s.accept(`{"createImage":{"name":"kept"}}`)
		s.Require().NoError(servers.Delete(s.T().Context(), s.clients.compute, s.serverID).ExtractErr())

		s.Require().Equal(http.StatusNoContent, s.finish(outcome))

		s.Equal("deleting", s.server().TaskState, outcome)
		status, response := s.act(`{"os-stop":null}`)
		s.Equal(http.StatusConflict, status, "%s", response)
		s.Equal(http.StatusNoContent, s.finish("complete-action"))
	}
}

func (s *heldActionSuite) TestRepeatedOutcomeLastsUntilAnotherAction() {
	for _, outcome := range []string{"complete-action", "fail-action"} {
		s.SetupTest()
		s.accept(`{"os-stop":null}`)
		s.Require().Equal(http.StatusNoContent, s.finish(outcome))
		s.Equal(http.StatusNoContent, s.finish(outcome), outcome)
		s.Require().Equal(http.StatusNoContent, s.control(http.MethodDelete, "/hold-actions"))

		s.accept(`{"lock":null}`)

		s.Equal(http.StatusConflict, s.finish(outcome), outcome)
	}
}

func (s *heldActionSuite) TestTurningHoldsOffKeepsPendingActions() {
	s.accept(`{"reboot":{"type":"SOFT"}}`)

	s.Require().Equal(http.StatusNoContent, s.control(http.MethodDelete, "/hold-actions"))

	s.expect("REBOOT", "active", "rebooting", servers.RUNNING)
	s.Require().Equal(http.StatusNoContent, s.finish("complete-action"))
	s.expect("ACTIVE", "active", "", servers.RUNNING)
}

func (s *heldActionSuite) TestUnheldHardRebootDiscardsTheHeldAction() {
	s.accept(`{"reboot":{"type":"SOFT"}}`)
	s.Require().Equal(http.StatusNoContent, s.control(http.MethodDelete, "/hold-actions"))

	s.accept(`{"reboot":{"type":"HARD"}}`)

	s.expect("ACTIVE", "active", "", servers.RUNNING)
	s.Equal(http.StatusConflict, s.finish("complete-action"))
}

func (s *heldActionSuite) TestResetDiscardsHeldActionsAndHolding() {
	s.serverID = fixtureServerID
	s.accept(`{"os-stop":null}`)

	status, _, body := request(s.T(), s.instance, http.MethodPost, "/_sandstack/reset", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	s.Require().Equal(http.StatusNoContent, status, "%s", body)
	s.clients = newBootClients(s.T(), s.instance)

	s.expect("ACTIVE", "active", "", servers.RUNNING)
	s.Equal(http.StatusConflict, s.finish("complete-action"))
	s.accept(`{"os-stop":null}`)
	s.expect("SHUTOFF", "stopped", "", servers.SHUTDOWN)
}

func (s *heldActionSuite) TestAbandonedShelveLeavesItsQueuedImage() {
	for name, abandon := range map[string]func(){
		"delete": func() {
			s.Require().NoError(servers.Delete(s.T().Context(), s.clients.compute, s.serverID).ExtractErr())
			s.Require().Equal(http.StatusNoContent, s.finish("complete-action"))
		},
		"reset state": func() {
			status, _, body := computeCall(s.T(), s.instance, issueAdminToken(s.T(), s.instance, "").ID,
				http.MethodPost, "/servers/"+s.serverID+"/action", `{"os-resetState":{"state":"active"}}`)
			s.Require().Equal(http.StatusAccepted, status, "%s", body)
		},
		"failure": func() { s.Require().Equal(http.StatusNoContent, s.finish("fail-action")) },
	} {
		s.SetupTest()
		s.accept(`{"shelve":null}`)

		abandon()

		status, _, body := request(s.T(), s.instance, http.MethodGet, "/image/v2/images?name=web-shelved",
			"", map[string]string{"X-Auth-Token": s.clients.compute.ProviderClient.Token()})
		s.Require().Equal(http.StatusOK, status, "%s", body)
		s.Contains(string(body), `"status":"queued"`, name)
	}
}
