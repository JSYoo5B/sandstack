package server_test

import "net/http"

const imageRootVolume = `{"boot_index":0,"uuid":"` + fixtureImageID +
	`","source_type":"image","destination_type":"volume","volume_size":1,"delete_on_termination":`

// Nova connects the existing volumes first, so the abort comes before the root
// volume is created from the image.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/block_device.py#L963-L1011
func (s *crossServiceSuite) TestALostReservationAbortsBeforeTheRootVolumeIsCreated() {
	data := createDataVolume(s.T(), s.instance, s.clients.volume, "data")
	s.control("/hold-builds")
	serverID := s.boot(`"networks":"none","block_device_mapping_v2":[` + imageRootVolume + `false},` +
		`{"boot_index":-1,"uuid":"` + data + `","source_type":"volume","destination_type":"volume"}]`)
	mapped := s.attachmentIDs(serverID)
	s.volumeAction(s.token, data, `{"os-detach":{}}`)

	s.control("/servers/" + serverID + "/complete-create")

	built := s.server(serverID)
	s.Equal("ERROR", built.Status)
	s.Equal("Build of instance "+serverID+" aborted: Volume attachment "+mapped[data]+" could not be found.",
		built.Fault.Message)
	s.Equal(map[string]string{data: "available"}, s.volumes())
	s.Equal(mapped, s.attachmentIDs(serverID))
}

// A snapshot precedes an image, so the quota that is left goes to the data volume.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/block_device.py#L963-L1011
func (s *crossServiceSuite) TestASnapshotVolumeIsCreatedBeforeAnImageRoot() {
	source := createBootableVolume(s.T(), s.instance, s.clients.volume)
	snapshotID := createVolumeSnapshot(s.T(), s.instance, s.clients.volume, source)
	status, _, body := request(s.T(), s.instance, http.MethodPut,
		volumePath+"/"+s.projectID+"/os-quota-sets/"+s.projectID, `{"quota_set":{"volumes":3}}`,
		map[string]string{"X-Auth-Token": s.admin})
	s.Require().Equal(http.StatusOK, status, "%s", body)

	serverID := s.boot(`"networks":"none","block_device_mapping_v2":[` + imageRootVolume + `true},` +
		`{"boot_index":-1,"uuid":"` + snapshotID +
		`","source_type":"snapshot","destination_type":"volume","volume_size":1}]`)

	built := s.server(serverID)
	s.Equal("ERROR", built.Status)
	s.Contains(built.Fault.Message, "Maximum number of volumes allowed (3) exceeded for quota 'volumes'.")
	s.Require().Len(built.Volumes, 1)
	s.Equal(map[string]string{source: "available", built.Volumes[0].ID: "available"}, s.volumes())
}

func (s *crossServiceSuite) TestExistingVolumesConnectInRequestOrder() {
	root := createBootableVolume(s.T(), s.instance, s.clients.volume)
	data := createDataVolume(s.T(), s.instance, s.clients.volume, "data")
	s.control("/hold-builds")
	serverID := s.boot(`"networks":"none","block_device_mapping_v2":[` +
		`{"boot_index":-1,"uuid":"` + data + `","source_type":"volume","destination_type":"volume"},` +
		`{"boot_index":0,"uuid":"` + root + `","source_type":"volume","destination_type":"volume"}]`)
	mapped := s.attachmentIDs(serverID)
	s.volumeAction(s.token, root, `{"os-detach":{}}`)
	s.volumeAction(s.token, data, `{"os-detach":{}}`)

	s.control("/servers/" + serverID + "/complete-create")

	s.Contains(s.server(serverID).Fault.Message, mapped[data])
}
