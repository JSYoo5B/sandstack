package server_test

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
)

var tinyClaim = map[string]int{"VCPU": 1, "MEMORY_MB": 512, "DISK_GB": 1}

// withPlacement restarts the suite's server with the Placement service on.
func (s *crossServiceSuite) withPlacement() placementCaller {
	s.T().Helper()
	s.instance = startPlacementServer(s.T())
	s.clients = newBootClients(s.T(), s.instance)
	s.token, s.projectID = primaryComputeToken(s.T(), s.instance)
	s.admin = computeRoleToken(s.T(), s.instance, s.projectID, "admin")
	return placementCaller{
		t: s.T(), instance: s.instance, token: placementAdmin(s.T(), s.instance).Token(),
	}
}

func (c placementCaller) consumerType(consumer string) string {
	c.t.Helper()
	var document struct {
		Type string `json:"consumer_type"`
	}
	body := c.must(http.StatusOK, http.MethodGet, "1.38", "/allocations/"+consumer, "")
	if err := json.Unmarshal(body, &document); err != nil {
		c.t.Fatalf("decode %s: %v", body, err)
	}
	return document.Type
}

type shownFailure struct {
	Status   string `json:"status"`
	Launched string `json:"OS-SRV-USG:launched_at"`
	Fault    struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"fault"`
}

func (s *crossServiceSuite) failure(serverID string) shownFailure {
	s.T().Helper()
	_, body := s.call("2.1", http.MethodGet, "/servers/"+serverID, "")
	var shown struct {
		Server shownFailure `json:"server"`
	}
	s.Require().NoError(json.Unmarshal(body, &shown), "%s", body)
	return shown.Server
}

func (s *crossServiceSuite) loseAttachment(volumeID string) {
	s.T().Helper()
	s.volumeAction(s.admin, volumeID, `{"os-reset_status":{"status":"available","attach_status":"detached"}}`)
}

func (s *crossServiceSuite) deleteVolume(volumeID string) {
	s.T().Helper()
	status, _, body := request(s.T(), s.instance, http.MethodDelete,
		volumePath+"/"+s.projectID+"/volumes/"+volumeID, "", map[string]string{"X-Auth-Token": s.token})
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
}

const localGuest = `"networks":"none","imageRef":"` + fixtureImageID + `"`

func rebuildWith(imageID string) string { return `{"rebuild":{"imageRef":"` + imageID + `"}}` }

func refusedReservation(volumeID, status string) string {
	return "Invalid input received: Invalid volume: Volume " + volumeID + " status must be available or downloading " +
		"to reserve, but the current status is " + status + ". (HTTP 400)"
}

// Nova checks that the volumes are in use before it accepts the rebuild, so a
// client meets this when a volume changes while the rebuild runs.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4014-L4058
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4261-L4300
func (s *crossServiceSuite) TestRebuildStopsAtAVolumeThatCinderRefuses() {
	placement := s.withPlacement()
	serverID := s.boot(localGuest)
	first, refused := s.attachData(serverID, "first"), s.attachData(serverID, "refused")
	before, launched := s.attachmentIDs(serverID), s.failure(serverID).Launched
	s.Require().Equal(tinyClaim, placement.held(serverID))
	s.control("/hold-actions")
	s.act(serverID, rebuildWith(fixtureImageID), http.StatusAccepted)
	s.extend(refused)

	s.control("/servers/" + serverID + "/complete-action")

	failed := s.failure(serverID)
	s.Equal("ERROR", failed.Status)
	s.Equal(http.StatusBadRequest, failed.Fault.Code)
	s.Equal(refusedReservation(refused, "extending"), failed.Fault.Message)
	s.Equal(launched, failed.Launched)
	_, events := s.newest(serverID, "rebuild")
	s.ElementsMatch(
		[]recordedEvent{{"rebuild_server", "Success"}, {"compute_rebuild_instance", "Error"}}, events)
	s.Equal(map[string]string{first: "reserved", refused: "extending"}, s.volumes())
	after := s.attachmentIDs(serverID)
	s.NotEqual(before[first], after[first])
	s.Equal(before[refused], after[refused])
	s.Empty(placement.held(serverID))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/volume/cinder.py#L788-L808
func (s *crossServiceSuite) TestRebuildReplacesAnAttachmentThatCinderLost() {
	for _, deleted := range []bool{false, true} {
		s.SetupTest()
		serverID := s.boot(localGuest)
		volumeID := s.attachData(serverID, "lost")
		before := s.attachmentIDs(serverID)[volumeID]
		s.control("/hold-actions")
		s.act(serverID, rebuildWith(fixtureImageID), http.StatusAccepted)
		s.loseAttachment(volumeID)
		if deleted {
			s.deleteVolume(volumeID)
		}

		s.control("/servers/" + serverID + "/complete-action")

		rebuilt := s.failure(serverID)
		if deleted {
			s.Equal("ERROR", rebuilt.Status)
			s.Equal(http.StatusNotFound, rebuilt.Fault.Code)
			s.Equal("Volume "+volumeID+" could not be found.", rebuilt.Fault.Message)
			continue
		}
		s.Equal("ACTIVE", rebuilt.Status)
		renewed := s.attachmentIDs(serverID)[volumeID]
		s.NotEqual(before, renewed)
		_, attached := s.attachmentStatus(renewed)
		s.Equal("attached", attached)
		s.Equal(map[string]string{volumeID: "in-use"}, s.volumes())
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3733-L3803
func (s *crossServiceSuite) TestReimageStopsAtARootVolumeThatCinderRefuses() {
	serverID := s.boot(`"networks":"none",` + imageRoot("false"))
	root := s.onlyVolume(serverID)
	s.control("/hold-actions")
	status, body := s.call("2.93", http.MethodPost, "/servers/"+serverID+"/action", rebuildWith(fixtureImageID))
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	s.extend(root.VolumeID)

	s.control("/servers/" + serverID + "/complete-action")

	failed := s.failure(serverID)
	s.Equal("ERROR", failed.Status)
	s.Equal(http.StatusBadRequest, failed.Fault.Code)
	s.Equal(refusedReservation(root.VolumeID, "extending"), failed.Fault.Message)
	s.Equal(root.AttachmentID, s.onlyVolume(serverID).AttachmentID)
	s.Equal(map[string]string{root.VolumeID: "extending"}, s.volumes())
}

// Nova waits for Cinder in proportion to the image's size, and the snapshot of
// a volume-backed server is an empty image.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3776-L3803
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/tests/functional/regressions/test_bug_2062127.py
func (s *crossServiceSuite) TestReimageWithAnEmptySnapshotImageTimesOut() {
	serverID := s.boot(`"networks":"none",` + imageRoot("false"))
	root := s.onlyVolume(serverID)
	s.act(serverID, `{"createImage":{"name":"empty"}}`, http.StatusAccepted)
	images := imagesNamed(s.T(), newSnapshotImageClient(s.T(), s.clients.compute.ProviderClient), "empty")
	s.Require().Len(images, 1)
	s.Require().Zero(images[0].SizeBytes)

	status, body := s.call("2.93", http.MethodPost, "/servers/"+serverID+"/action", rebuildWith(images[0].ID))

	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	failed := s.failure(serverID)
	s.Equal("ERROR", failed.Status)
	s.Equal("Build of instance "+serverID+" aborted: Failed to rebuild volume backed instance.", failed.Fault.Message)
	s.NotEqual(root.AttachmentID, s.onlyVolume(serverID).AttachmentID)
	s.Equal(map[string]string{root.VolumeID: "reserved"}, s.volumes())
	volume, err := volumes.Get(s.T().Context(), s.clients.volume, root.VolumeID).Extract()
	s.Require().NoError(err)
	s.Equal(images[0].ID, volume.VolumeImageMetadata["image_id"])
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2744-L2775
func (s *crossServiceSuite) TestReimageOfASharedRootVolumeIsRefused() {
	createMultiattachVolume(s.T(), s.instance, s.clients.volume)
	root, err := volumes.Create(s.T().Context(), s.clients.volume, volumes.CreateOpts{
		Name: "root", Size: 1, VolumeType: "shared", ImageID: fixtureImageID,
	}, nil).Extract()
	s.Require().NoError(err)
	status, _, body := request(s.T(), s.instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+root.ID+"/complete-create", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	s.Require().Equal(http.StatusNoContent, status, "%s", body)
	var servers []string
	for range 2 {
		status, body := s.call("2.60", http.MethodPost, "/servers",
			`{"server":{"name":"guest","flavorRef":"1","networks":"none","block_device_mapping_v2":[{"boot_index":0,`+
				`"uuid":"`+root.ID+`","source_type":"volume","destination_type":"volume"}]}}`)
		s.Require().Equal(http.StatusAccepted, status, "%s", body)
		var id string
		s.Require().NoError(json.Unmarshal(decodeComputeObject(s.T(), body, "server")["id"], &id))
		servers = append(servers, id)
	}
	other := s.onlyVolume(servers[1]).AttachmentID

	status, body = s.call("2.93", http.MethodPost, "/servers/"+servers[0]+"/action", rebuildWith(fixtureImageID))

	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	failed := s.failure(servers[0])
	s.Equal("ERROR", failed.Status)
	s.Equal(http.StatusInternalServerError, failed.Fault.Code)
	s.Equal("Build of instance "+servers[0]+" aborted: Failed to rebuild volume backed instance.", failed.Fault.Message)
	_, renewed := s.attachmentStatus(s.onlyVolume(servers[0]).AttachmentID)
	s.Equal("reserved", renewed)
	s.Equal(other, s.onlyVolume(servers[1]).AttachmentID)
	s.Equal("in-use", s.volumes()[root.ID])
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3805-L3814
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4014-L4058
func (s *crossServiceSuite) TestRebuildPreservingEphemeralEndsInError() {
	placement := s.withPlacement()
	serverID := s.boot(localGuest)

	s.act(serverID, `{"rebuild":{"imageRef":"`+fixtureImageID+`","preserve_ephemeral":true}}`, http.StatusAccepted)

	failed := s.failure(serverID)
	s.Equal("ERROR", failed.Status)
	s.Equal(http.StatusBadRequest, failed.Fault.Code)
	s.Equal("The current driver does not support preserving ephemeral partitions.", failed.Fault.Message)
	s.Empty(placement.held(serverID))

	s.actAsAdmin(serverID, `{"os-resetState":{"state":"active"}}`)
	s.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
	small := map[string]map[string]int{serverID: {"VCPU": 1, "MEMORY_MB": 2048, "DISK_GB": 20}}
	s.Equal(small, placement.hostConsumers(), "the migration has nothing to hold")
	s.act(serverID, `{"revertResize":null}`, http.StatusAccepted)
	s.Equal(small, placement.hostConsumers(), "the migration has nothing to give back")
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4039-L4048
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L738-L812
func (s *crossServiceSuite) TestDeletedVolumeStopsActionsThatCheckTheVolumes() {
	serverID := s.boot(localGuest)
	volumeID := s.attachData(serverID, "deleted")
	s.loseAttachment(volumeID)
	s.deleteVolume(volumeID)

	for _, action := range []string{
		rebuildWith(fixtureImageID), `{"rescue":null}`,
		`{"os-migrateLive":{"host":null,"block_migration":false,"disk_over_commit":false}}`,
	} {
		status, _, body := computeVersionCall(
			s.T(), s.instance, s.admin, "2.1", http.MethodPost, "/servers/"+serverID+"/action", action)

		s.Equal(http.StatusInternalServerError, status, "%s: %s", action, body)
		s.Contains(string(body), "nova.exception.VolumeNotFound", action)
	}
	s.Equal("ACTIVE", s.server(serverID).Status)
}

// The scheduler has claimed the host by the time a volume is refused, and Nova
// drops that claim only for a later failure.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7443-L7535
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2548-L2558
func (s *crossServiceSuite) TestUnshelveStopsAtAVolumeInAnErrorState() {
	placement := s.withPlacement()
	serverID := s.boot(localGuest)
	first, broken := s.attachData(serverID, "first"), s.attachData(serverID, "broken")
	s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
	s.Require().Empty(placement.held(serverID))
	s.volumeAction(s.admin, broken, `{"os-reset_status":{"status":"error"}}`)

	s.act(serverID, `{"unshelve":null}`, http.StatusAccepted)

	s.Equal("SHELVED_OFFLOADED", s.state(serverID).Status)
	s.Nil(s.state(serverID).TaskState)
	_, events := s.newest(serverID, "unshelve")
	s.ElementsMatch([]recordedEvent{
		{"get_image_info", "Success"}, {"schedule_instances", "Success"}, {"compute_unshelve_instance", "Error"},
	}, events)
	s.Equal(map[string]string{first: "in-use", broken: "error"}, s.volumes())
	s.Equal(tinyClaim, placement.held(serverID))

	s.volumeAction(s.admin, broken, `{"os-reset_status":{"status":"available"}}`)
	s.act(serverID, `{"unshelve":null}`, http.StatusAccepted)

	s.Equal("ACTIVE", s.state(serverID).Status)
	s.Equal(map[string]string{first: "in-use", broken: "in-use"}, s.volumes())
	s.Equal(tinyClaim, placement.held(serverID))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5253-L5299
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2476-L2500
func (s *crossServiceSuite) TestAttachRefusesABrokenOrMappedVolume() {
	first, second := s.boot(localGuest), s.boot(localGuest)
	mapped := s.attachData(first, "mapped")
	s.loseAttachment(mapped)
	broken := createDataVolume(s.T(), s.instance, s.clients.volume, "broken")
	s.volumeAction(s.admin, broken, `{"os-reset_status":{"status":"error"}}`)
	attach := func(serverID, volumeID string) string {
		status, body := s.call("2.1", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
			`{"volumeAttachment":{"volumeId":"`+volumeID+`"}}`)
		s.Equal(http.StatusBadRequest, status, "%s", body)
		return string(body)
	}

	s.Contains(attach(second, mapped), "volume "+mapped+" is already attached to instances: "+first)
	s.Contains(attach(first, mapped), "volume "+mapped+" is already attached to instances: "+first)
	s.Contains(attach(first, broken), "Invalid input received: Invalid volume: Volume attachments can not be created "+
		"if the volume is in an error state.")

	attached := s.attachData(second, "old")
	s.volumeAction(s.admin, attached, `{"os-reset_status":{"migration_status":"error"}}`)
	status, _, body := computeVersionCall(s.T(), s.instance, s.admin, "2.1", http.MethodPut,
		"/servers/"+second+"/os-volume_attachments/"+attached, `{"volumeAttachment":{"volumeId":"`+mapped+`"}}`)
	s.Equal(http.StatusBadRequest, status, "%s", body)
	s.Contains(string(body), "volume "+mapped+" is already attached to instances: "+first)
	s.Equal("in-use", s.volumes()[attached])
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2694-L2732
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5408-L5436
func (s *crossServiceSuite) TestDetachFromAnOffloadedServerIgnoresTheVolumeState() {
	serverID := s.boot(localGuest)
	busy, lost := s.attachData(serverID, "busy"), s.attachData(serverID, "lost")
	s.act(serverID, `{"shelve":null}`, http.StatusAccepted)
	s.volumeAction(s.admin, busy, `{"os-reset_status":{"status":"backing-up"}}`)
	s.loseAttachment(lost)

	for _, volumeID := range []string{busy, lost} {
		status, body := s.call("2.20", http.MethodDelete, "/servers/"+serverID+"/os-volume_attachments/"+volumeID, "")
		s.Equal(http.StatusAccepted, status, "%s", body)
	}

	s.Empty(s.attachmentIDs(serverID))
	s.Equal(map[string]string{busy: "available", lost: "available"}, s.volumes())
	status, body := s.call("2.20", http.MethodPost, "/servers/"+serverID+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+lost+`"}}`)
	s.Equal(http.StatusOK, status, "%s", body)
	s.Len(s.attachmentIDs(serverID), 1)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/tasks/migrate.py#L95-L125
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6333-L6363
func (s *crossServiceSuite) TestRefusedMovesReturnTheClaimToTheServer() {
	placement := s.withPlacement()
	resized, migrated := s.boot(localGuest), s.boot(localGuest)
	refused := s.attachData(resized, "refused")
	s.extend(refused)

	s.act(resized, `{"shelve":null}`, http.StatusAccepted)

	s.Equal("SHELVED", s.state(resized).Status)
	s.Equal(tinyClaim, placement.held(resized))
	s.Equal("unknown", placement.consumerType(resized))

	s.volumeAction(s.admin, refused, `{"os-reset_status":{"status":"in-use"}}`)
	s.actAsAdmin(resized, `{"shelveOffload":null}`)
	s.act(resized, `{"unshelve":null}`, http.StatusAccepted)
	s.extend(refused)
	s.act(resized, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
	s.actAsAdmin(migrated, `{"migrate":null}`)

	s.Equal("ERROR", s.server(resized).Status)
	s.Equal(map[string]map[string]int{resized: tinyClaim, migrated: tinyClaim}, placement.hostConsumers())
	s.Equal("COMPUTE_INSTANCE", placement.consumerType(resized))
	s.Equal("COMPUTE_INSTANCE", placement.consumerType(migrated))

	s.act(migrated, `{"shelve":null}`, http.StatusAccepted)
	s.act(migrated, `{"unshelve":null}`, http.StatusAccepted)

	s.Equal("unknown", placement.consumerType(migrated))
}

// Nova gives the old claim back only on the source host, which a refused volume
// keeps the revert from reaching.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5636-L5735
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/resource_tracker.py#L1812-L1868
func (s *crossServiceSuite) TestRefusedRevertLeavesTheOldClaimToItsMigration() {
	placement := s.withPlacement()
	serverID := s.boot(localGuest)
	refused := s.attachData(serverID, "refused")
	s.act(serverID, `{"resize":{"flavorRef":"2"}}`, http.StatusAccepted)
	resizing := placement.hostConsumers()
	s.Require().Len(resizing, 2)
	s.extend(refused)

	s.act(serverID, `{"revertResize":null}`, http.StatusAccepted)

	s.Equal("ERROR", s.server(serverID).Status)
	s.Equal(resizing, placement.hostConsumers())

	status, body := s.call("2.1", http.MethodDelete, "/servers/"+serverID, "")
	s.Require().Equal(http.StatusNoContent, status, "%s", strings.TrimSpace(string(body)))

	delete(resizing, serverID)
	s.Equal(resizing, placement.hostConsumers())
}
