package compute_test

import (
	"regexp"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3131-L3133
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/objects/flavor.py#L318-L325
func (s *ServersSuite) TestServerFlavorFilterTracksResizeWithoutConsumingDetailFault() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	first := s.bootWithFlavor("candidate", serverImage, app.FixtureFlavorID)
	second := s.bootWithFlavor("other", serverImage, app.FixtureSmallFlavorID)
	otherImage, _ := s.prepareOtherProject()
	foreign, err := s.servers.Create(s.otherRequest("req-foreign"), app.ServerCreate{
		Name: "candidate", ImageID: otherImage, FlavorID: app.FixtureFlavorID,
	})
	s.Require().NoError(err)
	flavor := app.FixtureFlavorID
	image := serverImage
	active := domain.StatusActive
	filter := app.ListFilter{Flavor: &flavor, Image: &image, Status: &active}

	s.Equal([]string{first}, serverIDs(s.servers.List(serverProject, filter)))
	filter.Name = regexp.MustCompile("^other$")
	s.Empty(s.servers.List(serverProject, filter))
	filter.Name = regexp.MustCompile("^candidate$")
	s.Empty(s.servers.List(otherProject, filter))
	filter.Image = nil
	s.Equal([]string{foreign.Server.ID}, serverIDs(s.servers.List(otherProject, filter)))
	filter.Image = &image
	baseline, err := s.servers.Get(serverProject, first)
	s.Require().NoError(err)
	s.Require().NoError(s.compute.SetStaleDetail(first, true))
	s.Require().NoError(s.compute.SetUnavailableDetail(first, true))

	s.Require().NoError(s.servers.Resize(s.request("req-resize"), first, app.FixtureSmallFlavorID, nil))

	s.Empty(s.servers.List(serverProject, filter))
	flavor = app.FixtureSmallFlavorID
	s.Empty(s.servers.List(serverProject, filter))
	filter.Status = nil
	live := s.servers.List(serverProject, filter)
	s.Require().Len(live, 1)
	s.Equal(first, live[0].ID)
	s.Equal(domain.StatusResized, live[0].Status())
	s.Equal(app.FixtureSmallFlavorID, live[0].FlavorID)
	s.Require().NoError(s.compute.ConfirmResize(s.request("req-confirm"), first))
	filter.Status = &active
	s.Equal([]string{first}, serverIDs(s.servers.List(serverProject, filter)))
	filter.Name = nil
	s.ElementsMatch([]string{first, second}, serverIDs(s.servers.List(serverProject, filter)))
	basic, err := s.compute.ListBasicPage(serverProject, app.PageOptions{Filter: filter, Limit: 1})
	s.Require().NoError(err)
	s.Require().Len(basic.Servers, 1)
	s.NotEmpty(basic.NextMarker)

	roomy, err := s.compute.CreateFlavor(app.FlavorCreate{
		ID: "roomy", Name: "roomy", RAMMiB: 512, DiskGiB: 20, VCPUs: 1, Public: true,
	})
	s.Require().NoError(err)
	s.Require().NoError(s.servers.Resize(s.request("req-resize-again"), first, roomy.ID, nil))
	flavor = roomy.ID
	filter.Status = nil
	s.Equal([]string{first}, serverIDs(s.servers.List(serverProject, filter)))
	s.Require().NoError(s.compute.RevertResize(s.request("req-revert"), first))
	s.Empty(s.servers.List(serverProject, filter))
	flavor = app.FixtureSmallFlavorID
	s.ElementsMatch([]string{first, second}, serverIDs(s.servers.List(serverProject, filter)))
	_, err = s.servers.Get(serverProject, first)
	s.ErrorIs(err, app.ErrDetailUnavailable)
	frozen, err := s.servers.Get(serverProject, first)
	s.Require().NoError(err)
	s.Equal(baseline, frozen)
	s.Require().NoError(s.compute.SetStaleDetail(first, false))
	current, err := s.servers.Get(serverProject, first)
	s.Require().NoError(err)
	s.Equal(app.FixtureSmallFlavorID, current.FlavorID)
}

// Flavor resolution precedes marker lookup; missing flavors become empty lists.
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/servers.py#L345-L357
func (s *ServersSuite) TestServerFlavorFilterResolvesExactIDBeforeMarker() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	serverID := s.bootWithFlavor("candidate", serverImage, app.FixtureFlavorID)
	for _, literal := range []string{
		"999", "01", "/flavors/1", "https://compute.example.test/flavors/1", "^1$", "1|2", " 1 ",
	} {
		filter := app.ListFilter{Flavor: &literal}
		s.Empty(s.servers.List(serverProject, filter), literal)
		page, err := s.servers.ListPage(serverProject, app.ServerListOptions{PageOptions: app.PageOptions{
			Filter: filter, Marker: "missing", Limit: 1,
		}})
		s.Require().NoError(err, literal)
		s.Empty(page.Servers, literal)
		s.Empty(page.NextMarker, literal)
		basic, err := s.compute.ListBasicPage(serverProject, app.PageOptions{
			Filter: filter, Marker: "missing", Limit: 0,
		})
		s.Require().NoError(err, literal)
		s.Empty(basic.Servers, literal)
	}
	known := app.FixtureFlavorID
	page, err := s.servers.ListPage(serverProject, app.ServerListOptions{PageOptions: app.PageOptions{
		Filter: app.ListFilter{Flavor: &known}, Marker: "missing", Limit: 0,
	}})
	s.ErrorIs(err, app.ErrServerMarkerNotFound)
	s.Empty(page.Servers)
	_, err = s.compute.ListBasicPage(serverProject, app.PageOptions{
		Filter: app.ListFilter{Flavor: &known}, Marker: "missing", Limit: 0,
	})
	s.ErrorIs(err, app.ErrServerMarkerNotFound)
	s.Contains(serverIDs(s.servers.List(serverProject, app.ListFilter{})), serverID)
}
