package server_test

import (
	"net/http"
)

// Nova is not told that Cinder lost the attachment, so its mapping stays.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2591-L2664
func (s *crossServiceSuite) TestAServerKeepsAVolumeWhoseReservationIsRemoved() {
	project := volumePath + "/" + s.projectID
	for name, remove := range map[string]func(volume, attachment string){
		"attachment delete": func(_, attachment string) {
			status, _, body := request(s.T(), s.instance, http.MethodDelete, project+"/attachments/"+attachment, "",
				map[string]string{"X-Auth-Token": s.token, "OpenStack-API-Version": "volume 3.27"})
			s.Require().Equal(http.StatusOK, status, "%s", body)
		},
		"os-detach": func(volume, _ string) {
			s.volumeAction(s.token, volume, `{"os-detach":{}}`)
		},
		"os-force_detach": func(volume, _ string) {
			s.volumeAction(s.admin, volume, `{"os-force_detach":{}}`)
		},
	} {
		s.Run(name, func() {
			s.SetupTest()
			volume := createBootableVolume(s.T(), s.instance, s.clients.volume)
			s.control("/hold-builds")
			serverID := s.boot(`"networks":"none","block_device_mapping_v2":[{"boot_index":0,"uuid":"` +
				volume + `","source_type":"volume","destination_type":"volume"}]`)
			before := s.attachmentIDs(serverID)
			s.Require().Contains(before, volume)

			remove(volume, before[volume])

			s.Equal("available", s.volumes()[volume])
			s.Equal(before, s.attachmentIDs(serverID))
			shown := s.server(serverID).Volumes
			s.Require().Len(shown, 1)
			s.Equal(volume, shown[0].ID)
			status, body := s.call("2.1", http.MethodDelete, "/servers/"+serverID, "")
			s.Require().Equal(http.StatusNoContent, status, "%s", body)
			s.Equal(map[string]string{volume: "available"}, s.volumes())
		})
	}
}

// The other server's attachment lets the detach begin. Nova ignores that its
// own attachment is gone, so nothing ends the detach in Cinder.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/volume/cinder.py#L789-L808
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L799-L820
func (s *crossServiceSuite) TestADetachOfALostAttachmentOfASharedVolumeForgetsIt() {
	service := imagePolicyToken(s.T(), s.instance, s.projectID, "service")
	s.volumeRequest(s.admin, "/types",
		`{"volume_type":{"name":"shared","extra_specs":{"multiattach":"<is> True"}}}`, http.StatusOK)
	volume := s.typedVolume("shared")
	first := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	second := s.boot(`"networks":"none","imageRef":"` + fixtureImageID + `"`)
	for _, serverID := range []string{first, second} {
		status, body := s.call("2.60", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
			`{"volumeAttachment":{"volumeId":"`+volume+`"}}`)
		s.Require().Equal(http.StatusOK, status, "%s", body)
	}
	lost := s.attachmentIDs(first)
	sendWithServiceToken(s.T(), s.instance, http.MethodDelete,
		volumePath+"/"+s.projectID+"/attachments/"+lost[volume], "", s.token, service, http.StatusOK)
	s.Require().Equal(lost, s.attachmentIDs(first))
	s.Require().Equal("in-use", s.volumes()[volume])

	status, body := s.call("2.1", http.MethodDelete, "/servers/"+first+"/os-volume_attachments/"+volume, "")

	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	s.Empty(s.attachmentIDs(first))
	s.Contains(s.attachmentIDs(second), volume)
	s.Equal("detaching", s.volumes()[volume])
}
