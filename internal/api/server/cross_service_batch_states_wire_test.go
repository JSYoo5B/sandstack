package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type listedServer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func serverNames(servers []listedServer) []string {
	names := make([]string, len(servers))
	for i, server := range servers {
		names[i] = server.Name
	}
	return names
}

// bootBatch creates count servers with one request and returns them in the
// order of their names.
func (s *crossServiceSuite) bootBatch(count int, fields, outer string) []listedServer {
	s.T().Helper()
	status, body := s.call("2.64", http.MethodPost, "/servers", fmt.Sprintf(
		`{"server":{"name":"batch","flavorRef":"1","networks":"none","min_count":%d,`+
			`"return_reservation_id":true,%s}%s}`, count, fields, outer))
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	var reserved struct {
		ID string `json:"reservation_id"`
	}
	s.Require().NoError(json.Unmarshal(body, &reserved))
	servers := s.listPage("/servers?sort_key=display_name&sort_dir=asc&reservation_id=" + reserved.ID)
	s.Require().Len(servers, count)
	return servers
}

func (s *crossServiceSuite) listPage(path string) []listedServer {
	s.T().Helper()
	status, _, body := computeVersionCall(s.T(), s.instance, s.admin, "2.66", http.MethodGet, path, "")
	s.Require().Equal(http.StatusOK, status, "%s: %s", path, body)
	var page struct {
		Servers []listedServer `json:"servers"`
	}
	s.Require().NoError(json.Unmarshal(body, &page))
	return page.Servers
}

// Nova collects the vm_states and the task states of all requested statuses
// and matches them apart. SOFT_DELETED servers count as deleted ones.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/common.py#L128-L144
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L211-L284
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L1734-L1762
func (s *crossServiceSuite) TestStateFiltersSelectServersInEveryState() {
	s.setupReclaimingServer()
	batch := s.bootBatch(8, `"imageRef":"`+fixtureImageID+`"`, "")
	for i, action := range []string{
		"", `{"os-stop":null}`, `{"pause":null}`, `{"suspend":null}`, "", `{"shelve":null}`,
		`{"os-resetState":{"state":"error"}}`,
	} {
		if action != "" {
			s.changeState(batch[i].ID, action)
		}
	}
	status, body := s.call("2.1", http.MethodDelete, "/servers/"+batch[4].ID, "")
	s.Require().Equal(http.StatusNoContent, status, "%s", body)
	s.control("/hold-actions")
	s.changeState(batch[7].ID, `{"reboot":{"type":"SOFT"}}`)
	const always, never = "changes-before=2100-01-01T00:00:00Z", "changes-before=2000-01-01T00:00:00Z"

	for query, want := range map[string]string{
		"status=ACTIVE":                              "1 8",
		"status=REBOOT":                              "8",
		"status=REBOOT&status=PASSWORD":              "8",
		"status=REBOOT&status=SHUTOFF":               "1 2 8",
		"status=PASSWORD&status=PAUSED":              "1 3 8",
		"status=REVERT_RESIZE&status=PAUSED":         "3",
		"status=SHUTOFF&status=PAUSED":               "2 3",
		"status=ERROR&status=SHELVED_OFFLOADED":      "6 7",
		"status=SUSPENDED":                           "4",
		"status=ACTIVE&task_state=rebooting":         "8",
		"status=REBOOT&task_state=pausing":           "8",
		"status=SHUTOFF&vm_state=active":             "2",
		"vm_state=stopped":                           "2",
		"vm_state=shelved_offloaded":                 "6",
		"vm_state=soft-delete":                       "",
		"task_state=rebooting":                       "8",
		"power_state=3":                              "3",
		"status=SOFT_DELETED":                        "",
		"deleted=true":                               "5",
		"deleted=true&status=SOFT_DELETED":           "5",
		"deleted=true&status=ACTIVE":                 "",
		"deleted=false&" + always:                    "1 2 3 4 6 7 8",
		always:                                       "1 2 3 4 5 6 7 8",
		always + "&vm_state=soft-delete":             "5",
		always + "&status=SOFT_DELETED&status=BUILD": "5",
		never: "",
	} {
		listed := s.listPage("/servers?name=^batch-&sort_key=display_name&sort_dir=asc&" + query)

		names := strings.ReplaceAll(strings.Join(serverNames(listed), " "), "batch-", "")
		s.Equal(want, names, query)
	}
}

// The marker names a server in the state that sorts it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L1840-L1856
func (s *crossServiceSuite) TestPagesOfServersInEveryStateKeepTheOrder() {
	s.setupReclaimingServer()
	batch := s.bootBatch(7, `"imageRef":"`+fixtureImageID+`"`, "")
	actions := []string{`{"os-stop":null}`, `{"pause":null}`, `{"os-stop":null}`, `{"shelve":null}`}
	for i, action := range actions {
		s.changeState(batch[i].ID, action)
	}
	status, body := s.call("2.1", http.MethodDelete, "/servers/"+batch[4].ID, "")
	s.Require().Equal(http.StatusNoContent, status, "%s", body)

	for _, query := range []string{
		"sort_key=vm_state&sort_dir=asc",
		"sort_key=power_state&sort_key=display_name&sort_dir=desc",
		"sort_key=task_state",
		"sort_key=launch_index&status=ACTIVE&status=SHUTOFF",
		"sort_key=vm_state&changes-before=2100-01-01T00:00:00Z",
		"changes-before=2100-01-01T00:00:00Z",
	} {
		all := s.listPage("/servers?name=^batch-&" + query)
		var paged []listedServer
		page := s.listPage("/servers?name=^batch-&limit=2&" + query)
		for len(page) > 0 && len(paged) < len(all) {
			s.LessOrEqual(len(page), 2)
			paged = append(paged, page...)
			page = s.listPage("/servers?name=^batch-&limit=2&" + query + "&marker=" + paged[len(paged)-1].ID)
		}

		s.GreaterOrEqual(len(all), 4, query)
		s.Equal(all, paged, query)
	}
}

// Nova schedules all servers of one request together. A group without room for
// one of them fails them all, also when they are finished one after the other.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L1701-L1712
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/manager.py#L449-L500
func (s *crossServiceSuite) TestAHeldBatchIsScheduledTogether() {
	for _, test := range []struct{ policy, first, want string }{
		{`"policy":"anti-affinity"`, "complete-create", "ERROR"},
		{`"policy":"anti-affinity"`, "fail-create", "ERROR"},
		{`"policy":"anti-affinity","rules":{"max_server_per_host":2}`, "complete-create", "ACTIVE"},
		{`"policy":"soft-anti-affinity"`, "complete-create", "ACTIVE"},
		{`"policy":"affinity"`, "complete-create", "ACTIVE"},
	} {
		s.Run(test.policy+" "+test.first, func() {
			s.SetupTest()
			status, body := s.call("2.64", http.MethodPost, "/os-server-groups",
				`{"server_group":{"name":"group",`+test.policy+`}}`)
			s.Require().Equal(http.StatusOK, status, "%s", body)
			var group struct {
				Group struct {
					ID string `json:"id"`
				} `json:"server_group"`
			}
			s.Require().NoError(json.Unmarshal(body, &group))
			s.control("/hold-builds")
			batch := s.bootBatch(2, `"imageRef":"`+fixtureImageID+`"`,
				`,"os:scheduler_hints":{"group":"`+group.Group.ID+`"}`)

			s.control("/servers/" + batch[0].ID + "/" + test.first)
			s.Equal("BUILD", s.state(batch[1].ID).Status)
			s.control("/servers/" + batch[1].ID + "/complete-create")

			for _, built := range batch {
				shown := s.server(built.ID)
				s.Equal(test.want, shown.Status, built.Name)
				if test.want == "ERROR" {
					s.Equal("No valid host was found. There are not enough hosts available.", shown.Fault.Message)
				}
			}
		})
	}
}

// Nova places the servers of a request that were deleted or reset before it
// schedules them too. The verdict ends with the build.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L1701-L1771
func (s *crossServiceSuite) TestAHeldBatchCountsTheServersChangedSince() {
	for _, change := range []string{
		"DELETE", `{"os-resetState":{"state":"error"}}`, `{"os-resetState":{"state":"active"}}`,
	} {
		s.Run(change, func() {
			s.SetupTest()
			status, body := s.call("2.64", http.MethodPost, "/os-server-groups",
				`{"server_group":{"name":"group","policy":"anti-affinity"}}`)
			s.Require().Equal(http.StatusOK, status, "%s", body)
			var groupID string
			s.Require().NoError(json.Unmarshal(decodeComputeObject(s.T(), body, "server_group")["id"], &groupID))
			hint := `,"os:scheduler_hints":{"group":"` + groupID + `"}`
			s.control("/hold-builds")
			batch := s.bootBatch(2, `"imageRef":"`+fixtureImageID+`"`, hint)
			if change == "DELETE" {
				status, body = s.call("2.1", http.MethodDelete, "/servers/"+batch[0].ID, "")
				s.Require().Equal(http.StatusNoContent, status, "%s", body)
			} else {
				s.changeState(batch[0].ID, change)
			}

			s.control("/servers/" + batch[1].ID + "/complete-create")
			if change != "DELETE" {
				s.control("/servers/" + batch[0].ID + "/complete-create")
				s.Equal("ERROR", s.server(batch[0].ID).Status)
			}
			s.Equal("ERROR", s.server(batch[1].ID).Status)

			s.changeState(batch[1].ID, `{"os-resetState":{"state":"active"}}`)
			s.Equal("ACTIVE", s.server(batch[1].ID).Status)
			next := s.bootBatch(1, `"imageRef":"`+fixtureImageID+`"`, hint)
			s.control("/servers/" + next[0].ID + "/complete-create")
			s.Equal("ACTIVE", s.server(next[0].ID).Status)
		})
	}
}

// The compute host creates the volumes of each server on its own. The fixture
// volume takes the other place in the quota.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2906-L2998
func (s *crossServiceSuite) TestABatchBuildsTheServersThatTheVolumeQuotaAllows() {
	status, _, body := request(s.T(), s.instance, http.MethodPut,
		volumePath+"/"+s.projectID+"/os-quota-sets/"+s.projectID, `{"quota_set":{"volumes":2}}`,
		map[string]string{"X-Auth-Token": s.admin})
	s.Require().Equal(http.StatusOK, status, "%s", body)

	batch := s.bootBatch(2, imageRoot("true"), "")

	s.Equal("ACTIVE", s.server(batch[0].ID).Status)
	failed := s.server(batch[1].ID)
	s.Equal("ERROR", failed.Status)
	s.Contains(failed.Fault.Message, "Build of instance "+batch[1].ID+" aborted: ")
	s.Len(s.volumes(), 1)
}
