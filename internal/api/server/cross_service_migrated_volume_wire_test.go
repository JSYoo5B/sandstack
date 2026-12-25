package server_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
)

type migratedVolume struct {
	Status      string `json:"status"`
	Migration   string `json:"migration_status"`
	Attachments []struct {
		ID       string `json:"attachment_id"`
		ServerID string `json:"server_id"`
		Device   string `json:"device"`
	} `json:"attachments"`
}

func (s *crossServiceSuite) migrated(volumeID string) migratedVolume {
	s.T().Helper()
	status, _, body := request(s.T(), s.instance, http.MethodGet,
		volumePath+"/"+s.projectID+"/volumes/"+volumeID, "", map[string]string{"X-Auth-Token": s.admin})
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var shown struct {
		Volume migratedVolume `json:"volume"`
	}
	s.Require().NoError(json.Unmarshal(body, &shown))
	s.Require().NotEmpty(shown.Volume.Attachments)
	return shown.Volume
}

func (s *crossServiceSuite) migrate(volumeID, outcome string) migratedVolume {
	s.T().Helper()
	s.volumeAction(s.admin, volumeID, `{"os-migrate_volume":{"host":"sandstack@sandstack"}}`)
	status, _, body := request(s.T(), s.instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+volumeID+"/"+outcome, "", adminHeaders)
	s.Require().Equal(http.StatusNoContent, status, "%s", body)
	return s.migrated(volumeID)
}

// Cinder migrates an attached volume through Nova, which attaches the new volume
// with an attachment of its own and deletes the old one. Cinder then moves that
// attachment to the ID of the migrated volume.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5561-L5564
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L8305-L8315
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2652-L2658
func (s *crossServiceSuite) TestMigratingAnAttachedVolumeRenewsItsAttachment() {
	serverID := s.boot(localGuest)
	volumeID := s.attachData(serverID, "data")
	before, mapped := s.migrated(volumeID).Attachments[0], s.onlyVolume(serverID)

	failed := s.migrate(volumeID, "fail-migrate")
	afterFailure := s.onlyVolume(serverID)
	s.newest(serverID, "attach_volume")
	completed := s.migrate(volumeID, "complete-migrate")
	afterSuccess := s.onlyVolume(serverID)

	s.Equal("error", failed.Migration)
	s.Equal(before, failed.Attachments[0])
	s.Equal(mapped, afterFailure)
	s.requireNewest(serverID, "swap_volume", "compute_swap_volume", "Success")
	s.Equal("success", completed.Migration)
	s.Equal("in-use", completed.Status)
	s.NotEqual(before.ID, completed.Attachments[0].ID)
	s.Equal(before.ServerID, completed.Attachments[0].ServerID)
	s.Equal(before.Device, completed.Attachments[0].Device)
	s.Equal(completed.Attachments[0].ID, afterSuccess.AttachmentID)
	afterSuccess.AttachmentID = mapped.AttachmentID
	s.Equal(mapped, afterSuccess, "Nova keeps its block device mapping")
	gone, _ := s.attachmentStatus(before.ID)
	s.Equal(http.StatusNotFound, gone)
	found, attached := s.attachmentStatus(completed.Attachments[0].ID)
	s.Equal(http.StatusOK, found)
	s.Equal("attached", attached)
	status, body := s.call("2.1", http.MethodDelete, "/servers/"+serverID+"/os-volume_attachments/"+volumeID, "")
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	s.Equal(map[string]string{volumeID: "available"}, s.volumes())
}

// Nova checks the server before it records the action, and libvirt refuses LUKS after.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5507-L5567
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L2481-L2495
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2464-L2485
func (s *crossServiceSuite) TestMigrationsFailWhenNovaRefusesTheSwap() {
	for _, test := range []struct {
		name, prepare, migration, action string
	}{
		{"stopped", `{"os-stop":null}`, "error", "stop"},
		{"paused", `{"pause":null}`, "success", "swap_volume"},
		{"locked", `{"lock":null}`, "success", "swap_volume"},
	} {
		s.Run(test.name, func() {
			serverID := s.boot(localGuest)
			volumeID := s.attachData(serverID, test.name)
			s.act(serverID, test.prepare, http.StatusAccepted)
			before := s.migrated(volumeID)

			after := s.migrate(volumeID, "complete-migrate")

			s.Equal(test.migration, after.Migration)
			s.Equal("in-use", after.Status)
			s.Equal(test.migration == "error", before.Attachments[0].ID == after.Attachments[0].ID)
			s.newest(serverID, test.action)
		})
	}
}

func (s *crossServiceSuite) TestMigratingAnAttachedLUKSVolumeFailsInNova() {
	typePath := volumePath + "/" + s.projectID + "/types"
	headers := map[string]string{"X-Auth-Token": s.admin}
	status, _, body := request(s.T(), s.instance, http.MethodPost, typePath, `{"volume_type":{"name":"sealed"}}`, headers)
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var created struct {
		Type struct {
			ID string `json:"id"`
		} `json:"volume_type"`
	}
	s.Require().NoError(json.Unmarshal(body, &created))
	status, _, body = request(s.T(), s.instance, http.MethodPost, typePath+"/"+created.Type.ID+"/encryption",
		`{"encryption":{"provider":"luks","control_location":"front-end","cipher":"aes-xts-plain64","key_size":256}}`,
		headers)
	s.Require().Equal(http.StatusOK, status, "%s", body)
	serverID := s.boot(localGuest)
	volumeID := createDataVolume(s.T(), s.instance, s.clients.volume, "data")
	s.volumeAction(s.admin, volumeID, `{"os-retype":{"new_type":"sealed","migration_policy":"on-demand"}}`)
	status, body = s.call("2.1", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+volumeID+`"}}`)
	s.Require().Equal(http.StatusOK, status, "%s", body)
	before := s.migrated(volumeID)

	after := s.migrate(volumeID, "complete-migrate")

	s.requireNewest(serverID, "swap_volume", "compute_swap_volume", "Error")
	s.Equal("error", after.Migration)
	s.Equal("in-use", after.Status)
	s.Equal(before.Attachments, after.Attachments)
}

func (s *crossServiceSuite) TestMigratingAVolumeAttachedOutsideNovaFails() {
	volumeID := createDataVolume(s.T(), s.instance, s.clients.volume, "data")
	s.volumeAction(s.admin, volumeID, `{"os-attach":{"host_name":"client","mountpoint":"/dev/vdb"}}`)
	before := s.migrated(volumeID)

	after := s.migrate(volumeID, "complete-migrate")

	s.Equal("error", after.Migration)
	s.Equal("in-use", after.Status)
	s.Equal(before.Attachments, after.Attachments)
}

func (s *crossServiceSuite) TestMigrationsStillSwapAfterAStatusReset() {
	serverID := s.boot(localGuest)
	volumeID := s.attachData(serverID, "data")
	s.volumeAction(s.admin, volumeID, `{"os-migrate_volume":{"host":"sandstack@sandstack"}}`)
	s.volumeAction(s.admin, volumeID, `{"os-reset_status":{"migration_status":"none"}}`)

	status, _, body := request(s.T(), s.instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+volumeID+"/complete-migrate", "", adminHeaders)

	s.Require().Equal(http.StatusNoContent, status, "%s", body)
	s.requireNewest(serverID, "swap_volume", "compute_swap_volume", "Success")
	s.Equal("success", s.migrated(volumeID).Migration)
}

// Nova counts only the attachments that can write.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5464-L5505
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5535-L5546
func (s *crossServiceSuite) TestMigratingASharedVolumeNeedsReadOnlyAttachments() {
	s.volumeRequest(s.admin, "/types",
		`{"volume_type":{"name":"shared","extra_specs":{"multiattach":"<is> True"}}}`, http.StatusOK)
	for _, test := range []struct {
		name, readOnly, migration, action string
	}{
		{"writable", "false", "error", "attach_volume"},
		{"read-only", "true", "success", "swap_volume"},
	} {
		s.Run(test.name, func() {
			volumeID := s.typedVolume("shared")
			s.volumeAction(s.admin, volumeID, `{"os-update_readonly_flag":{"readonly":`+test.readOnly+`}}`)
			servers := []string{s.boot(localGuest), s.boot(localGuest)}
			for _, serverID := range servers {
				status, body := s.call("2.60", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
					`{"volumeAttachment":{"volumeId":"`+volumeID+`"}}`)
				s.Require().Equal(http.StatusOK, status, "%s", body)
			}
			before := s.migrated(volumeID)
			s.Require().Len(before.Attachments, 2)

			after := s.migrate(volumeID, "complete-migrate")

			s.Equal(test.migration, after.Migration)
			s.Equal("in-use", after.Status)
			s.Len(after.Attachments, 2)
			for _, serverID := range servers {
				s.newest(serverID, test.action)
			}
			for _, attachment := range before.Attachments {
				found, _ := s.attachmentStatus(attachment.ID)
				s.Equal(test.migration == "error", found == http.StatusOK)
			}
		})
	}
}

// The compute manager looks for the guest after Nova has recorded the action.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L2481-L2500
func (s *crossServiceSuite) TestMigratingTheVolumeOfALostGuestFails() {
	serverID, volumeID := s.imageBackedWithoutGuest(`"none"`)
	before := s.migrated(volumeID)

	after := s.migrate(volumeID, "complete-migrate")

	s.requireNewest(serverID, "swap_volume", "compute_swap_volume", "Error")
	s.Equal("error", after.Migration)
	s.Equal(before.Attachments, after.Attachments)
}

func (s *crossServiceSuite) TestMigratingTheVolumeOfABusyServerFails() {
	serverID := s.boot(localGuest)
	volumeID := s.attachData(serverID, "data")
	before := s.migrated(volumeID)
	s.control("/hold-actions")
	s.act(serverID, `{"reboot":{"type":"HARD"}}`, http.StatusAccepted)

	after := s.migrate(volumeID, "complete-migrate")

	s.newest(serverID, "reboot")
	s.Equal("error", after.Migration)
	s.Equal(before.Attachments, after.Attachments)
}

func (s *crossServiceSuite) TestOneOfManyMigrationOutcomesSwapsTheVolume() {
	serverID := s.boot(localGuest)
	volumeID := s.attachData(serverID, "data")
	s.volumeAction(s.admin, volumeID, `{"os-migrate_volume":{"host":"sandstack@sandstack"}}`)
	statuses := make([]int, 8)
	var finished sync.WaitGroup

	for i := range statuses {
		finished.Go(func() {
			statuses[i], _, _ = request(s.T(), s.instance, http.MethodPut,
				"/_sandstack/volume/volumes/"+volumeID+"/complete-migrate", "", adminHeaders)
		})
	}
	finished.Wait()

	slices.Sort(statuses)
	s.Equal(http.StatusNoContent, statuses[0])
	s.Equal(slices.Repeat([]int{http.StatusConflict}, len(statuses)-1), statuses[1:])
	status, body := s.call("2.1", http.MethodGet, "/servers/"+serverID+"/os-instance-actions", "")
	s.Require().Equal(http.StatusOK, status, "%s", body)
	s.Equal(1, strings.Count(string(body), `"swap_volume"`), "%s", body)
}
