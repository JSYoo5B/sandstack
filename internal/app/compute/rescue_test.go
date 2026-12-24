package compute_test

import (
	"fmt"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/rescue.py#L42-L85
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4908-L4983
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L4880-L4975
func (s *ServersSuite) TestRescueAndUnrescueImageBackedServer() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	serverID := s.bootFromImage("web", serverImage)
	s.Require().NoError(s.compute.SetPower(s.request("req-stop"), serverID, false))

	password, rescueErr := s.servers.Rescue(s.request("req-rescue"), serverID, app.ServerRescue{})

	s.Require().NoError(rescueErr)
	s.Equal("password-2", password)
	rescued, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal(domain.StatusRescued, rescued.Status())
	s.Empty(rescued.TaskState)
	s.Equal(serverImage, rescued.ImageID)
	action, err := s.compute.GetAction(serverProject, serverID, "req-rescue")
	s.Require().NoError(err)
	s.Equal(domain.ActionRescue, action.Name)
	rescueStatus := domain.StatusRescued
	listed := s.servers.List(serverProject, app.ListFilter{Status: &rescueStatus})
	s.Require().Len(listed, 1)
	s.Equal(serverID, listed[0].ID)

	unrescueErr := s.compute.Unrescue(s.request("req-unrescue"), serverID)

	s.Require().NoError(unrescueErr)
	unrescued, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal(domain.StatusActive, unrescued.Status())
	action, err = s.compute.GetAction(serverProject, serverID, "req-unrescue")
	s.Require().NoError(err)
	s.Equal(domain.ActionUnrescue, action.Name)
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/rescue.py#L50-L53
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4918-L4939
func (s *ServersSuite) TestRescueUsesSuppliedPasswordAndRescueImage() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	serverID := s.bootFromImage("web", serverImage)
	s.Require().NoError(s.compute.SetFault(serverID, true))
	chosen := "chosen-password"

	password, err := s.servers.Rescue(s.request("req-rescue"), serverID, app.ServerRescue{
		AdminPass: &chosen, ImageID: serverImage,
	})

	s.Require().NoError(err)
	s.Equal(chosen, password)
	rescued, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal(domain.StatusRescued, rescued.Status())
	s.Nil(rescued.Fault)
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4908-L4983
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/exception.py#L518-L519
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/exception.py#L1596-L1597
func (s *ServersSuite) TestRescueRejectsRequestsBeforeChangingState() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	activeID := s.bootFromImage("active", serverImage)
	lockedID := s.bootFromImage("locked", serverImage)
	s.Require().NoError(s.compute.SetPower(s.request("req-lock-stop"), lockedID, false))
	s.Require().NoError(s.compute.Lock(s.request("req-lock"), lockedID))
	pausedID := s.bootFromImage("paused", serverImage)
	s.Require().NoError(s.compute.Pause(s.request("req-pause"), pausedID))
	rootID := s.bootableVolume()
	volumeServer, err := s.servers.Create(s.request("req-volume"), volumeBoot("db", app.BlockDevice{
		SourceType: app.BlockDeviceSourceVolume, UUID: rootID, BootIndex: bootIndex(0),
	}))
	s.Require().NoError(err)
	volumeBackedID := volumeServer.Server.ID
	volumeImageID, err := s.servers.CreateImage(s.request("req-volume-image"), volumeBackedID, "db-snap", nil)
	s.Require().NoError(err)
	missingImage := "00000000-0000-4000-8000-0000000000ff"

	_, missingErr := s.servers.Rescue(s.request("req-missing"), "missing", app.ServerRescue{})
	_, otherErr := s.servers.Rescue(app.ActionRequest{ProjectID: "other"}, activeID, app.ServerRescue{})
	_, lockedErr := s.servers.Rescue(s.request("req-locked"), lockedID, app.ServerRescue{ImageID: missingImage})
	_, pausedErr := s.servers.Rescue(s.request("req-paused"), pausedID, app.ServerRescue{ImageID: missingImage})
	_, imageErr := s.servers.Rescue(s.request("req-image"), activeID, app.ServerRescue{ImageID: missingImage})
	_, mappingErr := s.servers.Rescue(s.request("req-mapping"), activeID, app.ServerRescue{ImageID: volumeImageID})
	_, volumeErr := s.servers.Rescue(s.request("req-volume-rescue"), volumeBackedID, app.ServerRescue{})
	_, volumeImageErr := s.servers.Rescue(s.request("req-volume-missing"), volumeBackedID,
		app.ServerRescue{ImageID: missingImage})
	unrescueErr := s.compute.Unrescue(s.request("req-unrescue"), activeID)

	s.ErrorIs(missingErr, app.ErrServerNotFound)
	s.ErrorIs(otherErr, app.ErrServerNotFound)
	s.EqualError(lockedErr, fmt.Sprintf("Instance %s is locked", lockedID))
	s.EqualError(pausedErr, fmt.Sprintf("Cannot 'rescue' instance %s while it is in vm_state paused", pausedID))
	s.EqualError(imageErr, fmt.Sprintf("Requested rescue image '%s' is not supported", missingImage))
	s.ErrorIs(imageErr, app.ErrInvalidRescue)
	s.EqualError(mappingErr, fmt.Sprintf("Requested rescue image '%s' is not supported", volumeImageID))
	s.EqualError(volumeErr, fmt.Sprintf(
		"Instance %s cannot be rescued: Cannot rescue a volume-backed instance", volumeBackedID))
	s.ErrorIs(volumeErr, app.ErrInvalidRescue)
	s.EqualError(volumeImageErr, fmt.Sprintf("Requested rescue image '%s' is not supported", missingImage))
	s.EqualError(unrescueErr, fmt.Sprintf(
		"Cannot 'unrescue' instance %s while it is in vm_state active", activeID))
	for _, requestID := range []string{"req-image", "req-mapping", "req-unrescue"} {
		_, err := s.compute.GetAction(serverProject, activeID, requestID)
		s.ErrorIs(err, app.ErrActionNotFound)
	}
	active, err := s.servers.Get(serverProject, activeID)
	s.Require().NoError(err)
	s.Equal(domain.StatusActive, active.Status())
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4974-L4983
func (s *ServersSuite) TestRescuedServerRejectsRepeatAndLockedUnrescue() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	serverID := s.bootFromImage("web", serverImage)
	_, err := s.servers.Rescue(s.request("req-rescue"), serverID, app.ServerRescue{})
	s.Require().NoError(err)

	_, repeatErr := s.servers.Rescue(s.request("req-repeat"), serverID, app.ServerRescue{})
	s.Require().NoError(s.compute.Lock(s.request("req-lock"), serverID))
	lockedErr := s.compute.Unrescue(s.request("req-unrescue-locked"), serverID)

	s.EqualError(repeatErr, fmt.Sprintf("Cannot 'rescue' instance %s while it is in vm_state rescued", serverID))
	s.EqualError(lockedErr, fmt.Sprintf("Instance %s is locked", serverID))
	rescued, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal(domain.StatusRescued, rescued.Status())
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L2884-L2892
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3457-L3459
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3676-L3678
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3699-L3701
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4308-L4310
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4571-L4573
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5329-L5333
func (s *ServersSuite) TestRescuedServerRejectsOtherActions() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	serverID := s.bootFromImage("web", serverImage)
	attachments := app.NewAttachments(s.compute, s.volumes)
	_, err := attachments.Attach(s.request("req-attach"), serverID, serverVolume)
	s.Require().NoError(err)
	_, err = s.servers.Rescue(s.request("req-rescue"), serverID, app.ServerRescue{})
	s.Require().NoError(err)
	notRescuable := fmt.Sprintf("Cannot '%%s' instance %s while it is in vm_state rescued", serverID)

	startErr := s.compute.SetPower(s.request("req-start"), serverID, true)
	stopErr := s.compute.SetPower(s.request("req-stop"), serverID, false)
	rebootErr := s.compute.Reboot(s.request("req-reboot"), serverID, true)
	resizeErr := s.servers.Resize(s.request("req-resize"), serverID, "2", nil)
	_, imageErr := s.servers.CreateImage(s.request("req-image"), serverID, "snap", nil)
	shelveErr := s.servers.Shelve(s.request("req-shelve"), serverID)
	_, rebuildErr := s.servers.Rebuild(s.request("req-rebuild"), serverID, app.ServerRebuild{ImageID: serverImage})
	detachErr := attachments.Detach(s.request("req-detach"), serverID, serverVolume)
	_, consoleErr := s.compute.ConsoleOutput(serverProject, serverID, nil)

	s.ErrorIs(startErr, app.ErrServerPowerState)
	s.ErrorIs(stopErr, app.ErrServerPowerState)
	s.ErrorIs(rebootErr, app.ErrServerPowerState)
	s.EqualError(resizeErr, fmt.Sprintf(notRescuable, "resize"))
	s.EqualError(imageErr, fmt.Sprintf(notRescuable, "createImage"))
	s.EqualError(shelveErr, fmt.Sprintf(notRescuable, "shelve"))
	s.EqualError(rebuildErr, fmt.Sprintf(notRescuable, "rebuild"))
	s.ErrorIs(detachErr, app.ErrServerAttachmentState)
	s.NoError(consoleErr)
	rescued, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal(domain.StatusRescued, rescued.Status())
	s.Equal([]string{serverVolume}, rescued.AttachedVolumeIDs)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3950-L3972
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4469-L4475
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4705-L4711
func (s *ServersSuite) TestActionsResetTheBaseImageToTheServerImage() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	snapshot := s.customImage(0, map[string]string{"base_image_ref": serverImage})

	for name, test := range map[string]struct {
		imageID string
		act     func(serverID string) error
	}{
		"rebuild": {serverImage, func(serverID string) error {
			_, err := s.servers.Rebuild(s.request("req-act"), serverID, app.ServerRebuild{ImageID: snapshot})
			return err
		}},
		"resize": {snapshot, func(serverID string) error {
			return s.servers.Resize(s.request("req-act"), serverID, app.FixtureSmallFlavorID, nil)
		}},
		"migrate": {snapshot, func(serverID string) error {
			return s.servers.ColdMigrate(s.request("req-act"), serverID, "")
		}},
		"shelve": {snapshot, func(serverID string) error {
			return s.servers.Shelve(s.request("req-act"), serverID)
		}},
	} {
		s.Run(name, func() {
			serverID := s.bootFromImage(name, test.imageID)
			booted, err := s.servers.Get(serverProject, serverID)
			s.Require().NoError(err)
			s.Require().Equal(serverImage, booted.ImageMeta.Properties["base_image_ref"])

			s.Require().NoError(test.act(serverID))

			server, err := s.servers.Get(serverProject, serverID)
			s.Require().NoError(err)
			s.Equal(snapshot, server.ImageMeta.Properties["base_image_ref"])
			if server.ShelvedImageID != "" {
				shelved, err := s.images.Get(serverProject, server.ShelvedImageID)
				s.Require().NoError(err)
				s.Equal(snapshot, shelved.Properties["base_image_ref"])
			}
		})
	}
}
