package server_test

import (
	"net/http"
	"slices"
)

const (
	noStateCheck = "*"
	fromAnyTask  = "any"
	fromRebooted = "rebooted"
)

// serverActionStates lists the vm_states and the task_states that Nova accepts
// for an action. Without tasks the server must be idle. Then is the status that
// the action leaves, which is the same as before when it is empty.
type serverActionStates struct {
	method, body string
	states       []string
	tasks        string
	placed       bool
	want         int
	then         string
}

// The live migration passes the state checks and finds no other host. The
// evacuation passes them and finds the compute service up.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2804-L2905
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3780-L3825
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4145-L5135
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5726-L5942
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/vm_states.py#L69-L76
var serverActions = map[string]serverActionStates{
	"start": {method: "start", body: `{"os-start":null}`, states: []string{"stopped"}, placed: true,
		then: "ACTIVE"},
	"stop": {method: "stop", body: `{"os-stop":null}`, states: []string{"active", "error"}, placed: true,
		then: "SHUTOFF"},
	"soft reboot": {method: "reboot", body: `{"reboot":{"type":"SOFT"}}`, states: []string{"active"}},
	"hard reboot": {method: "reboot", body: `{"reboot":{"type":"HARD"}}`, tasks: fromRebooted,
		states: []string{"active", "stopped", "paused", "suspended", "error"}, then: "ACTIVE"},
	"rebuild": {method: "rebuild", body: `{"rebuild":{"imageRef":"` + fixtureImageID + `"}}`,
		states: []string{"active", "stopped", "error"}},
	"resize": {method: "resize", body: `{"resize":{"flavorRef":"2"}}`, states: []string{"active", "stopped"},
		then: "VERIFY_RESIZE"},
	"confirm": {method: "confirmResize", body: `{"confirmResize":null}`, states: []string{"resized"},
		want: http.StatusNoContent, then: "ACTIVE"},
	"revert": {method: "revertResize", body: `{"revertResize":null}`, states: []string{"resized"}, then: "ACTIVE"},
	"shelve": {method: "shelve", body: `{"shelve":null}`,
		states: []string{"active", "stopped", "paused", "suspended"}, then: "SHELVED_OFFLOADED"},
	"offload": {method: "shelveOffload", body: `{"shelveOffload":null}`, states: []string{"shelved"},
		then: "SHELVED_OFFLOADED"},
	"unshelve": {method: "unshelve", body: `{"unshelve":null}`, states: []string{"shelved", "shelved_offloaded"},
		then: "ACTIVE"},
	"rescue": {method: "rescue", body: `{"rescue":null}`, states: []string{"active", "stopped", "error"},
		want: http.StatusOK, then: "RESCUE"},
	"unrescue": {method: "unrescue", body: `{"unrescue":null}`, states: []string{"rescued"}, then: "ACTIVE"},
	"pause":    {method: "pause", body: `{"pause":null}`, states: []string{"active"}},
	"unpause":  {method: "unpause", body: `{"unpause":null}`, states: []string{"paused"}, then: "ACTIVE"},
	"suspend":  {method: "suspend", body: `{"suspend":null}`, states: []string{"active"}},
	"resume":   {method: "resume", body: `{"resume":null}`, states: []string{"suspended"}, then: "ACTIVE"},
	"migrate":  {method: "migrate", body: `{"migrate":null}`, states: []string{"active", "stopped"}},
	"live migrate": {method: "os-migrateLive",
		body:   `{"os-migrateLive":{"host":null,"block_migration":false,"disk_over_commit":false}}`,
		states: []string{"active", "paused"}, want: http.StatusBadRequest},
	"evacuate": {method: "evacuate", body: `{"evacuate":{"onSharedStorage":false}}`, tasks: fromAnyTask,
		states: []string{"active", "stopped", "error"}, want: http.StatusBadRequest},
	"change password": {method: "changePassword", body: `{"changePassword":{"adminPass":"example"}}`,
		states: []string{"active"}},
	"restore": {method: "restore", body: `{"restore":null}`, states: []string{"soft-delete"}, then: "ACTIVE"},
	"force delete": {method: "forceDelete", body: `{"forceDelete":null}`, tasks: fromAnyTask,
		states: []string{noStateCheck}, then: "deleted"},
	"lock":   {body: `{"lock":null}`, tasks: fromAnyTask, states: []string{noStateCheck}},
	"unlock": {body: `{"unlock":null}`, tasks: fromAnyTask, states: []string{noStateCheck}},
	"remove security group": {body: `{"removeSecurityGroup":{"name":"default"}}`, tasks: fromAnyTask,
		states: []string{noStateCheck}},
	"console": {method: "get_vnc_console", body: `{"os-getVNCConsole":{"type":"novnc"}}`, tasks: fromAnyTask,
		states: []string{noStateCheck}, placed: true, want: http.StatusOK},
}

// rebootableTasks are the tasks that a hard reboot replaces.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/task_states.py#L120-L121
var rebootableTasks = []string{
	"rebooting", "rebooting_hard", "resuming", "unpausing", "pausing", "suspending",
}

type guestState struct {
	name, vmState, task string
	enter               []string
	unplaced            bool
	covered             []string
}

// refusal is the message that Nova returns before an action starts. Its
// evacuation compares the host with the requested one first, and a server
// without a host equals a request without one.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/evacuate.py#L140-L156
func (g guestState) refusal(serverID string, action serverActionStates) (status int, kind, message string) {
	if g.unplaced && action.method == "evacuate" {
		return http.StatusBadRequest, "badRequest", "The target host can't be the same one."
	}
	return http.StatusConflict, "conflictingRequest", g.stateRefusal(serverID, action)
}

func (g guestState) stateRefusal(serverID string, action serverActionStates) string {
	prefix := "Cannot '" + action.method + "' instance " + serverID + " while it is in "
	switch {
	case action.placed && g.unplaced:
		return "Instance " + serverID + " is not ready"
	case action.states[0] != noStateCheck && !slices.Contains(action.states, g.vmState):
		return prefix + "vm_state " + g.vmState
	case g.task == "", action.tasks == fromAnyTask,
		action.tasks == fromRebooted && slices.Contains(rebootableTasks, g.task):
		return ""
	}
	return prefix + "task_state " + g.task
}

func (s *crossServiceSuite) enterState(state guestState) string {
	s.T().Helper()
	s.setupReclaimingServer()
	prepareBootNetwork(s.T(), s.clients.network)
	if state.vmState == "building" {
		s.control("/hold-builds")
	}
	serverID := s.boot(`"networks":` + fixtureNetworkList + `,"imageRef":"` + fixtureImageID + `"`)
	if state.vmState == "shelved" {
		s.loseGuest(serverID)
	}
	for i, action := range state.enter {
		if state.task != "" && i == len(state.enter)-1 {
			s.control("/hold-actions")
		}
		if action == "DELETE" {
			status, body := s.call("2.1", http.MethodDelete, "/servers/"+serverID, "")
			s.Require().Equal(http.StatusNoContent, status, "%s", body)
			continue
		}
		s.changeState(serverID, action)
	}
	return serverID
}

// checkActions runs every action that no other test covers in the state. The
// refused ones share a server, because they leave it as it was.
func (s *crossServiceSuite) checkActions(state guestState) {
	refusing := s.enterState(state)
	before := s.state(refusing)
	s.Require().Equal(state.vmState, before.VMState)
	if state.task != "" {
		s.Require().Equal(state.task, before.TaskState)
	}
	accepted := []string{}
	for name, action := range serverActions {
		if slices.Contains(state.covered, name) {
			continue
		}
		want, kind, message := state.refusal(refusing, action)
		if message == "" {
			accepted = append(accepted, name)
			continue
		}

		status, headers, body := computeVersionCall(s.T(), s.instance, s.admin, "2.1", http.MethodPost,
			"/servers/"+refusing+"/action", action.body)

		requireNovaMessage(s.T(), want, kind, message, status, headers, body)
		s.Equal(before, s.state(refusing), name)
	}

	slices.Sort(accepted)
	for _, name := range accepted {
		action := serverActions[name]
		serverID := s.enterState(state)

		status, _, body := computeVersionCall(s.T(), s.instance, s.admin, "2.1", http.MethodPost,
			"/servers/"+serverID+"/action", action.body)

		want := action.want
		if want == 0 {
			want = http.StatusAccepted
		}
		s.Equal(want, status, "%s: %s", name, body)
		s.NotContains(string(body), "while it is in", name)
		if state.task != "" {
			continue
		}
		if action.then == "deleted" {
			status, body := s.call("2.1", http.MethodGet, "/servers/"+serverID, "")
			s.Equal(http.StatusNotFound, status, "%s: %s", name, body)
			continue
		}
		then := before.Status
		if action.then != "" {
			then = action.then
		}
		if name == "rebuild" && state.vmState == "error" {
			then = "ACTIVE"
		}
		s.Equal(then, s.state(serverID).Status, name)
		s.Equal(before.TaskState, s.state(serverID).TaskState, name)
	}
}

func (s *crossServiceSuite) TestActionsFollowTheVMState() {
	for _, state := range []guestState{
		{name: "stopped", vmState: "stopped", enter: []string{`{"os-stop":null}`},
			covered: []string{"stop", "soft reboot", "pause", "change password"}},
		{name: "paused", vmState: "paused", enter: []string{`{"pause":null}`}, covered: []string{"rescue", "rebuild"}},
		{name: "suspended", vmState: "suspended", enter: []string{`{"suspend":null}`}},
		{name: "resized", vmState: "resized", enter: []string{`{"resize":{"flavorRef":"2"}}`},
			covered: []string{"resize", "rebuild", "confirm", "revert"}},
		{name: "rescued", vmState: "rescued", enter: []string{`{"rescue":null}`},
			covered: []string{
				"rescue", "resize", "rebuild", "shelve", "start", "stop", "hard reboot", "pause", "suspend",
				"lock", "unlock", "remove security group",
			}},
		{name: "soft deleted", vmState: "soft-delete", enter: []string{"DELETE"}},
		{name: "shelved", vmState: "shelved", covered: []string{"unshelve", "console"}},
		{name: "offloaded", vmState: "shelved_offloaded", enter: []string{`{"shelve":null}`}, unplaced: true,
			covered: []string{"shelve", "resize", "restore"}},
		{name: "error", vmState: "error", enter: []string{`{"os-resetState":{"state":"error"}}`}},
		{name: "building", vmState: "building", unplaced: true,
			covered: []string{"start", "stop", "hard reboot", "remove security group"}},
	} {
		s.Run(state.name, func() { s.checkActions(state) })
	}
}

func (s *crossServiceSuite) TestActionsFollowTheTaskState() {
	for _, state := range []guestState{
		{task: "rebooting", vmState: "active", enter: []string{`{"reboot":{"type":"SOFT"}}`}},
		{task: "rebooting_hard", vmState: "active", enter: []string{`{"reboot":{"type":"HARD"}}`}},
		{task: "rebuilding", vmState: "active", enter: []string{`{"rebuild":{"imageRef":"` + fixtureImageID + `"}}`}},
		{task: "resize_prep", vmState: "active", enter: []string{`{"resize":{"flavorRef":"2"}}`}},
		{task: "resize_reverting", vmState: "resized",
			enter: []string{`{"resize":{"flavorRef":"2"}}`, `{"revertResize":null}`}},
		{task: "updating_password", vmState: "active", enter: []string{`{"changePassword":{"adminPass":"example"}}`}},
		{task: "powering-off", vmState: "active", enter: []string{`{"os-stop":null}`},
			covered: []string{"stop", "soft reboot", "pause"}},
		{task: "powering-on", vmState: "stopped", enter: []string{`{"os-stop":null}`, `{"os-start":null}`}},
		{task: "pausing", vmState: "active", enter: []string{`{"pause":null}`}},
		{task: "unpausing", vmState: "paused", enter: []string{`{"pause":null}`, `{"unpause":null}`}},
		{task: "suspending", vmState: "active", enter: []string{`{"suspend":null}`}},
		{task: "resuming", vmState: "suspended", enter: []string{`{"suspend":null}`, `{"resume":null}`}},
		{task: "rescuing", vmState: "active", enter: []string{`{"rescue":null}`}},
		{task: "unrescuing", vmState: "rescued", enter: []string{`{"rescue":null}`, `{"unrescue":null}`}},
		{task: "shelving", vmState: "active", enter: []string{`{"shelve":null}`}},
		{task: "unshelving", vmState: "shelved_offloaded", unplaced: true,
			enter: []string{`{"shelve":null}`, `{"unshelve":null}`}},
		{task: "deleting", vmState: "active", enter: []string{`{"forceDelete":null}`}, covered: []string{"console"}},
		{task: "soft-deleting", vmState: "active", enter: []string{"DELETE"}},
		{task: "restoring", vmState: "soft-delete", enter: []string{"DELETE", `{"restore":null}`}},
	} {
		s.Run(state.task, func() { s.checkActions(state) })
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3540-L3562
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5350-L5696
func (s *crossServiceSuite) TestABuildingServerRefusesChanges() {
	serverID := s.enterState(guestState{vmState: "building"})
	volumeID := createDataVolume(s.T(), s.instance, s.clients.volume, "data")
	path := "/servers/" + serverID

	for _, change := range []struct{ name, method, path, body string }{
		{attachVolumeCase, http.MethodPost, "/os-volume_attachments", `{"volumeAttachment":{"volumeId":"` + volumeID + `"}}`},
		{attachInterfaceCase, http.MethodPost, "/os-interface", `{"interfaceAttachment":{}}`},
		{createBackupCase, http.MethodPost, "/action",
			`{"createBackup":{"name":"backup","backup_type":"daily","rotation":1}}`},
		{addTagCase, http.MethodPut, "/tags/blue", ""},
		{setMetadataCase, http.MethodPost, "/metadata", `{"metadata":{"a":"b"}}`},
	} {
		status, body := s.call("2.26", change.method, path+change.path, change.body)

		s.Equal(http.StatusConflict, status, "%s: %s", change.name, body)
		s.Contains(string(body), "Cannot '"+change.name+"' instance "+serverID+" while it is in vm_state building")
	}
	s.Equal(map[string]string{volumeID: "available"}, s.volumes())
}

// Nova checks the state first and does not check the lock.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3540-L3562
func (s *crossServiceSuite) TestABackupChecksTheStateBeforeTheRootVolume() {
	const backup = `{"createBackup":{"name":"backup","backup_type":"daily","rotation":1}}`
	volumeBacked := `"networks":"none",` + imageRoot("false")
	expect := func(serverID string, want int, message string) {
		s.T().Helper()
		status, body := s.call("2.1", http.MethodPost, "/servers/"+serverID+"/action", backup)
		s.Equal(want, status, "%s", body)
		s.Contains(string(body), message)
	}
	const unsupported = "Backup is not supported for volume-backed instances."
	serverID := s.boot(volumeBacked)

	expect(serverID, http.StatusBadRequest, unsupported)
	s.changeState(serverID, `{"lock":null}`)
	expect(serverID, http.StatusBadRequest, unsupported)
	s.changeState(serverID, `{"unlock":null}`)
	s.changeState(serverID, `{"suspend":null}`)
	expect(serverID, http.StatusBadRequest, unsupported)
	s.changeState(serverID, `{"resume":null}`)
	s.changeState(serverID, `{"resize":{"flavorRef":"2"}}`)
	expect(serverID, http.StatusConflict, "while it is in vm_state resized")
	s.changeState(serverID, `{"revertResize":null}`)
	s.control("/hold-actions")
	s.changeState(serverID, `{"os-stop":null}`)
	expect(serverID, http.StatusConflict, "while it is in task_state powering-off")
}
