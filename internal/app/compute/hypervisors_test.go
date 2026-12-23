package compute_test

import (
	app "github.com/JSYoo5B/sandstack/internal/app/compute"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/fake.py#L136-L155
func (s *ServersSuite) TestHypervisorReportsFakeDriverCapacityWithoutPlacedServers() {
	hypervisor, err := s.compute.GetHypervisor("1")

	s.Require().NoError(err)
	s.Equal(app.Hypervisor{
		ID: 1, UUID: app.HypervisorUUID, Hostname: "sandstack", Host: "sandstack",
		ServiceID: 1, ServiceUUID: app.HypervisorServiceUUID,
		Type: "fake", Version: 1000, HostIP: "127.0.0.1",
		VCPUs: 1000, MemoryMiB: 800000, LocalGiB: 600000, MemoryMiBUsed: 512,
		Servers: []app.HypervisorServer{},
	}, hypervisor)
	s.Equal(799488, hypervisor.FreeRAMMiB())
	s.Equal(600000, hypervisor.FreeDiskGiB())
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/resource_tracker.py#L1472-L1494
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/stats.py#L70-L78
func (s *ServersSuite) TestHypervisorCountsPlacedServersInCreationOrder() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	_, err := s.compute.CreateFlavor(app.FlavorCreate{
		ID: "swap", Name: "swap", RAMMiB: 1024, VCPUs: 2, DiskGiB: 3, EphemeralGiB: 4, SwapMiB: 1536, Public: true,
	})
	s.Require().NoError(err)
	first := s.bootFromImage("web", serverImage)
	created, err := s.servers.Create(s.request("req-swap"), app.ServerCreate{
		Name: "swap", ImageID: serverImage, FlavorID: "swap",
	})
	s.Require().NoError(err)
	s.compute.SetHoldImages(true)
	_, err = s.servers.CreateImage(s.request("req-image"), first, "pending", nil)
	s.Require().NoError(err)

	hypervisor, err := s.compute.GetHypervisor(app.HypervisorUUID)

	s.Require().NoError(err)
	s.Equal(3, hypervisor.VCPUsUsed)
	s.Equal(512+512+1024, hypervisor.MemoryMiBUsed)
	s.Equal(1+3+4+1, hypervisor.LocalGiBUsed)
	s.Equal(2, hypervisor.RunningVMs)
	s.Equal(1, hypervisor.CurrentWorkload)
	s.Equal([]app.HypervisorServer{
		{ID: first, Name: "instance-00000002"}, {ID: created.Server.ID, Name: "instance-00000003"},
	},
		hypervisor.Servers)
}

func (s *ServersSuite) TestHypervisorLookupAcceptsIntegerAndUUID() {
	_, upper := s.compute.GetHypervisor("5F2E9A77-3C1D-4B8E-A0F4-6D7C8E9B1A2F")
	_, padded := s.compute.GetHypervisor(" 01 ")
	_, other := s.compute.GetHypervisor("2")

	s.NoError(upper)
	s.NoError(padded)
	s.ErrorIs(other, app.ErrHypervisorNotFound)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6708-L6764
func (s *ServersSuite) TestListHypervisorsPagesAfterTheMarker() {
	one := 1
	zero := 0
	marker := "1"
	missing := "missing"

	page, pageErr := s.compute.ListHypervisors(app.HypervisorQuery{Limit: &one})
	empty, emptyErr := s.compute.ListHypervisors(app.HypervisorQuery{Limit: &zero})
	after, afterErr := s.compute.ListHypervisors(app.HypervisorQuery{Marker: &marker})
	_, missingErr := s.compute.ListHypervisors(app.HypervisorQuery{Marker: &missing})

	s.Require().NoError(pageErr)
	s.Require().NoError(emptyErr)
	s.Require().NoError(afterErr)
	s.Len(page, 1)
	s.Empty(empty)
	s.Empty(after)
	s.ErrorIs(missingErr, app.ErrHypervisorMarkerNotFound)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L779-L791
func (s *ServersSuite) TestListHypervisorsMatchesHostnameLikePatterns() {
	for _, pattern := range []string{"sand", "STACK", "s_nd", "s%k", "dst"} {
		nodes, err := s.compute.ListHypervisors(app.HypervisorQuery{Pattern: &pattern})

		s.Require().NoError(err, pattern)
		s.Len(nodes, 1, pattern)
	}
	for _, pattern := range []string{"nova", `s\_nd`, "sandstack1"} {
		_, err := s.compute.ListHypervisors(app.HypervisorQuery{Pattern: &pattern})

		s.ErrorIs(err, app.ErrHypervisorNotFound, pattern)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/driver.py#L1710-L1718
func (s *ServersSuite) TestHypervisorUptimeIsNotImplementedByTheFakeDriver() {
	_, unsupported := s.compute.HypervisorUptime(app.HypervisorUUID)
	_, missing := s.compute.HypervisorUptime("2")

	s.ErrorIs(unsupported, app.ErrHypervisorUptimeUnsupported)
	s.ErrorIs(missing, app.ErrHypervisorNotFound)
}
