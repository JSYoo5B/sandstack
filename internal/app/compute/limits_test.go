package compute_test

import (
	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/conf/quota.py#L57-L183
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/quota.py#L1417-L1447
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/quota.py#L887-L889
func (s *ServersSuite) TestLimitsReportNovaDefaults() {
	limits := s.compute.Limits("empty-project")

	s.Equal(app.Limits{
		Instances:                10,
		Cores:                    20,
		RAMMiB:                   51200,
		MetadataItems:            128,
		InjectedFiles:            5,
		InjectedFileContentBytes: 10240,
		KeyPairs:                 100,
		ServerGroups:             10,
		ServerGroupMembers:       10,
		FloatingIPs:              -1,
		SecurityGroups:           -1,
		SecurityGroupRules:       -1,
	}, limits)
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/objects/instance.py#L1650-L1678
func (s *ServersSuite) TestLimitsCountProjectServersFlavorsAndGroups() {
	errored, err := s.servers.Create(s.request("req-errored"), app.ServerCreate{
		Name: "errored", ImageID: serverImage, FlavorID: app.FixtureSmallFlavorID,
	})
	s.Require().NoError(err)
	detail, err := s.servers.Get(serverProject, errored.Server.ID)
	s.Require().NoError(err)
	s.Require().Equal(domain.StatusError, detail.Status())
	_, err = s.serverGroups().Create(s.request("req-group"), "web", domain.PolicyAntiAffinity, nil)
	s.Require().NoError(err)
	otherImage, _ := s.prepareOtherProject()
	_, err = s.servers.Create(s.otherRequest("req-other"), app.ServerCreate{
		Name: "other", ImageID: otherImage, FlavorID: app.FixtureFlavorID,
	})
	s.Require().NoError(err)

	primary := s.compute.Limits(serverProject).Usage
	other := s.compute.Limits(otherProject).Usage

	s.Equal(app.Usage{Instances: 2, Cores: 1, RAMMiB: 2048, ServerGroups: 1}, primary)
	s.Equal(app.Usage{Instances: 1, Cores: 1, RAMMiB: 512}, other)
}

func (s *ServersSuite) TestLimitsReleaseDeletedServers() {
	created, err := s.servers.Create(s.request("req-create"), app.ServerCreate{
		Name: "web", ImageID: serverImage, FlavorID: app.FixtureFlavorID,
	})
	s.Require().NoError(err)
	s.Require().Equal(2, s.compute.Limits(serverProject).Usage.Instances)

	s.Require().NoError(s.servers.Delete(s.request("req-delete"), created.Server.ID))

	s.Equal(app.Usage{Instances: 1}, s.compute.Limits(serverProject).Usage)
}
