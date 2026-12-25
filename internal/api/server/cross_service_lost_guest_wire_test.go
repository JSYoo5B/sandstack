package server_test

import (
	"encoding/json"
	"net/http"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
)

// imageBackedWithoutGuest leaves an image-backed server ACTIVE whose guest a
// refused offload destroyed. The first volume stays attached.
func (s *crossServiceSuite) imageBackedWithoutGuest(networks string) (serverID, volumeID string) {
	s.T().Helper()
	serverID, volumeID = s.shelvedWithoutGuest(networks)
	s.actAsAdmin(serverID, `{"os-resetState":{"state":"active"}}`)
	return serverID, volumeID
}

func (s *crossServiceSuite) shelvedWithoutGuest(networks string) (serverID, volumeID string) {
	s.T().Helper()
	serverID = s.boot(`"networks":` + networks + `,"imageRef":"` + fixtureImageID + `"`)
	return serverID, s.loseGuest(serverID)
}

func (s *crossServiceSuite) loseGuest(serverID string) (volumeID string) {
	s.T().Helper()
	volumeID = s.attachData(serverID, "data")
	s.volumeAction(s.admin, volumeID, `{"os-reset_status":{"status":"error_extending"}}`)
	s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
	s.volumeAction(s.admin, volumeID, `{"os-reset_status":{"status":"in-use"}}`)
	s.Require().Equal("SHELVED", s.state(serverID).Status)
	return volumeID
}

// recordedFault shows the newest fault, which Nova hides unless the server is
// in ERROR.
func (s *crossServiceSuite) recordedFault(serverID string) string {
	s.T().Helper()
	s.actAsAdmin(serverID, `{"os-resetState":{"state":"error"}}`)
	return s.server(serverID).Fault.Message
}

func (s *crossServiceSuite) requireNewest(serverID, action, event, result string) {
	s.T().Helper()
	message, events := s.newest(serverID, action)
	s.Equal([]recordedEvent{{event, result}}, events)
	if result == "Success" {
		s.Nil(message)
		return
	}
	s.Require().NotNil(message)
	s.Equal(result, *message)
}

const fixtureNetworkList = `[{"uuid":"` + fixtureNetworkID + `"}]`

// Nova takes the missing guest for a server deleted during the snapshot. It
// deletes the image and never clears the task state.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4570-L4704
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L3213-L3216
func (s *crossServiceSuite) TestImagesOfAServerWithoutItsGuestAreDeleted() {
	for _, test := range []struct{ name, action, recorded, event, task string }{
		{"createImage", `{"createImage":{"name":"lost"}}`, "createImage", "compute_snapshot_instance", "image_snapshot"},
		{"createBackup", `{"createBackup":{"name":"lost","backup_type":"daily","rotation":3}}`,
			"createBackup", "compute_backup_instance", "image_backup"},
	} {
		for _, held := range []bool{false, true} {
			s.Run(test.name, func() {
				s.SetupTest()
				serverID, volumeID := s.imageBackedWithoutGuest(`"none"`)
				imageClient := newSnapshotImageClient(s.T(), s.clients.compute.ProviderClient)
				if held {
					s.control("/hold-images")
				}

				s.act(serverID, test.action, http.StatusAccepted)
				if held {
					s.Require().Len(imagesNamed(s.T(), imageClient, "lost"), 1)
					s.control("/servers/" + serverID + "/complete-image")
				}

				s.Empty(imagesNamed(s.T(), imageClient, "lost"))
				shown := s.state(serverID)
				s.Equal("ACTIVE", shown.Status)
				s.Equal(0, shown.PowerState)
				s.Equal(test.task, shown.TaskState)
				s.requireNewest(serverID, test.recorded, test.event, "Success")
				s.Equal(map[string]string{volumeID: "in-use"}, s.volumes())
				s.NotContains(s.recordedFault(serverID), "is not running")
				s.Nil(s.state(serverID).TaskState)
			})
		}
	}
}

// The driver looks the guest up before it reads the image, which stays queued.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7221-L7283
func (s *crossServiceSuite) TestShelvingAnImageBackedServerWithoutItsGuestFails() {
	serverID, volumeID := s.imageBackedWithoutGuest(`"none"`)

	s.act(serverID, `{"shelve":null}`, http.StatusAccepted)

	shown := s.state(serverID)
	s.Equal("ACTIVE", shown.Status)
	s.Nil(shown.TaskState)
	s.requireNewest(serverID, "shelve", "compute_shelve_instance", "Error")
	s.Equal(map[string]string{volumeID: "in-use"}, s.volumes())
	imageClient := newSnapshotImageClient(s.T(), s.clients.compute.ProviderClient)
	var statuses []images.ImageStatus
	for _, image := range imagesNamed(s.T(), imageClient, "guest-shelved") {
		statuses = append(statuses, image.Status)
	}
	s.ElementsMatch([]images.ImageStatus{images.ImageStatusActive, images.ImageStatusQueued}, statuses)
	s.Equal("Instance "+serverID+" is not running.", s.recordedFault(serverID))
}

// Nova answers before the host attaches the volume and gives it back after the
// failure. A detach accepts that the guest is gone.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5349-L5469
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7867-L7920
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L2360-L2362
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L2927-L2962
func (s *crossServiceSuite) TestOnlyDetachingAVolumeWorksWithoutTheGuest() {
	for _, expected := range []string{"ACTIVE", "SHELVED"} {
		s.Run(expected, func() {
			s.SetupTest()
			boot := s.imageBackedWithoutGuest
			if expected == "SHELVED" {
				boot = s.shelvedWithoutGuest
			}
			serverID, kept := boot(`"none"`)

			refused := s.attachData(serverID, "refused")

			s.Equal(map[string]string{kept: "in-use", refused: "available"}, s.volumes())
			s.NotContains(s.attachmentIDs(serverID), refused)
			s.requireNewest(serverID, "attach_volume", "compute_attach_volume", "Error")

			status, body := s.call("2.1", http.MethodDelete, "/servers/"+serverID+"/os-volume_attachments/"+kept, "")

			s.Require().Equal(http.StatusAccepted, status, "%s", body)
			s.Equal(map[string]string{kept: "available", refused: "available"}, s.volumes())
			s.Empty(s.attachmentIDs(serverID))
			s.requireNewest(serverID, "detach_volume", "compute_detach_volume", "Success")
			s.Equal(expected, s.state(serverID).Status)
		})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L8602-L8800
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L3092-L3144
func (s *crossServiceSuite) TestInterfacesCannotChangeWithoutTheGuest() {
	prepareBootNetwork(s.T(), s.clients.network)
	serverID, _ := s.imageBackedWithoutGuest(fixtureNetworkList)
	before := s.devicePorts(serverID)
	s.Require().Len(before, 1)
	given, err := ports.Create(s.T().Context(), s.clients.network, ports.CreateOpts{
		NetworkID: fixtureNetworkID, Name: "given",
	}).Extract()
	s.Require().NoError(err)
	path := "/servers/" + serverID + "/os-interface"
	attachFailure := "Failed to attach network adapter device to " + serverID

	for _, spec := range []string{`"net_id":"` + fixtureNetworkID + `"`, `"port_id":"` + given.ID + `"`} {
		status, body := s.call("2.1", http.MethodPost, path, `{"interfaceAttachment":{`+spec+`}}`)

		s.Equal(http.StatusInternalServerError, status)
		s.JSONEq(`{"computeFault":{"code":500,"message":"`+attachFailure+`"}}`, string(body))
		s.requireNewest(serverID, "attach_interface", "compute_attach_interface", "Error")
		s.Equal(before, s.devicePorts(serverID))
	}
	released, err := ports.Get(s.T().Context(), s.clients.network, given.ID).Extract()
	s.Require().NoError(err)
	s.Empty(released.DeviceID)
	s.Equal(attachFailure, s.recordedFault(serverID))
	s.actAsAdmin(serverID, `{"os-resetState":{"state":"active"}}`)

	status, body := s.call("2.1", http.MethodDelete, path+"/"+before[0].ID, "")

	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	s.Equal(before, s.devicePorts(serverID))
	s.requireNewest(serverID, "detach_interface", "compute_detach_interface", "Error")
	s.Equal("Failed to detach network adapter device from "+serverID, s.recordedFault(serverID))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4797-L4817
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/admin_password.py#L40-L70
func (s *crossServiceSuite) TestPasswordCannotChangeWithoutTheGuest() {
	failure := func(serverID string) string {
		return "Failed to set admin password on " + serverID + " because instance " + serverID + " is not running"
	}
	serverID, _ := s.imageBackedWithoutGuest(`"none"`)

	status, body := s.call("2.1", http.MethodPost, "/servers/"+serverID+"/action",
		`{"changePassword":{"adminPass":"fresh"}}`)

	s.Equal(http.StatusConflict, status)
	var refused map[string]struct {
		Message string `json:"message"`
	}
	s.Require().NoError(json.Unmarshal(body, &refused), "%s", body)
	s.Equal(failure(serverID), refused["conflictingRequest"].Message)
	shown := s.state(serverID)
	s.Equal("ACTIVE", shown.Status)
	s.Nil(shown.TaskState)
	s.requireNewest(serverID, "changePassword", "compute_set_admin_password", "Error")
	s.Equal(failure(serverID), s.recordedFault(serverID))
}

// A rescue creates the guest again, and libvirt refuses the ports that the
// offload unbound.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4919-L4933
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L2521-L2536
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L4618-L4620
func (s *crossServiceSuite) TestRescueNeedsBoundPortsWithoutTheGuest() {
	prepareBootNetwork(s.T(), s.clients.network)
	unbound, _ := s.imageBackedWithoutGuest(fixtureNetworkList)
	portless, _ := s.imageBackedWithoutGuest(`"none"`)

	s.act(unbound, `{"rescue":{}}`, http.StatusOK)
	s.act(portless, `{"rescue":{}}`, http.StatusOK)

	shown := s.state(unbound)
	s.Equal("ERROR", shown.Status)
	s.Nil(shown.TaskState)
	s.Equal("Instance "+unbound+" cannot be rescued: Driver Error: Unexpected vif_type=unbound",
		s.server(unbound).Fault.Message)
	s.requireNewest(unbound, "rescue", "compute_rescue_instance", "Error")
	s.Equal("RESCUE", s.state(portless).Status)
	s.requireNewest(portless, "rescue", "compute_rescue_instance", "Success")
}
