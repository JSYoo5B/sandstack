package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/suite"
)

const (
	nfsShareID    = "0b6f6a51-6c4e-4f43-9f0a-1f2a3b4c5d01"
	cephShareID   = "0b6f6a51-6c4e-4f43-9f0a-1f2a3b4c5d02"
	otherShareID  = "0b6f6a51-6c4e-4f43-9f0a-1f2a3b4c5d03"
	publicShareID = "0b6f6a51-6c4e-4f43-9f0a-1f2a3b4c5d04"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_shares.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/share_management.py
type serverSharesSuite struct {
	suite.Suite
	instance *httptest.Server
	admin    string
	member   string
}

func TestNovaServerShares(t *testing.T) { suite.Run(t, new(serverSharesSuite)) }

func (s *serverSharesSuite) SetupTest() {
	s.instance = startServerWithSecondFixture(s.T(), "")
	_, projectID := primaryComputeToken(s.T(), s.instance)
	s.admin = computeRoleToken(s.T(), s.instance, projectID, "admin")
	s.member = computeRoleToken(s.T(), s.instance, projectID, "member")
	createWireFlavor(s.T(), s.instance, s.admin, `{"flavor":{"id":"shared","name":"shared","ram":512,"vcpus":1,"disk":1}}`)
	status, _, body := s.call(s.admin, http.MethodPost, "/flavors/shared/os-extra_specs",
		`{"extra_specs":{"hw:mem_page_size":"large"}}`)
	s.Require().Equal(http.StatusOK, status, "%s", body)
}

func (s *serverSharesSuite) call(token, method, path, body string) (int, http.Header, []byte) {
	s.T().Helper()
	return computeVersionCall(s.T(), s.instance, token, "2.97", method, path, body)
}

func (s *serverSharesSuite) control(method, shareID, body string) (int, []byte) {
	s.T().Helper()
	status, _, response := request(s.T(), s.instance, method, "/_sandstack/shares/"+shareID, body,
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	return status, response
}

func (s *serverSharesSuite) putShare(shareID, body string) {
	s.T().Helper()
	status, response := s.control(http.MethodPut, shareID, body)
	s.Require().Equal(http.StatusNoContent, status, "%s", response)
}

func (s *serverSharesSuite) otherProject() string {
	s.T().Helper()
	return routerProjectID(s.T(), authenticateSecond(s.T(), s.instance))
}

func (s *serverSharesSuite) accessRules(shareID string) []map[string]string {
	s.T().Helper()
	status, body := s.control(http.MethodGet, shareID, "")
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var shown struct {
		Share struct {
			AccessRules []map[string]string `json:"access_rules"`
		} `json:"share"`
	}
	s.Require().NoError(json.Unmarshal(body, &shown))
	return shown.Share.AccessRules
}

func (s *serverSharesSuite) boot(flavorID string) string {
	s.T().Helper()
	status, _, body := s.call(s.member, http.MethodPost, "/servers", `{"server":{"name":"guest","imageRef":"`+
		fixtureImageID+`","flavorRef":"`+flavorID+`","networks":"none"}}`)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	var id string
	s.Require().NoError(json.Unmarshal(decodeComputeObject(s.T(), body, "server")["id"], &id))
	return id
}

func (s *serverSharesSuite) act(serverID, action string) {
	s.T().Helper()
	status, _, body := s.call(s.admin, http.MethodPost, "/servers/"+serverID+"/action", action)
	s.Require().Contains([]int{http.StatusOK, http.StatusAccepted}, status, "%s: %s", action, body)
}

func (s *serverSharesSuite) stopped() string {
	s.T().Helper()
	id := s.boot("shared")
	s.act(id, `{"os-stop":null}`)
	return id
}

func (s *serverSharesSuite) attach(serverID, shareID string) {
	s.T().Helper()
	status, _, body := s.call(s.member, http.MethodPost, "/servers/"+serverID+"/shares",
		`{"share":{"share_id":"`+shareID+`"}}`)
	s.Require().Equal(http.StatusCreated, status, "%s", body)
}

func (s *serverSharesSuite) shareStatus(serverID, shareID string) string {
	s.T().Helper()
	status, _, body := s.call(s.member, http.MethodGet, "/servers/"+serverID+"/shares/"+shareID, "")
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var value string
	s.Require().NoError(json.Unmarshal(decodeComputeObject(s.T(), body, "share")["status"], &value))
	return value
}

func (s *serverSharesSuite) serverStatus(serverID string) string {
	s.T().Helper()
	status, _, body := s.call(s.member, http.MethodGet, "/servers/"+serverID, "")
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var value string
	s.Require().NoError(json.Unmarshal(decodeComputeObject(s.T(), body, "server")["status"], &value))
	return value
}

// newestAction returns the newest action's name and its events with results.
func (s *serverSharesSuite) newestAction(serverID string) (string, []string) {
	s.T().Helper()
	path := "/servers/" + serverID + "/os-instance-actions"
	_, _, body := s.call(s.admin, http.MethodGet, path, "")
	var listed struct {
		Actions []struct {
			Name      string `json:"action"`
			RequestID string `json:"request_id"`
		} `json:"instanceActions"`
	}
	s.Require().NoError(json.Unmarshal(body, &listed), "%s", body)
	s.Require().NotEmpty(listed.Actions)
	_, _, body = s.call(s.admin, http.MethodGet, path+"/"+listed.Actions[0].RequestID, "")
	var shown struct {
		Action struct {
			Events []struct {
				Event  string `json:"event"`
				Result string `json:"result"`
			} `json:"events"`
		} `json:"instanceAction"`
	}
	s.Require().NoError(json.Unmarshal(body, &shown), "%s", body)
	var events []string
	for _, event := range shown.Action.Events {
		events = append(events, event.Event+" "+event.Result)
	}
	return listed.Actions[0].Name, events
}

func (s *serverSharesSuite) TestAttachListShowAndDetach() {
	s.putShare(nfsShareID, "")
	id := s.stopped()
	shares := "/servers/" + id + "/shares"

	createStatus, _, created := s.call(s.member, http.MethodPost, shares,
		`{"share":{"share_id":"`+nfsShareID+`","tag":"data"}}`)
	action, events := s.newestAction(id)
	_, _, listed := s.call(s.admin, http.MethodGet, shares, "")
	_, _, shown := s.call(s.member, http.MethodGet, shares+"/"+nfsShareID, "")
	_, _, shownToAdmin := s.call(s.admin, http.MethodGet, shares+"/"+nfsShareID, "")
	rules := s.accessRules(nfsShareID)
	deleteStatus, _, deleted := s.call(s.member, http.MethodDelete, shares+"/"+nfsShareID, "")
	detachAction, detachEvents := s.newestAction(id)
	_, _, emptied := s.call(s.member, http.MethodGet, shares, "")

	s.Equal(http.StatusCreated, createStatus, "%s", created)
	s.JSONEq(`{"share":{"share_id":"`+nfsShareID+`","status":"attaching","tag":"data"}}`, string(created))
	s.Equal("attach_share", action)
	s.Equal([]string{"compute_allow_share Success"}, events)
	s.JSONEq(`{"shares":[{"share_id":"`+nfsShareID+`","status":"inactive","tag":"data"}]}`, string(listed))
	s.JSONEq(`{"share":{"share_id":"`+nfsShareID+`","status":"inactive","tag":"data"}}`, string(shown))
	full := decodeComputeObject(s.T(), shownToAdmin, "share")
	s.Equal(`"192.0.2.10:/shares/share-`+nfsShareID+`"`, string(full["export_location"]))
	s.NotEmpty(full["uuid"])
	s.Equal([]map[string]string{{
		"access_type": "ip", "access_to": "127.0.0.1", "access_level": "rw", "state": "active",
		"lock_reason": "Lock by nova for instance " + id,
	}}, rules)
	s.Equal(http.StatusOK, deleteStatus)
	s.Empty(deleted)
	s.Equal("detach_share", detachAction)
	s.Equal([]string{"compute_deny_share Success"}, detachEvents)
	s.JSONEq(`{"shares":[]}`, string(emptied))
	s.Empty(s.accessRules(nfsShareID))
}

func (s *serverSharesSuite) TestRefusals() {
	s.putShare(nfsShareID, "")
	s.putShare(cephShareID, `{"share_proto":"CEPHFS"}`)
	s.putShare(otherShareID, `{"project_id":"`+s.otherProject()+`"}`)
	busy, unexported, unsupported := "0b6f6a51-6c4e-4f43-9f0a-1f2a3b4c5d05",
		"0b6f6a51-6c4e-4f43-9f0a-1f2a3b4c5d06", "0b6f6a51-6c4e-4f43-9f0a-1f2a3b4c5d07"
	s.putShare(busy, `{"status":"extending"}`)
	s.putShare(unexported, `{"export_location":null}`)
	s.putShare(unsupported, `{"share_proto":"GLUSTERFS"}`)
	running, plain, id := s.boot("shared"), s.boot("1"), s.stopped()
	s.act(plain, `{"os-stop":null}`)
	s.attach(id, nfsShareID)
	body := func(shareID string) string { return `{"share":{"share_id":"` + shareID + `"}}` }
	tests := []struct {
		method, server, share, body string
		status                      int
		kind, message               string
	}{
		{http.MethodPost, running, "", body(nfsShareID), 409, "conflictingRequest",
			"Cannot 'create share' instance " + running + " while it is in vm_state active"},
		{http.MethodDelete, running, "/" + nfsShareID, "", 409, "conflictingRequest",
			"Cannot 'delete share' instance " + running + " while it is in vm_state active"},
		{http.MethodPost, plain, "", body(nfsShareID), 409, "conflictingRequest",
			"Feature not supported because either compute or instance are not configured correctly."},
		{http.MethodPost, id, "", body(otherShareID), 404, "itemNotFound",
			"Share " + otherShareID + " could not be found."},
		{http.MethodPost, id, "", body(busy), 409, "conflictingRequest",
			"Share " + busy + " is in 'extending' status instead of 'available' status."},
		{http.MethodPost, id, "", body(unexported), 409, "conflictingRequest",
			"Share " + unexported + " export location is missing."},
		{http.MethodPost, id, "", body(unsupported), 409, "conflictingRequest",
			"Share protocol GLUSTERFS is not supported."},
		{http.MethodPost, id, "", body(nfsShareID), 409, "conflictingRequest",
			"Share '" + nfsShareID + "' or tag '" + nfsShareID + "' already associated to this server."},
		{http.MethodPost, id, "", `{"share":{"share_id":"` + cephShareID + `","tag":"` + nfsShareID + `"}}`, 409,
			"conflictingRequest",
			"Share '" + cephShareID + "' or tag '" + nfsShareID + "' already associated to this server."},
		{http.MethodGet, id, "/" + cephShareID, "", 404, "itemNotFound",
			"Share " + cephShareID + " could not be found."},
		{http.MethodDelete, id, "/" + cephShareID, "", 404, "itemNotFound",
			"Share " + cephShareID + " could not be found."},
		{http.MethodGet, "missing", "", "", 404, "itemNotFound", "Instance missing could not be found."},
		{http.MethodPost, id, "", `{"share":{}}`, 400, "badRequest",
			"Invalid input for field/attribute share. Value: {}. 'share_id' is a required property"},
		{http.MethodGet, id, "?limit=1", "", 400, "badRequest",
			"Additional properties are not allowed ('limit' was unexpected)"},
	}

	for _, test := range tests {
		status, headers, response := s.call(s.member, test.method, "/servers/"+test.server+"/shares"+test.share,
			test.body)

		requireNovaMessage(s.T(), test.status, test.kind, test.message, status, headers, response)
	}
	adminStatus, _, response := s.call(s.admin, http.MethodPost, "/servers/"+id+"/shares", body(otherShareID))
	s.Equal(http.StatusCreated, adminStatus, "%s", response)
	older, _, _ := computeVersionCall(s.T(), s.instance, s.member, "2.96", http.MethodGet,
		"/servers/"+id+"/shares", "")
	s.Equal(http.StatusNotFound, older)
}

func (s *serverSharesSuite) TestPublicShareAndReader() {
	s.putShare(publicShareID, `{"project_id":"`+s.otherProject()+`","is_public":true}`)
	id := s.stopped()
	_, projectID := primaryComputeToken(s.T(), s.instance)
	reader := computeRoleToken(s.T(), s.instance, projectID, "reader")
	s.attach(id, publicShareID)

	listStatus, _, _ := s.call(reader, http.MethodGet, "/servers/"+id+"/shares", "")
	detachStatus, headers, response := s.call(reader, http.MethodDelete, "/servers/"+id+"/shares/"+publicShareID, "")

	s.Equal(http.StatusOK, listStatus)
	requireNovaMessage(s.T(), http.StatusForbidden, "forbidden",
		"Policy doesn't allow os_compute_api:os-server-shares:delete to be performed.",
		detachStatus, headers, response)
}

func (s *serverSharesSuite) TestPowerActionsChangeShareStatus() {
	s.putShare(nfsShareID, "")
	id := s.stopped()
	s.attach(id, nfsShareID)
	steps := []struct{ action, status string }{
		{`{"os-start":null}`, "active"},
		{`{"pause":null}`, "active"},
		{`{"unpause":null}`, "active"},
		{`{"reboot":{"type":"SOFT"}}`, "active"},
		{`{"os-stop":null}`, "inactive"},
		{`{"reboot":{"type":"HARD"}}`, "active"},
		{`{"resize":{"flavorRef":"1"}}`, "inactive"},
		{`{"revertResize":null}`, "inactive"},
		{`{"rescue":null}`, "inactive"},
		{`{"unrescue":null}`, "inactive"},
	}

	for _, step := range steps {
		s.act(id, step.action)

		s.Equal(step.status, s.shareStatus(id, nfsShareID), step.action)
	}
	s.Len(s.accessRules(nfsShareID), 1)
}

func (s *serverSharesSuite) TestActionsRefusedWhileSharesAreAttached() {
	s.putShare(nfsShareID, "")
	id := s.stopped()
	s.attach(id, nfsShareID)

	for _, action := range []string{
		`{"suspend":null}`, `{"shelve":null}`,
		`{"os-migrateLive":{"host":null,"block_migration":"auto"}}`, `{"evacuate":{}}`,
	} {
		status, headers, response := s.call(s.admin, http.MethodPost, "/servers/"+id+"/action", action)

		requireNovaMessage(s.T(), http.StatusConflict, "conflictingRequest",
			"Feature not supported with instances that have shares.", status, headers, response)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/share_management.py#L117-L145
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/exception.py#L771-L774
func (s *serverSharesSuite) TestAccessRuleInErrorLeavesTheShareInError() {
	s.putShare(nfsShareID, `{"access_state":"error"}`)
	id := s.stopped()

	status, headers, body := s.call(s.member, http.MethodPost, "/servers/"+id+"/shares",
		`{"share":{"share_id":"`+nfsShareID+`"}}`)
	s.Require().Equal(http.StatusCreated, status, "%s", body)

	s.Equal("error", s.shareStatus(id, nfsShareID))
	_, steps := shownActionSteps(s.T(), s.instance, s.admin, id, headers.Get("X-Openstack-Request-Id"))
	s.Equal([]actionStep{{"compute_allow_share", "Error", "Share access could not be granted to share id " +
		nfsShareID + ".\nReason: Failed to set allow policy on share, too many retries."}}, steps)
}

func (s *serverSharesSuite) TestRemovedShares() {
	s.putShare(nfsShareID, "")
	s.putShare(cephShareID, `{"share_proto":"CEPHFS"}`)
	nfs, ceph := s.stopped(), s.stopped()
	s.attach(nfs, nfsShareID)
	s.attach(ceph, cephShareID)
	for _, shareID := range []string{nfsShareID, cephShareID} {
		status, _ := s.control(http.MethodDelete, shareID, "")
		s.Require().Equal(http.StatusNoContent, status)
	}

	s.act(nfs, `{"os-start":null}`)
	s.act(ceph, `{"os-start":null}`)
	_, events := s.newestAction(ceph)

	s.Equal("ACTIVE", s.serverStatus(nfs))
	s.Equal("ERROR", s.serverStatus(ceph))
	s.Equal([]string{"compute_start_instance Error"}, events)
	status, _, response := s.call(s.member, http.MethodDelete, "/servers/"+ceph+"/shares/"+cephShareID, "")
	s.Equal(http.StatusOK, status, "%s", response)
}

func (s *serverSharesSuite) TestDeletingServersReleasesTheHostAccess() {
	s.putShare(nfsShareID, "")
	first, second := s.stopped(), s.stopped()
	s.attach(first, nfsShareID)
	s.attach(second, nfsShareID)
	remove := func(serverID string) {
		status, _, body := s.call(s.member, http.MethodDelete, "/servers/"+serverID, "")
		s.Require().Equal(http.StatusNoContent, status, "%s", body)
	}

	remove(first)
	kept := s.accessRules(nfsShareID)
	remove(second)
	_, events := s.newestAction(second)

	s.Len(kept, 1)
	s.Empty(s.accessRules(nfsShareID))
	s.Equal([]string{"compute_deny_share Success", "compute_terminate_instance Success"}, events)
}
