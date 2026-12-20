package compute_test

import (
	"net/netip"
	"regexp"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	appnetwork "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L3174-L3206
func (s *ServersSuite) TestServerIPSelectionUsesLiveAllocatedPortsBeforePaging() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	first := s.bootFromImage("first", serverImage)
	second := s.bootFromImage("second", serverImage)
	baseline, err := s.servers.Get(serverProject, first)
	s.Require().NoError(err)
	ports := s.network.DevicePorts(serverProject, first)
	s.Require().Len(ports, 1)
	address := ports[0].FixedIP.String()
	active := domain.StatusActive
	image := serverImage
	filter := app.ListFilter{Status: &active, Image: &image, Name: regexp.MustCompile("^first$")}
	options := app.ServerListOptions{PageOptions: app.PageOptions{Filter: filter, Limit: 1}, IP: &address}
	page, err := s.servers.ListPage(serverProject, options)
	s.Require().NoError(err)
	s.Equal([]string{first}, pageServerIDs(page))
	basic, err := s.servers.ListBasicPage(serverProject, options)
	s.Require().NoError(err)
	s.Equal([]app.ServerSummary{{ID: first, Name: "first"}}, basic.Servers)
	foreign, err := s.servers.ListPage(otherProject, options)
	s.Require().NoError(err)
	s.Empty(foreign.Servers)
	s.Require().NoError(s.compute.SetStaleDetail(first, true))
	s.Require().NoError(s.compute.SetUnavailableDetail(first, true))
	name := "renamed"
	_, err = s.servers.UpdateName(serverProject, first, &name)
	s.Require().NoError(err)
	options.Filter.Name = regexp.MustCompile("^renamed$")
	changed := netip.MustParseAddr("10.20.0.99")
	_, err = s.network.UpdatePort(serverProject, ports[0].ID, appnetwork.PortUpdate{
		FixedIPs: &[]appnetwork.FixedIPRequest{{Address: changed}},
	})
	s.Require().NoError(err)
	page, err = s.servers.ListPage(serverProject, options)
	s.Require().NoError(err)
	s.Empty(page.Servers)
	newAddress := changed.String()
	options.IP = &newAddress
	page, err = s.servers.ListPage(serverProject, options)
	s.Require().NoError(err)
	s.Require().Len(page.Servers, 1)
	s.Equal(first, page.Servers[0].ID)
	s.Equal(name, page.Servers[0].Name)
	s.Require().Len(page.Servers[0].Networks, 1)
	s.Equal(changed, page.Servers[0].Networks[0].Addresses[0].Address)
	options.Filter.Name = nil
	for _, pattern := range []string{"10.20.0.%", "10.20.0._", "\x1c10.20.0.\x1f", " "} {
		options.IP = &pattern
		options.Limit = -1
		page, err = s.servers.ListPage(serverProject, options)
		s.Require().NoError(err)
		// '_' can match the first digit of .99 because the native pattern
		// includes a trailing '%' after the user operand.
		s.ElementsMatch([]string{first, second}, pageServerIDs(page))
	}
	none := "192.0.2."
	options.IP = &none
	options.Marker = "missing"
	page, err = s.servers.ListPage(serverProject, options)
	s.Require().NoError(err)
	s.Empty(page.Servers)
	basic, err = s.servers.ListBasicPage(serverProject, options)
	s.Require().NoError(err)
	s.Empty(basic.Servers)
	router, err := s.network.CreateRouter(serverProject, "router", "", true)
	s.Require().NoError(err)
	subnet := s.network.ListSubnets(serverProject, appnetwork.SubnetListFilter{NetworkIDs: []string{serverNetwork}})
	s.Require().Len(subnet, 1)
	_, err = s.network.AddRouterInterface(serverProject, router.ID, subnet[0].ID)
	s.Require().NoError(err)
	gateway := subnet[0].Gateway.String()
	options.IP = &gateway
	_, err = s.servers.ListPage(serverProject, options)
	s.ErrorIs(err, app.ErrServerMarkerNotFound)
	unboundAddress := netip.MustParseAddr("10.20.0.77")
	_, err = s.network.CreatePortWithFixedIP(serverProject, serverNetwork, "unbound", false, nil, unboundAddress)
	s.Require().NoError(err)
	unboundQuery := unboundAddress.String()
	options.IP = &unboundQuery
	_, err = s.servers.ListPage(serverProject, options)
	s.ErrorIs(err, app.ErrServerMarkerNotFound)
	_, err = s.servers.ListBasicPage(serverProject, options)
	s.ErrorIs(err, app.ErrServerMarkerNotFound)
	_, err = s.servers.Get(serverProject, first)
	s.ErrorIs(err, app.ErrDetailUnavailable)
	frozen, err := s.servers.Get(serverProject, first)
	s.Require().NoError(err)
	s.Equal(baseline.Server, frozen.Server)
	s.Require().Len(frozen.Networks, 1)
	s.Equal(changed, frozen.Networks[0].Addresses[0].Address)
}
