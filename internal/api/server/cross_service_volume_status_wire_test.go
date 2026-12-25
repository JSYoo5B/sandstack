package server_test

import (
	"net/http"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
)

func (s *crossServiceSuite) volumeRequest(token, path, body string, want int) []byte {
	s.T().Helper()
	status, _, response := request(s.T(), s.instance, http.MethodPost, volumePath+"/"+s.projectID+path, body,
		map[string]string{"X-Auth-Token": token, "OpenStack-API-Version": "volume 3.64"})
	s.Require().Equal(want, status, "%s", response)
	return response
}

func (s *crossServiceSuite) typedVolume(volumeType string) string {
	s.T().Helper()
	volume, err := volumes.Create(s.T().Context(), s.clients.volume,
		volumes.CreateOpts{Size: 1, VolumeType: volumeType}, nil).Extract()
	s.Require().NoError(err)
	s.volumeAction(s.admin, volume.ID, `{"os-reset_status":{"status":"available"}}`)
	return volume.ID
}

// The driver looks at the encryption before it looks for the guest.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L2481-L2495
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/utils.py#L80-L125
func (s *crossServiceSuite) TestVolumesEncryptedWithLUKSCannotBeSwapped() {
	for _, test := range []struct {
		name, provider, old, replacement string
		swapped                          bool
	}{
		{"new volume", "luks", "ordinary", "secret", false},
		{"old volume", "luks", "secret", "ordinary", false},
		{"another provider", "plain", "ordinary", "secret", true},
	} {
		s.Run(test.name, func() {
			s.SetupTest()
			typeID := createdID(s.T(), s.volumeRequest(s.admin, "/types",
				`{"volume_type":{"name":"secret"}}`, http.StatusOK), "volume_type")
			s.volumeRequest(s.admin, "/types/"+typeID+"/encryption", `{"encryption":{"provider":"`+test.provider+
				`","control_location":"front-end","cipher":"aes-xts-plain64","key_size":256}}`, http.StatusOK)
			s.volumeRequest(s.admin, "/types", `{"volume_type":{"name":"ordinary"}}`, http.StatusOK)
			serverID := s.boot(localGuest)
			oldID, newID := s.typedVolume(test.old), s.typedVolume(test.replacement)
			status, body := s.call("2.1", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
				`{"volumeAttachment":{"volumeId":"`+oldID+`"}}`)
			s.Require().Equal(http.StatusOK, status, "%s", body)
			s.volumeAction(s.admin, oldID, `{"os-reset_status":{"migration_status":"success"}}`)
			attachments := s.attachmentIDs(serverID)

			status, _, body = computeVersionCall(s.T(), s.instance, s.admin, "2.1", http.MethodPut,
				"/servers/"+serverID+"/os-volume_attachments/"+oldID,
				`{"volumeAttachment":{"volumeId":"`+newID+`"}}`)

			s.Require().Equal(http.StatusAccepted, status, "%s", body)
			if test.swapped {
				s.Equal(map[string]string{oldID: "available", newID: "in-use"}, s.volumes())
				s.requireNewest(serverID, "swap_volume", "compute_swap_volume", "Success")
				return
			}
			s.Equal(map[string]string{oldID: "in-use", newID: "available"}, s.volumes())
			s.Equal(attachments, s.attachmentIDs(serverID))
			s.requireNewest(serverID, "swap_volume", "compute_swap_volume", "Error")
			s.Equal("NotImplementedError", s.recordedFault(serverID))
		})
	}
}

// Nova keeps its mapping of a volume that Cinder deletes.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L475-L481
func (s *crossServiceSuite) TestAnOffloadedServerListsAVolumeDeletedUnderItsReservation() {
	serverID := s.boot(localGuest)
	volumeID := s.attachData(serverID, "data")
	s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
	s.Require().Equal(map[string]string{volumeID: "reserved"}, s.volumes())
	s.volumeAction(s.admin, volumeID, `{"os-reset_status":{"status":"available"}}`)

	s.deleteVolume(volumeID)

	s.Empty(s.volumes())
	listed := s.server(serverID).Volumes
	s.Require().Len(listed, 1)
	s.Equal(volumeID, listed[0].ID)
	status, body := s.call("2.1", http.MethodDelete, "/servers/"+serverID, "")
	s.Equal(http.StatusNoContent, status, "%s", body)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/utils.py#L706-L729
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2438-L2470
func (s *crossServiceSuite) TestMultiattachReservationNamesEveryStatus() {
	s.volumeRequest(s.admin, "/types",
		`{"volume_type":{"name":"shared","extra_specs":{"multiattach":"<is> True"}}}`, http.StatusOK)
	volumeID := s.typedVolume("shared")
	s.volumeAction(s.admin, volumeID, `{"os-reset_status":{"status":"maintenance"}}`)
	serverID := s.boot(localGuest)
	refusal := "Invalid volume: Volume " + volumeID + " status must be available or in-use or downloading " +
		"to reserve, but the current status is maintenance."

	direct := s.volumeRequest(s.token, "/attachments",
		`{"attachment":{"volume_uuid":"`+volumeID+`"}}`, http.StatusBadRequest)
	attachStatus, attached := s.call("2.60", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+volumeID+`"}}`)
	bootStatus, booted := s.call("2.60", http.MethodPost, "/servers",
		`{"server":{"name":"guest","flavorRef":"1","networks":"none","block_device_mapping_v2":[{"boot_index":0,`+
			`"uuid":"`+fixtureImageID+`","source_type":"image","destination_type":"local"},{"boot_index":-1,"uuid":"`+
			volumeID+`","source_type":"volume","destination_type":"volume"}],"imageRef":"`+fixtureImageID+`"}}`)

	s.JSONEq(cinderBadRequest(refusal), string(direct))
	s.Equal(http.StatusBadRequest, attachStatus)
	s.Contains(string(attached), refusal+" (HTTP 400)")
	s.Equal(http.StatusBadRequest, bootStatus)
	s.Contains(string(booted), refusal+" (HTTP 400)")
}
