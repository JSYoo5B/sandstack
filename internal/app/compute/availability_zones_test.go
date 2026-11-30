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
