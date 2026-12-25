package server_test

import (
	"net/http"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
)

type consoleCall struct {
	name, version, path, body string
	// disabled is the refusal of a compute host that offers only noVNC.
	disabled string
}

var consoleCalls = []consoleCall{
	{"vnc action", "2.1", "/action", `{"os-getVNCConsole":{"type":"novnc"}}`, ""},
	{"spice action", "2.1", "/action", `{"os-getSPICEConsole":{"type":"spice-html5"}}`,
		"Unavailable console type spice-html5."},
	{"serial action", "2.1", "/action", `{"os-getSerialConsole":{"type":"serial"}}`,
		"Unavailable console type serial."},
	{"vnc", "2.6", "/remote-consoles", `{"remote_console":{"protocol":"vnc","type":"novnc"}}`, ""},
	{"spice", "2.6", "/remote-consoles", `{"remote_console":{"protocol":"spice","type":"spice-html5"}}`,
		"Unavailable console type spice-html5."},
	{"spice direct", "2.99", "/remote-consoles", `{"remote_console":{"protocol":"spice","type":"spice-direct"}}`,
		"Unavailable console type spice-direct."},
	{"serial", "2.6", "/remote-consoles", `{"remote_console":{"protocol":"serial","type":"serial"}}`,
		"Unavailable console type serial."},
	{"mks", "2.8", "/remote-consoles", `{"remote_console":{"protocol":"mks","type":"webmks"}}`,
		"Unavailable console type webmks."},
}

// The API checks the host first. The compute host then checks the protocol
// before it looks the guest up.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/remote_consoles.py#L41-L213
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5128-L5162
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7597-L7794
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L5035-L5075
func (s *crossServiceSuite) TestConsolesFollowTheStateOfTheServer() {
	for _, state := range []struct {
		guestState
		lost bool
	}{
		{guestState: guestState{name: "building", vmState: "building", unplaced: true}},
		{guestState: guestState{name: "offloaded", enter: []string{`{"shelve":null}`}, unplaced: true}},
		{guestState: guestState{name: "without guest", vmState: "shelved"}, lost: true},
		{guestState: guestState{name: "suspended", enter: []string{`{"suspend":null}`}}},
		{guestState: guestState{name: "rescued", enter: []string{`{"rescue":null}`}}},
		{guestState: guestState{name: "rebooting", task: "rebooting", enter: []string{`{"reboot":{"type":"SOFT"}}`}}},
	} {
		s.Run(state.name, func() {
			serverID := s.enterState(state.guestState)
			for _, console := range consoleCalls {
				status, headers, body := computeVersionCall(s.T(), s.instance, s.token, console.version,
					http.MethodPost, "/servers/"+serverID+console.path, console.body)

				switch {
				case state.unplaced:
					requireNovaMessage(s.T(), http.StatusConflict, "conflictingRequest",
						"Instance "+serverID+" is not ready", status, headers, body)
				case console.disabled != "":
					requireNovaMessage(s.T(), http.StatusBadRequest, "badRequest", console.disabled,
						status, headers, body)
				case state.lost:
					requireNovaMessage(s.T(), http.StatusNotFound, "itemNotFound",
						"Instance "+serverID+" could not be found.", status, headers, body)
				default:
					s.Equal(http.StatusOK, status, "%s: %s", console.name, body)
				}
			}
			status, body := s.call("2.6", http.MethodPost, "/servers/"+serverID+"/remote-consoles",
				`{"remote_console":{"protocol":"rdp","type":"rdp-html5"}}`)
			s.Equal(http.StatusBadRequest, status, "%s", body)
			s.Contains(string(body), "Unavailable console type rdp.")
		})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7568-L7584
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L4975-L4976
func (s *crossServiceSuite) TestTheConsoleLogNeedsTheGuest() {
	serverID, _ := s.shelvedWithoutGuest(`"none"`)

	status, headers, body := computeCall(s.T(), s.instance, s.token, http.MethodPost, "/servers/"+serverID+"/action",
		`{"os-getConsoleOutput":{}}`)

	requireNovaMessage(s.T(), http.StatusNotFound, "itemNotFound", "Instance "+serverID+" could not be found.",
		status, headers, body)
}

// The compute host records a refused console as a fault, which Nova shows for
// a server in ERROR.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L192-L216
func (s *crossServiceSuite) TestARefusedConsoleBecomesTheFault() {
	serverID := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	before := s.state(serverID)

	s.act(serverID, `{"os-getSerialConsole":{"type":"serial"}}`, http.StatusBadRequest)
	s.Equal(before, s.state(serverID))
	s.Equal("Unavailable console type serial.", s.recordedFault(serverID))
	s.act(serverID, `{"os-getVNCConsole":{"type":"xvpvnc"}}`, http.StatusInternalServerError)

	s.Equal("Invalid console type xvpvnc", s.server(serverID).Fault.Message)
}

// Nova changes the groups of the ports without looking at the server's state.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/security_group_api.py#L587-L712
func (s *crossServiceSuite) TestSecurityGroupsChangeInEveryState() {
	for _, state := range []guestState{
		{name: "building", vmState: "building"},
		{name: "stopped", enter: []string{`{"os-stop":null}`}},
		{name: "resized", enter: []string{`{"resize":{"flavorRef":"2"}}`}},
		{name: "rescued", enter: []string{`{"rescue":null}`}},
		{name: "error", enter: []string{`{"os-resetState":{"state":"error"}}`}},
		{name: "offloaded", enter: []string{`{"shelve":null}`}},
		{name: "soft deleted", enter: []string{"DELETE"}},
		{name: "rebooting", task: "rebooting", enter: []string{`{"reboot":{"type":"SOFT"}}`}},
	} {
		s.Run(state.name, func() {
			serverID := s.enterState(state)
			_, err := groups.Create(s.T().Context(), s.clients.network, groups.CreateOpts{Name: "second"}).Extract()
			s.Require().NoError(err)
			before := s.state(serverID)
			applied := func() string {
				status, body := s.call("2.1", http.MethodGet, "/servers/"+serverID+"/os-security-groups", "")
				s.Require().Equal(http.StatusOK, status, "%s", body)
				return string(body)
			}

			s.act(serverID, `{"addSecurityGroup":{"name":"second"}}`, http.StatusAccepted)
			added := applied()
			s.act(serverID, `{"removeSecurityGroup":{"name":"second"}}`, http.StatusAccepted)

			s.Contains(added, `"second"`)
			s.Contains(added, `"default"`)
			s.NotContains(applied(), `"second"`)
			s.Equal(before, s.state(serverID))
		})
	}
}
