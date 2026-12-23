package compute_test

import (
	"fmt"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	appimage "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	imagedomain "github.com/JSYoo5B/sandstack/internal/domain/image"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func (s *ServersSuite) shelvedImages() []imagedomain.Image {
	var shelved []imagedomain.Image
	for _, image := range s.images.List(serverProject, appimage.ListFilter{}) {
		if image.ID != serverImage {
			shelved = append(shelved, image)
		}
	}
	return shelved
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4566-L4607
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/utils.py#L1253-L1283
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L7239-L7297
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L7324-L7393
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/conf/compute.py#L1227-L1246
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L7435-L7543
func (s *ServersSuite) TestShelveSnapshotsImageBackedServerAndUnshelveDeletesImage() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	serverID := s.bootFromImage("web", serverImage)
	s.Require().NoError(s.compute.SetPower(s.request("req-stop"), serverID, false))
	before, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)

	shelveErr := s.servers.Shelve(s.request("req-shelve"), serverID)

	s.Require().NoError(shelveErr)
	shelved, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal(domain.StatusShelvedOffloaded, shelved.Status())
	s.Empty(shelved.TaskState)
	s.Equal(before.Ports, shelved.Ports)
	s.Equal(before.Networks, shelved.Networks)
	s.Empty(shelved.AvailabilityZone)
	images := s.shelvedImages()
	s.Require().Len(images, 1)
	image := images[0]
	s.Equal("web-shelved", image.Name)
	s.Equal("active", image.Status())
	s.Equal(map[string]string{
		"base_image_ref": serverImage,
		"instance_uuid":  serverID,
		"user_id":        serverUser,
		"image_type":     "snapshot",
		"image_location": "snapshot",
		"image_state":    "available",
		"owner_id":       serverProject,
	}, image.Properties)
	s.Equal(image.ID, shelved.ShelvedImageID)
	action, err := s.compute.GetAction(serverProject, serverID, "req-shelve")
	s.Require().NoError(err)
	s.Equal(domain.ActionShelve, action.Name)

	unshelveErr := s.servers.Unshelve(s.request("req-unshelve"), serverID)

	s.Require().NoError(unshelveErr)
	unshelved, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal(domain.StatusActive, unshelved.Status())
	s.Empty(unshelved.ShelvedImageID)
	s.Empty(s.shelvedImages())
	action, err = s.compute.GetAction(serverProject, serverID, "req-unshelve")
	s.Require().NoError(err)
	s.Equal(domain.ActionUnshelve, action.Name)
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4592-L4607
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L7324-L7393
func (s *ServersSuite) TestShelveVolumeBackedServerKeepsVolumesWithoutImage() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	rootID := s.bootableVolume()
	created, err := s.servers.Create(s.request("req-create"), volumeBoot("db", app.BlockDevice{
		SourceType: app.BlockDeviceSourceVolume, UUID: rootID, BootIndex: bootIndex(0),
	}))
	s.Require().NoError(err)
	serverID := created.Server.ID
	attachments := app.NewAttachments(s.compute, s.volumes)
	_, err = attachments.Attach(s.request("req-attach"), serverID, serverVolume, "")
	s.Require().NoError(err)
	imagesBefore := s.imageCount()

	shelveErr := s.servers.Shelve(s.request("req-shelve"), serverID)

	s.Require().NoError(shelveErr)
	s.Equal(imagesBefore, s.imageCount())
	shelved, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal(domain.StatusShelvedOffloaded, shelved.Status())
	s.Empty(shelved.ShelvedImageID)
	s.ElementsMatch([]string{rootID, serverVolume}, shelved.AttachedVolumeIDs)
	for _, volumeID := range []string{rootID, serverVolume} {
		volume, err := s.volumes.Get(serverProject, volumeID)
		s.Require().NoError(err)
		s.Equal(volumedomain.StateReserved, volume.State)
	}
	s.Require().NoError(s.servers.Unshelve(s.request("req-unshelve"), serverID))
	unshelved, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal(domain.StatusActive, unshelved.Status())
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4566-L4573
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4609-L4612
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4729-L4733
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/policies/shelve.py#L59-L68
func (s *ServersSuite) TestShelveActionsRejectRequestsBeforeChangingState() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	activeID := s.bootFromImage("active", serverImage)
	lockedID := s.bootFromImage("locked", serverImage)
	s.Require().NoError(s.compute.Lock(s.request("req-lock"), lockedID))
	pausedID := s.bootFromImage("paused", serverImage)
	s.Require().NoError(s.compute.Pause(s.request("req-pause"), pausedID))
	s.compute.SetHoldImages(true)
	pendingID := s.bootFromImage("pending", serverImage)
	_, err := s.servers.CreateImage(s.request("req-image"), pendingID, "pending", nil)
	s.Require().NoError(err)
	s.compute.SetHoldImages(false)
	before := s.imageCount()

	missingErr := s.servers.Shelve(s.request("req-missing"), "missing")
	otherErr := s.servers.Shelve(app.ActionRequest{ProjectID: "other"}, activeID)
	lockedErr := s.servers.Shelve(s.request("req-locked"), lockedID)
	pendingErr := s.servers.Shelve(s.request("req-pending"), pendingID)
	unshelveActiveErr := s.servers.Unshelve(s.request("req-unshelve"), activeID)
	offloadErr := s.compute.ShelveOffload(s.request("req-offload"), activeID)
	offloadMissingErr := s.compute.ShelveOffload(s.request("req-offload-missing"), "missing")

	s.ErrorIs(missingErr, app.ErrServerNotFound)
	s.ErrorIs(otherErr, app.ErrServerNotFound)
	s.EqualError(lockedErr, fmt.Sprintf("Instance %s is locked", lockedID))
	s.EqualError(pendingErr, fmt.Sprintf(
		"Cannot 'shelve' instance %s while it is in task_state image_snapshot_pending", pendingID))
	s.EqualError(unshelveActiveErr, fmt.Sprintf(
		"Cannot 'unshelve' instance %s while it is in vm_state active", activeID))
	s.EqualError(offloadErr, fmt.Sprintf(
		"Cannot 'shelveOffload' instance %s while it is in vm_state active", activeID))
	s.ErrorIs(offloadMissingErr, app.ErrServerNotFound)
	s.Equal(before, s.imageCount())
	for _, requestID := range []string{"req-locked", "req-unshelve", "req-offload"} {
		_, err := s.compute.GetAction(serverProject, activeID, requestID)
		s.ErrorIs(err, app.ErrActionNotFound)
	}

	pausedErr := s.servers.Shelve(s.request("req-shelve-paused"), pausedID)
	repeatErr := s.servers.Shelve(s.request("req-repeat"), pausedID)

	s.Require().NoError(pausedErr)
	s.EqualError(repeatErr, fmt.Sprintf(
		"Cannot 'shelve' instance %s while it is in vm_state shelved_offloaded", pausedID))
	s.Require().NoError(s.compute.Lock(s.request("req-lock-shelved"), pausedID))
	s.EqualError(s.servers.Unshelve(s.request("req-unshelve-locked"), pausedID),
		fmt.Sprintf("Instance %s is locked", pausedID))
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4308-L4310
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5040-L5044
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L2545-L2563
func (s *ServersSuite) TestShelvedServerRejectsOtherActionsAndDeletesImage() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	serverID := s.bootFromImage("web", serverImage)
	s.Require().NoError(s.servers.Shelve(s.request("req-shelve"), serverID))
	notShelved := fmt.Sprintf("Cannot '%%s' instance %s while it is in vm_state shelved_offloaded", serverID)

	resizeErr := s.servers.Resize(s.request("req-resize"), serverID, "2", nil)
	_, imageErr := s.servers.CreateImage(s.request("req-image"), serverID, "snap", nil)
	startErr := s.compute.SetPower(s.request("req-start"), serverID, true)
	_, consoleErr := s.compute.ConsoleOutput(serverProject, serverID, nil)

	s.EqualError(resizeErr, fmt.Sprintf(notShelved, "resize"))
	s.EqualError(imageErr, fmt.Sprintf(notShelved, "createImage"))
	s.EqualError(startErr, fmt.Sprintf("Instance %s is not ready", serverID))
	s.EqualError(consoleErr, fmt.Sprintf("Instance %s is not ready", serverID))
	s.Require().Len(s.shelvedImages(), 1)

	deleteErr := s.servers.Delete(s.request("req-delete"), serverID)

	s.Require().NoError(deleteErr)
	s.Empty(s.shelvedImages())
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/conductor/manager.py#L1033-L1069
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/conductor/manager.py#L1166-L1172
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/utils.py#L80-L99
func (s *ServersSuite) TestUnshelveFailuresAfterAcceptance() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	missingID := s.bootFromImage("missing", serverImage)
	s.Require().NoError(s.servers.Shelve(s.request("req-shelve-missing"), missingID))
	shelved, err := s.servers.Get(serverProject, missingID)
	s.Require().NoError(err)
	s.Require().NoError(s.images.Delete(serverProject, shelved.ShelvedImageID))
	group, err := s.serverGroups().Create(s.request("req-group"), "web", domain.PolicyAntiAffinity, nil)
	s.Require().NoError(err)
	first := s.groupMember(group.ID, "first")
	s.Require().NoError(s.servers.Shelve(s.request("req-shelve-first"), first.Server.ID))
	second := s.groupMember(group.ID, "second")
	s.Require().Equal(domain.StatusActive, second.Server.Status())

	missingErr := s.servers.Unshelve(s.request("req-unshelve-missing"), missingID)
	conflictErr := s.servers.Unshelve(s.request("req-unshelve-first"), first.Server.ID)

	s.Require().NoError(missingErr)
	s.Require().NoError(conflictErr)
	failed, err := s.servers.Get(serverProject, missingID)
	s.Require().NoError(err)
	s.Equal(domain.StatusError, failed.Status())
	s.Equal(&domain.Fault{
		Code:      404,
		Message:   fmt.Sprintf("Unshelve attempted but the image %s cannot be found.", shelved.ShelvedImageID),
		CreatedAt: s.start,
	}, failed.Fault)
	offloaded, err := s.servers.Get(serverProject, first.Server.ID)
	s.Require().NoError(err)
	s.Equal(domain.StatusShelvedOffloaded, offloaded.Status())
	s.Len(s.shelvedImages(), 1)
	action, err := s.compute.GetAction(serverProject, first.Server.ID, "req-unshelve-first")
	s.Require().NoError(err)
	s.Equal(domain.ActionUnshelve, action.Name)
}
