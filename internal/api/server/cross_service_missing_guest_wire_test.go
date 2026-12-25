package server_test

import (
	"net/http"
)

// A refused offload has destroyed the guest. Only the failures inside Nova's
// error handler put the server in ERROR, and a missing instance leaves no fault.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L4309-L4316
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L4505-L4507
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L12779-L12787
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L192-L216
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4433-L4549
func (s *crossServiceSuite) TestActionsThatNeedTheGuestFailAfterARefusedShelve() {
	const shelveFault = "Invalid input received: Invalid volume: Volume attachments can not"
	for _, test := range []struct {
		before, action, recorded, event, status, fault string
		power                                          int
	}{
		{"", `{"pause":null}`, "pause", "compute_pause_instance", "ACTIVE", "", 1},
		{`{"pause":null}`, `{"unpause":null}`, "unpause", "compute_unpause_instance", "PAUSED", "", 3},
		{"", `{"suspend":null}`, "suspend", "compute_suspend_instance", "ERROR", shelveFault, 1},
		{`{"suspend":null}`, `{"resume":null}`, "resume", "compute_resume_instance", "ERROR",
			"Unexpected vif_type=unbound", 4},
		{"", `{"reboot":{"type":"SOFT"}}`, "reboot", "compute_reboot_instance", "ERROR", shelveFault, 0},
		{"", `{"resize":{"flavorRef":"2"}}`, "resize", "compute_resize_instance", "ERROR",
			"Unplug VIF failed because of unexpected vif_type=unbound", 1},
	} {
		s.Run(test.recorded, func() {
			s.SetupTest()
			prepareBootNetwork(s.T(), s.clients.network)
			serverID, _ := s.bootWithRefusedShelve(test.before)

			s.act(serverID, test.action, http.StatusAccepted)

			shown := s.state(serverID)
			s.Equal(test.status, shown.Status)
			s.Equal(test.power, shown.PowerState)
			s.Nil(shown.TaskState)
			s.Contains(s.server(serverID).Fault.Message, test.fault)
			message, events := s.newest(serverID, test.recorded)
			s.Require().NotNil(message)
			s.Equal("Error", *message)
			s.Contains(events, recordedEvent{test.event, "Error"})
		})
	}
}

// Without ports nothing stops the hard reboot from creating the guest again.
func (s *crossServiceSuite) TestHardRebootBringsBackTheGuestOfAServerWithoutPorts() {
	serverID := s.boot(`"networks":"none",` + imageRoot("true"))
	volumeID := s.onlyVolume(serverID).VolumeID
	s.volumeAction(s.admin, volumeID, `{"os-reset_status":{"status":"error_extending"}}`)
	s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
	s.volumeAction(s.admin, volumeID, `{"os-reset_status":{"status":"in-use"}}`)

	s.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
	s.Equal("ERROR", s.state(serverID).Status)
	s.act(serverID, `{"reboot":{"type":"HARD"}}`, http.StatusAccepted)
	s.act(serverID, `{"pause":null}`, http.StatusAccepted)

	s.Equal("PAUSED", s.state(serverID).Status)
}
