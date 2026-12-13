package compute_test

import (
	app "github.com/JSYoo5B/sandstack/internal/app/compute"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L303-L318
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3264-L3270
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3456-L3474
func (s *ServersSuite) TestAllProjectsListingSpansProjectsWithFilters() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	imageID, _ := s.prepareOtherProject()
	own := s.bootFromImage("own", serverImage)
	foreign, err := s.servers.Create(s.otherRequest("req-foreign"), app.ServerCreate{
		Name: "foreign", ImageID: imageID, FlavorID: app.FixtureFlavorID,
	})
	s.Require().NoError(err)
	foreignAddress := s.network.DevicePorts(otherProject, foreign.Server.ID)[0].FixedIP.String()
	allProjects := app.PageOptions{Filter: app.ListFilter{AllProjects: true}, Limit: -1}

	everything, err := s.servers.ListPage(serverProject, app.ServerListOptions{PageOptions: allProjects})
	s.Require().NoError(err)
	firstPage, err := s.servers.ListBasicPage(serverProject, app.ServerListOptions{
		PageOptions: app.PageOptions{Filter: app.ListFilter{AllProjects: true}, Limit: 1},
	})
	s.Require().NoError(err)
	byAddress, err := s.servers.ListPage(serverProject, app.ServerListOptions{
		PageOptions: allProjects, IP: &foreignAddress,
	})
	s.Require().NoError(err)
	ownProject, err := s.servers.ListPage(serverProject, app.ServerListOptions{
		PageOptions: app.PageOptions{Limit: -1}, IP: &foreignAddress,
	})
	s.Require().NoError(err)

	s.ElementsMatch([]string{foreign.Server.ID, own, "fixture"}, pageServerIDs(everything))
	s.Require().Len(firstPage.Servers, 1)
	s.Equal(firstPage.Servers[0].ID, firstPage.NextMarker)
	s.Equal([]string{foreign.Server.ID}, pageServerIDs(byAddress))
	s.Equal(otherProject, byAddress.Servers[0].ProjectID)
	s.Require().Len(byAddress.Servers[0].Networks, 1)
	s.Empty(ownProject.Servers)
}
