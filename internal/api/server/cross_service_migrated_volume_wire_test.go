package server_test

import (
	"encoding/json"
	"net/http"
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
	s.Require().Len(shown.Volume.Attachments, 1)
	return shown.Volume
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
	migrate := func(outcome string) migratedVolume {
		s.volumeAction(s.admin, volumeID, `{"os-migrate_volume":{"host":"sandstack@sandstack"}}`)
		finished, _, body := request(s.T(), s.instance, http.MethodPut,
			"/_sandstack/volume/volumes/"+volumeID+"/"+outcome, "", adminHeaders)
		s.Require().Equal(http.StatusNoContent, finished, "%s", body)
		return s.migrated(volumeID)
	}
	before, mapped := s.migrated(volumeID).Attachments[0], s.onlyVolume(serverID)

	failed := migrate("fail-migrate")
	afterFailure := s.onlyVolume(serverID)
	completed := migrate("complete-migrate")
	afterSuccess := s.onlyVolume(serverID)

	s.Equal("error", failed.Migration)
	s.Equal(before, failed.Attachments[0])
	s.Equal(mapped, afterFailure)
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
