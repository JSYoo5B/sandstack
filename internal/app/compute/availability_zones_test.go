package compute_test

import (
	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/availability_zones.py#L108-L158
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/conf/availability_zone.py#L20-L44
func (s *ServersSuite) TestListAvailabilityZonesReportsFixtureHostZone() {
	zones := s.compute.ListAvailabilityZones()

	s.Equal([]domain.AvailabilityZone{{Name: "nova", Available: true}}, zones)
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/compute/api.py#L2286-L2291
func (s *ServersSuite) TestCreateInDefaultAvailabilityZone() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")

	created, err := s.servers.Create(s.request("req-create"), app.ServerCreate{
		Name: "web", ImageID: serverImage, FlavorID: app.FixtureFlavorID, Zone: app.DefaultAvailabilityZone,
	})

	s.Require().NoError(err)
	detail, err := s.servers.Get(serverProject, created.Server.ID)
	s.Require().NoError(err)
	s.Equal(domain.StatusActive, detail.Status())
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/compute/api.py#L2286-L2291
func (s *ServersSuite) TestCreateRejectsUnavailableZoneAfterFlavor() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")

	_, zoneErr := s.servers.Create(s.request("req-zone"), app.ServerCreate{
		Name: "web", ImageID: "missing", FlavorID: app.FixtureFlavorID, Zone: "internal",
	})
	_, flavorErr := s.servers.Create(s.request("req-flavor"), app.ServerCreate{
		Name: "web", ImageID: serverImage, FlavorID: "42", Zone: "internal",
	})

	s.ErrorIs(zoneErr, app.ErrAvailabilityZoneUnavailable)
	s.EqualError(zoneErr, "The requested availability zone is not available")
	s.ErrorIs(flavorErr, app.ErrFlavorNotFound)
	s.Len(s.servers.List(serverProject, app.ListFilter{}), 1)
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/availability_zones.py#L181-L212
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/conductor/manager.py#L1751-L1756
func (s *ServersSuite) TestScheduledServerReportsHostZone() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")

	unrequested, unrequestedErr := s.servers.Create(s.request("req-unrequested"), app.ServerCreate{
		Name: "web", ImageID: serverImage, FlavorID: app.FixtureFlavorID,
	})
	requested, requestedErr := s.servers.Create(s.request("req-requested"), app.ServerCreate{
		Name: "db", ImageID: serverImage, FlavorID: app.FixtureFlavorID, Zone: app.DefaultAvailabilityZone,
	})

	s.Require().NoError(unrequestedErr)
	s.Require().NoError(requestedErr)
	s.Equal("nova", unrequested.Server.AvailabilityZone)
	s.Equal("nova", requested.Server.AvailabilityZone)
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/availability_zones.py#L181-L189
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/compute/api.py#L655-L682
func (s *ServersSuite) TestUnscheduledServerKeepsRequestedZone() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	group, err := s.serverGroups().Create(s.request("req-group"), "web", domain.PolicyAntiAffinity, nil)
	s.Require().NoError(err)
	s.groupMember(group.ID, "first")

	unrequested := s.groupMember(group.ID, "second")
	requested, requestedErr := s.servers.Create(s.request("req-third"), app.ServerCreate{
		Name: "third", ImageID: serverImage, FlavorID: app.FixtureFlavorID,
		GroupID: group.ID, Zone: app.DefaultAvailabilityZone,
	})

	s.Require().NoError(requestedErr)
	s.Equal(domain.StatusError, unrequested.Server.Status())
	s.Empty(unrequested.Server.AvailabilityZone)
	s.Equal(domain.StatusError, requested.Server.Status())
	s.Equal("nova", requested.Server.AvailabilityZone)
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/availability_zones.py#L181-L212
func (s *ServersSuite) TestHeldBuildReportsZoneOnceScheduled() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	s.compute.SetHoldBuilds(true)
	spec := app.ServerCreate{Name: "web", ImageID: serverImage, FlavorID: app.FixtureFlavorID}
	completed, err := s.servers.Create(s.request("req-complete"), spec)
	s.Require().NoError(err)
	failed, err := s.servers.Create(s.request("req-fail"), spec)
	s.Require().NoError(err)
	building, err := s.servers.Get(serverProject, completed.Server.ID)
	s.Require().NoError(err)

	s.Require().NoError(s.servers.FinishBuild(completed.Server.ID, false))
	s.Require().NoError(s.servers.FinishBuild(failed.Server.ID, true))

	active, err := s.servers.Get(serverProject, completed.Server.ID)
	s.Require().NoError(err)
	unscheduled, err := s.servers.Get(serverProject, failed.Server.ID)
	s.Require().NoError(err)
	s.Empty(building.AvailabilityZone)
	s.Equal("nova", active.AvailabilityZone)
	s.Equal(domain.StatusError, unscheduled.Status())
	s.Empty(unscheduled.AvailabilityZone)
}
