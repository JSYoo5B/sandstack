package compute_test

import (
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5065-L5087
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L4864-L4901
func (s *ServersSuite) TestRescueVolumeBackedServerWithoutRescueImage() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	rescueProperties := map[string]string{"hw_rescue_bus": "virtio", "hw_rescue_device": "disk"}
	rootImage := s.customImage(0, rescueProperties)
	basedImage := s.customImage(0, map[string]string{
		"hw_rescue_bus": "virtio", "hw_rescue_device": "disk", "base_image_ref": serverImage,
	})

	for _, test := range []struct {
		image   string
		status  domain.Status
		message string
		fault   string
	}{
		{rootImage, domain.StatusActive, "Error", "Image  could not be found."},
		{basedImage, domain.StatusRescued, "", ""},
	} {
		created, err := s.servers.Create(s.request("req-create"), volumeBoot("web", app.BlockDevice{
			SourceType: app.BlockDeviceSourceImage, UUID: test.image, BootIndex: bootIndex(0), VolumeSize: 2,
		}))
		s.Require().NoError(err)

		_, err = s.servers.Rescue(s.request("req-rescue"), created.Server.ID,
			app.ServerRescue{AllowVolumeBacked: true})

		s.Require().NoError(err)
		server, err := s.servers.Get(serverProject, created.Server.ID)
		s.Require().NoError(err)
		s.Equal(test.status, server.Status())
		action, err := s.compute.GetAction(serverProject, created.Server.ID, "req-rescue")
		s.Require().NoError(err)
		s.Equal(domain.ActionRescue, action.Name)
		s.Equal(test.message, action.Message)
		if test.fault == "" {
			s.Nil(server.LatestFault())
			continue
		}
		s.Require().NotNil(server.LatestFault())
		s.Equal(http.StatusNotFound, server.LatestFault().Code)
		s.Equal(test.fault, server.LatestFault().Message)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4039-L4048
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/volume/cinder.py#L383-L388
func (s *ServersSuite) TestRescueRequiresVolumesInUse() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	rootID := s.bootableVolume()
	created, err := s.servers.Create(s.request("req-create"), volumeBoot("web", app.BlockDevice{
		SourceType: app.BlockDeviceSourceVolume, UUID: rootID, BootIndex: bootIndex(0),
	}))
	s.Require().NoError(err)
	s.Require().NoError(s.volumes.ResetVolumeStatus(serverProject, rootID,
		appvolume.VolumeStatusReset{Status: "maintenance"}))

	_, err = s.servers.Rescue(s.request("req-rescue"), created.Server.ID, app.ServerRescue{AllowVolumeBacked: true})

	var volumeErr *app.RescueVolumeError
	s.Require().ErrorAs(err, &volumeErr)
	s.Equal("Invalid volume: volume '"+rootID+"' status must be 'in-use'. Currently in 'maintenance' status",
		volumeErr.Message)
}
