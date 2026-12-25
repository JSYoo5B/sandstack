package server_test

import (
	"encoding/json"
	"net/http"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
)

// Nova looks the guest up and records no fault for one it does not find.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L192-L216
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L4486-L4503
func (s *crossServiceSuite) TestCrashDumpNeedsARunningGuest() {
	missing, _ := s.imageBackedWithoutGuest(`"none"`)
	stopped := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	s.act(stopped, `{"os-stop":null}`, http.StatusAccepted)
	s.actAsAdmin(stopped, `{"os-resetState":{"state":"error"}}`)

	for _, serverID := range []string{missing, stopped} {
		before := s.state(serverID)

		status, body := s.call("2.17", http.MethodPost, "/servers/"+serverID+"/action", `{"trigger_crash_dump":null}`)

		s.Require().Equal(http.StatusAccepted, status, "%s", body)
		s.requireNewest(serverID, "trigger_crash_dump", "compute_trigger_crash_dump", "Error")
		after := s.state(serverID)
		s.Equal([]any{before.Status, before.PowerState, before.TaskState},
			[]any{after.Status, after.PowerState, after.TaskState})
	}
	s.NotContains(s.recordedFault(missing), "could not be found")
	s.Equal("Instance "+stopped+" is not running.", s.recordedFault(stopped))
}

// The host gives both volumes back after the driver finds no guest.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L8088-L8212
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L2481-L2519
func (s *crossServiceSuite) TestVolumesCannotBeSwappedWithoutTheGuest() {
	serverID, oldID := s.imageBackedWithoutGuest(`"none"`)
	newID := createDataVolume(s.T(), s.instance, s.clients.volume, "replacement")
	attachments := s.attachmentIDs(serverID)
	s.volumeAction(s.admin, oldID, `{"os-reset_status":{"migration_status":"success"}}`)

	status, _, body := computeVersionCall(s.T(), s.instance, s.admin, "2.1", http.MethodPut,
		"/servers/"+serverID+"/os-volume_attachments/"+oldID, `{"volumeAttachment":{"volumeId":"`+newID+`"}}`)

	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	s.Equal(map[string]string{oldID: "in-use", newID: "available"}, s.volumes())
	s.Equal(attachments, s.attachmentIDs(serverID))
	s.requireNewest(serverID, "swap_volume", "compute_swap_volume", "Error")
	s.NotContains(s.recordedFault(serverID), "could not be found")
}

// The conductor checks the stored power state before it looks at any host.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/tasks/live_migrate.py#L174-L181
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/migrate_server.py#L166-L168
func (s *crossServiceSuite) TestLiveMigrationNeedsARunningGuest() {
	missing, _ := s.imageBackedWithoutGuest(`"none"`)
	s.act(missing, `{"createImage":{"name":"lost"}}`, http.StatusAccepted)
	s.actAsAdmin(missing, `{"os-resetState":{"state":"active"}}`)
	stopped := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	s.act(stopped, `{"os-stop":null}`, http.StatusAccepted)
	s.actAsAdmin(stopped, `{"os-resetState":{"state":"active"}}`)

	for serverID, power := range map[string]string{missing: "pending", stopped: "shutdown"} {
		for version, want := range map[string]int{"2.30": http.StatusConflict, "2.34": http.StatusAccepted} {
			s.actAsAdmin(serverID, `{"os-resetState":{"state":"active"}}`)
			before := s.state(serverID)

			status, _, body := computeVersionCall(s.T(), s.instance, s.admin, version, http.MethodPost,
				"/servers/"+serverID+"/action", `{"os-migrateLive":{"host":null,"block_migration":"auto"}}`)

			s.Require().Equal(want, status, "%s", body)
			if want == http.StatusConflict {
				s.JSONEq(`{"conflictingRequest":{"code":409,"message":"Cannot 'os-migrateLive' instance `+serverID+
					` while it is in power_state `+power+`"}}`, string(body))
			}
			s.Equal(before, s.state(serverID))
			s.Equal("Instance "+serverID+" in power_state "+power+
				". Cannot live migrate while the instance is in this state.", s.recordedFault(serverID))
		}
	}
	_, _, body := computeVersionCall(s.T(), s.instance, s.admin, "2.23", http.MethodGet, "/os-migrations", "")
	var listed struct {
		Migrations []struct {
			Status string `json:"status"`
		} `json:"migrations"`
	}
	s.Require().NoError(json.Unmarshal(body, &listed), "%s", body)
	s.Len(listed.Migrations, 4)
	for _, migration := range listed.Migrations {
		s.Equal("error", migration.Status)
	}
}

func (s *crossServiceSuite) TestAHeldPasswordChangeFailsWithoutTheGuest() {
	serverID, _ := s.imageBackedWithoutGuest(`"none"`)
	s.control("/hold-actions")

	s.act(serverID, `{"changePassword":{"adminPass":"fresh"}}`, http.StatusAccepted)
	s.Equal("updating_password", s.state(serverID).TaskState)
	s.control("/servers/" + serverID + "/complete-action")

	shown := s.state(serverID)
	s.Equal("ACTIVE", shown.Status)
	s.Nil(shown.TaskState)
	s.requireNewest(serverID, "changePassword", "compute_set_admin_password", "Error")
	s.Equal("Failed to set admin password on "+serverID+" because instance "+serverID+" is not running",
		s.recordedFault(serverID))
}

func (s *crossServiceSuite) setImageProperties(properties map[string]string) {
	s.T().Helper()
	var patch images.UpdateOpts
	for name, value := range properties {
		patch = append(patch, images.UpdateImageProperty{Op: images.AddOp, Name: name, Value: value})
	}
	_, err := images.Update(s.T().Context(), adminImageClient(s.T(), s.instance), fixtureImageID, patch).Extract()
	s.Require().NoError(err)
}

const quiesceRefusal = "QEMU guest agent is not enabled"

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3697-L3713
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L3483-L3490
func (s *crossServiceSuite) TestVolumeSnapshotsMayRequireTheGuestAgent() {
	for _, test := range []struct {
		name       string
		properties map[string]string
		stopped    bool
		want       int
	}{
		{"required", map[string]string{"os_require_quiesce": "yes"}, false, http.StatusBadRequest},
		{"required of a stopped server", map[string]string{"os_require_quiesce": "yes"}, true, http.StatusAccepted},
		{"agent", map[string]string{"os_require_quiesce": "yes", "hw_qemu_guest_agent": "yes"}, false,
			http.StatusAccepted},
	} {
		s.Run(test.name, func() {
			s.SetupTest()
			s.setImageProperties(test.properties)
			serverID := s.boot(`"networks":"none",` + imageRoot("true"))
			if test.stopped {
				s.act(serverID, `{"os-stop":null}`, http.StatusAccepted)
			}

			status, body := s.call("2.1", http.MethodPost, "/servers/"+serverID+"/action",
				`{"createImage":{"name":"quiet"}}`)

			s.Require().Equal(test.want, status, "%s", body)
			found := imagesNamed(s.T(), newSnapshotImageClient(s.T(), s.clients.compute.ProviderClient), "quiet")
			if test.want == http.StatusAccepted {
				s.Len(found, 1)
				return
			}
			s.JSONEq(`{"badRequest":{"code":400,"message":"`+quiesceRefusal+`"}}`, string(body))
			s.Empty(found)
			s.Nil(s.state(serverID).TaskState)
			s.newest(serverID, "create")
		})
	}
}

// Only a guest that runs is frozen. Its host deletes the image after the
// refusal, and a backup keeps the older ones.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L3558-L3568
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4570-L4640
func (s *crossServiceSuite) TestLiveSnapshotsMayRequireTheGuestAgent() {
	for _, test := range []struct{ action, recorded, event, result string }{
		{`{"createImage":{"name":"quiet"}}`, "createImage", "compute_snapshot_instance", "Success"},
		{`{"createBackup":{"name":"quiet","backup_type":"daily","rotation":1}}`,
			"createBackup", "compute_backup_instance", "Error"},
	} {
		for _, held := range []bool{false, true} {
			s.Run(test.recorded, func() {
				s.SetupTest()
				s.setImageProperties(map[string]string{"os_require_quiesce": "true"})
				serverID := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
				imageClient := newSnapshotImageClient(s.T(), s.clients.compute.ProviderClient)
				s.act(serverID, `{"os-stop":null}`, http.StatusAccepted)
				s.act(serverID, test.action, http.StatusAccepted)
				cold := imagesNamed(s.T(), imageClient, "quiet")
				s.Require().Len(cold, 1)
				s.act(serverID, `{"os-start":null}`, http.StatusAccepted)
				if held {
					s.control("/hold-images")
				}

				s.act(serverID, test.action, http.StatusAccepted)
				if held {
					s.Require().Len(imagesNamed(s.T(), imageClient, "quiet"), 2)
					s.control("/servers/" + serverID + "/complete-image")
				}

				kept := imagesNamed(s.T(), imageClient, "quiet")
				s.Require().Len(kept, 1)
				s.Equal(cold[0].ID, kept[0].ID)
				shown := s.state(serverID)
				s.Equal("ACTIVE", shown.Status)
				s.Nil(shown.TaskState)
				s.requireNewest(serverID, test.recorded, test.event, test.result)
				s.Equal(quiesceRefusal, s.recordedFault(serverID))
			})
		}
	}
}
