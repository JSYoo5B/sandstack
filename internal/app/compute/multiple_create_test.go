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
