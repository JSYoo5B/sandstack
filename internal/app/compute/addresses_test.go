package compute_test

import (
	"net/netip"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	appnetwork "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	networkdomain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/ips.py#L41-L63
// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/common.py#L292-L327
func (s *ServersSuite) TestStandaloneAddressesRemainVisibleWhileBuilding() {
	s.compute.SetHoldBuilds(true)
	serverID := s.bootOnDefaultNetwork("building")
	building, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Require().Equal(domain.StatusBuild, building.Status())
	s.Require().Empty(building.Networks)

	addresses, err := s.servers.Addresses(serverProject, serverID)

	s.Require().NoError(err)
	s.Require().Len(addresses, 1)
	s.Equal("fixture-network", addresses[0].Label)
	s.Require().Len(addresses[0].Addresses, 1)
	s.Equal(netip.MustParseAddr("10.20.0.2"), addresses[0].Addresses[0].Address)
	empty, err := s.servers.Addresses(serverProject, "fixture")
	s.NoError(err)
	s.Empty(empty)
}

func (s *ServersSuite) TestStandaloneAddressesUseLivePortsAndPreserveDetailFaults() {
	serverID := s.bootOnDefaultNetwork("live")
	s.Require().NoError(s.compute.SetStaleDetail(serverID, true))
	second, err := s.servers.AttachInterface(s.request("req-second"), serverID,
		app.InterfaceAttach{NetworkID: serverNetwork})
	s.Require().NoError(err)
	s.Require().NoError(s.compute.SetUnavailableDetail(serverID, true))
	_, foreignErr := s.servers.Addresses("foreign", serverID)
	_, missingErr := s.servers.Addresses(serverProject, "missing")

	addresses, err := s.servers.Addresses(serverProject, serverID)
	s.Require().NoError(err)
	s.Require().Len(addresses, 1)
	s.Require().Len(addresses[0].Addresses, 2)
	s.ErrorIs(foreignErr, app.ErrServerNotFound)
	s.ErrorIs(missingErr, app.ErrServerNotFound)
	s.Equal(second.FixedIPs[0].Address, addresses[0].Addresses[1].Address)
	addresses[0].Label = "caller mutation"
	addresses[0].Addresses[0].Address = netip.MustParseAddr("192.0.2.99")
	again, err := s.servers.Addresses(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal("fixture-network", again[0].Label)
	s.Equal(netip.MustParseAddr("10.20.0.2"), again[0].Addresses[0].Address)

	_, failure := s.servers.Get(serverProject, serverID)
	s.ErrorIs(failure, app.ErrDetailUnavailable)
	frozen, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Len(frozen.Ports, 1)
	s.Len(frozen.Networks[0].Addresses, 1)
	s.Require().NoError(s.servers.DetachInterface(s.request("req-detach"), serverID, second.PortID))
	current, err := s.servers.Addresses(serverProject, serverID)
	s.Require().NoError(err)
	s.Len(current[0].Addresses, 1)
}

// https://github.com/openstack/nova/blob/1163791aba29c321054c0e08f053d2e0fb6d763b/nova/api/openstack/compute/views/ips.py#L38-L53
func (s *ServersSuite) TestStandaloneAddressesGroupFixedBeforeFloatingAndObserveDisassociation() {
	const externalID = "40000000-0000-4000-8000-000000000001"
	s.network = appnetwork.NewWithExternalNetwork(networkdomain.Network{
		ID: serverNetwork, Name: "fixture-network", ProjectID: serverProject,
	}, networkdomain.Network{ID: externalID, Name: "external"}, networkdomain.Subnet{
		ID: "40000000-0000-4000-8000-000000000002", NetworkID: externalID,
		CIDR: netip.MustParsePrefix("203.0.113.0/24"), Gateway: netip.MustParseAddr("203.0.113.1"),
		AllocationPools: []networkdomain.AllocationPool{{
			Start: netip.MustParseAddr("203.0.113.2"), End: netip.MustParseAddr("203.0.113.254"),
		}},
	}, sequence("00000000-0000-4000-8000-"))
	s.servers = app.NewServers(s.compute, s.images, s.network, s.volumes, s.keys,
		sequence("30000000-0000-4000-8000-"), func() string { return "password" })
	serverID := s.bootOnDefaultNetwork("floating")
	live, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	network, err := s.network.Get(serverProject, serverNetwork)
	s.Require().NoError(err)
	router, err := s.network.CreateRouterWithGateway(serverProject, "edge", "", true,
		appnetwork.RouterGatewayUpdate{NetworkID: externalID})
	s.Require().NoError(err)
	_, err = s.network.AddRouterInterface(serverProject, router.ID, network.SubnetIDs[0])
	s.Require().NoError(err)
	floating, err := s.network.CreateFloatingIP(serverProject, appnetwork.FloatingIPCreate{
		NetworkID: externalID, PortID: live.Ports[0].ID,
	})
	s.Require().NoError(err)
	second, err := s.servers.AttachInterface(s.request("req-second"), serverID,
		app.InterfaceAttach{NetworkID: serverNetwork})
	s.Require().NoError(err)

	addresses, err := s.servers.Addresses(serverProject, serverID)
	s.Require().NoError(err)
	s.Require().Len(addresses, 1)
	s.Require().Len(addresses[0].Addresses, 3)
	s.Equal(netip.MustParseAddr("10.20.0.2"), addresses[0].Addresses[0].Address)
	s.Equal(second.FixedIPs[0].Address, addresses[0].Addresses[1].Address)
	s.Equal(floating.FloatingAddress, addresses[0].Addresses[2].Address)
	s.True(addresses[0].Addresses[2].Floating)

	empty := ""
	_, err = s.network.UpdateFloatingIP(serverProject, floating.ID,
		appnetwork.FloatingIPUpdate{PortID: &empty})
	s.Require().NoError(err)
	current, err := s.servers.Addresses(serverProject, serverID)
	s.Require().NoError(err)
	s.Len(current[0].Addresses, 2)
}
