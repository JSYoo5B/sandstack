package compute_test

import (
	"regexp"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	imagedomain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func (s *ServersSuite) TestServerImageFilterUsesLiteralCurrentReferencesAcrossRebuild() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	first := s.bootFromImage("alpha", serverImage)
	secondImage := s.imageWith(imagedomain.Image{}, true)
	second := s.bootFromImage("beta", secondImage)
	active := domain.StatusActive
	originalImage := serverImage
	filter := app.ListFilter{Image: &originalImage, Status: &active}
	s.Equal([]string{first}, serverIDs(s.servers.List(serverProject, filter)))
	s.Empty(s.servers.List(otherProject, filter))
	for _, literal := range []string{
		"unknown", "/images/" + serverImage, "https://images.example.test/v2/images/" + serverImage,
		"eq:" + serverImage, "^" + serverImage + "$", " " + serverImage,
	} {
		only := app.ListFilter{Image: &literal}
		s.Empty(s.servers.List(serverProject, only), literal)
	}
	filter.Name = regexp.MustCompile("^beta$")
	s.Empty(s.servers.List(serverProject, filter))
	filter.Name = regexp.MustCompile("^alpha$")
	baseline, err := s.servers.Get(serverProject, first)
	s.Require().NoError(err)
	s.Require().NoError(s.compute.SetStaleDetail(first, true))
	s.Require().NoError(s.compute.SetUnavailableDetail(first, true))
	_, err = s.servers.Rebuild(s.request("req-rejected"), first, app.ServerRebuild{ImageID: "missing"})
	s.ErrorIs(err, app.ErrImageNotFound)
	s.Equal([]app.ServerDetail{baseline}, s.servers.List(serverProject, filter))
	rebuilt, err := s.servers.Rebuild(s.request("req-rebuilt"), first, app.ServerRebuild{ImageID: secondImage})
	s.Require().NoError(err)
	s.Equal(secondImage, rebuilt.Server.ImageID)
	s.Empty(s.servers.List(serverProject, filter))
	filter.Image = &secondImage
	live := s.servers.List(serverProject, filter)
	s.Require().Len(live, 1)
	s.Equal(first, live[0].ID)
	s.Equal(secondImage, live[0].ImageID)
	filter.Name = nil
	s.ElementsMatch([]string{first, second}, serverIDs(s.servers.List(serverProject, filter)))
	basic, err := s.compute.ListBasicPage(serverProject, app.PageOptions{Filter: filter, Limit: 1})
	s.Require().NoError(err)
	s.Require().Len(basic.Servers, 1)
	s.NotEmpty(basic.NextMarker)
	_, err = s.servers.Get(serverProject, first)
	s.ErrorIs(err, app.ErrDetailUnavailable)
	frozen, err := s.servers.Get(serverProject, first)
	s.Require().NoError(err)
	s.Equal(baseline, frozen)
	s.Require().NoError(s.compute.SetStaleDetail(first, false))
	current, err := s.servers.Get(serverProject, first)
	s.Require().NoError(err)
	s.Equal(secondImage, current.ImageID)
}

func (s *ServersSuite) TestEmptyServerImageFilterSelectsVolumeBackedReferences() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	diskBoot := s.bootFromImage("candidate", serverImage)
	rootID := s.bootableVolume()
	volumeBooted, err := s.servers.Create(s.request("req-volume"), volumeBoot("candidate", app.BlockDevice{
		SourceType: app.BlockDeviceSourceVolume, UUID: rootID, BootIndex: bootIndex(0),
	}))
	s.Require().NoError(err)
	s.Require().Empty(volumeBooted.Server.ImageID)
	filter := app.ListFilter{Name: regexp.MustCompile("^candidate$")}
	s.ElementsMatch([]string{diskBoot, volumeBooted.Server.ID}, serverIDs(s.servers.List(serverProject, filter)))
	empty := ""
	filter.Image = &empty
	s.Equal([]string{volumeBooted.Server.ID}, serverIDs(s.servers.List(serverProject, filter)))
	originalImage := serverImage
	filter.Image = &originalImage
	s.Equal([]string{diskBoot}, serverIDs(s.servers.List(serverProject, filter)))
}
