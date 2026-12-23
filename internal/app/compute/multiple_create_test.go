package compute_test

import (
	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

func (s *ServersSuite) batch(minCount, maxCount int) app.ServerCreate {
	return app.ServerCreate{
		Name: "web", ImageID: serverImage, FlavorID: app.FixtureFlavorID, MinCount: minCount, MaxCount: maxCount,
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L2674-L2711
func (s *ServersSuite) TestCreateLowersCountToPortQuota() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	limit := 2
	s.Require().NoError(s.network.SetPortQuota(serverProject, &limit))

	_, err := s.servers.Create(s.request("req-over"), s.batch(3, 3))
	s.Require().ErrorIs(err, app.ErrPortLimitExceeded)
	s.Require().EqualError(err, "Maximum number of ports exceeded")

	_, err = s.servers.Create(s.request("req-create"), s.batch(1, 3))
	s.Require().NoError(err)
	s.Len(s.servers.List(serverProject, app.ListFilter{}), 3)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2120-L2160
func (s *ServersSuite) TestCreateIndexesBatchAndSharesReservation() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")

	created, err := s.servers.Create(s.request("req-create"), s.batch(2, 2))

	s.Require().NoError(err)
	listed := s.servers.List(serverProject, app.ListFilter{})
	s.Require().Len(listed, 3)
	for _, server := range listed[:2] {
		s.Equal(created.Server.ReservationID, server.ReservationID)
		s.Require().Len(server.Ports, 1)
	}
	s.ElementsMatch([]string{"web-1", "web-2"}, []string{listed[0].Hostname, listed[1].Hostname})
	s.ElementsMatch([]int{0, 1}, []int{listed[0].LaunchIndex, listed[1].LaunchIndex})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/manager.py
func (s *ServersSuite) TestCreateFailsWholeBatchThatAntiAffinityCannotPlace() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	group, err := app.NewServerGroups(s.compute, sequence("40000000-0000-4000-8000-")).Create(
		s.request("req-group"), "apart", domain.PolicyAntiAffinity, nil)
	s.Require().NoError(err)
	spec := s.batch(2, 2)
	spec.GroupID = group.ID

	_, err = s.servers.Create(s.request("req-create"), spec)

	s.Require().NoError(err)
	listed := s.servers.List(serverProject, app.ListFilter{})
	s.Require().Len(listed, 3)
	for _, server := range listed[:2] {
		s.Equal(domain.StatusError, server.Status())
		s.Empty(server.Ports)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1575-L1600
func (s *ServersSuite) TestCreateRejectsBatchOverServerGroupMemberQuota() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	_, err := s.compute.UpdateQuotaSet(serverProject, "",
		[]app.QuotaValue{{Resource: app.QuotaServerGroupMembers, Limit: 1}}, false)
	s.Require().NoError(err)
	group, err := app.NewServerGroups(s.compute, sequence("40000000-0000-4000-8000-")).Create(
		s.request("req-group"), "together", domain.PolicySoftAffinity, nil)
	s.Require().NoError(err)
	spec := s.batch(2, 2)
	spec.GroupID = group.ID

	_, err = s.servers.Create(s.request("req-create"), spec)

	s.Require().ErrorIs(err, app.ErrServerGroupMemberQuota)
	s.Len(s.servers.List(serverProject, app.ListFilter{}), 1)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1056-L1061
func (s *ServersSuite) TestCreateGivesEachBatchServerItsOwnImageVolume() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	spec := volumeBoot("web", app.BlockDevice{
		SourceType: app.BlockDeviceSourceImage, UUID: serverImage, BootIndex: bootIndex(0), VolumeSize: 1,
	})
	spec.MinCount, spec.MaxCount = 2, 2

	_, err := s.servers.Create(s.request("req-create"), spec)

	s.Require().NoError(err)
	listed := s.servers.List(serverProject, app.ListFilter{})
	s.Require().Len(listed, 3)
	first, second := listed[0].BootVolume, listed[1].BootVolume
	s.Require().NotNil(first)
	s.Require().NotNil(second)
	s.NotEmpty(first.VolumeID)
	s.NotEmpty(second.VolumeID)
	s.NotEqual(first.VolumeID, second.VolumeID)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2120-L2160
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L1043-L1108
func (s *ServersSuite) TestCreateLeavesLoneServerUnindexedWhenQuotaFitsOne() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	_, err := s.compute.UpdateQuotaSet(serverProject, "",
		[]app.QuotaValue{{Resource: app.QuotaInstances, Limit: 2}}, false)
	s.Require().NoError(err)

	created, err := s.servers.Create(s.request("req-create"), s.batch(1, 3))

	s.Require().NoError(err)
	s.Equal("web", created.Server.Name)
	s.Equal("web", created.Server.Hostname)
	s.Len(s.servers.List(serverProject, app.ListFilter{}), 2)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/filters/affinity_filter.py#L82-L135
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/manager.py
func (s *ServersSuite) TestCreatePlacesBatchUpToServerPerHostRule() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	rule := 2
	group, err := app.NewServerGroups(s.compute, sequence("40000000-0000-4000-8000-")).Create(
		s.request("req-group"), "pairs", domain.PolicyAntiAffinity, &rule)
	s.Require().NoError(err)
	boot := func(count int) domain.Status {
		spec := s.batch(count, count)
		spec.GroupID = group.ID
		created, err := s.servers.Create(s.request("req-create"), spec)
		s.Require().NoError(err)
		detail, err := s.servers.Get(serverProject, created.Server.ID)
		s.Require().NoError(err)
		return detail.Server.Status()
	}

	tooMany, fits, full := boot(3), boot(2), boot(1)

	s.Equal(domain.StatusError, tooMany)
	s.Equal(domain.StatusActive, fits)
	s.Equal(domain.StatusError, full)
}
