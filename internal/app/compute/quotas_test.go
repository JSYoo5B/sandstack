package compute_test

import (
	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var novaQuotaDefaults = map[string]int{
	"cores": 20, "fixed_ips": -1, "floating_ips": -1, "injected_file_content_bytes": 10240,
	"injected_file_path_bytes": 255, "injected_files": 5, "instances": 10, "key_pairs": 100,
	"metadata_items": 128, "ram": 51200, "security_group_rules": -1, "security_groups": -1,
	"server_group_members": 10, "server_groups": 10,
}

func (s *ServersSuite) setQuota(projectID, userID string, values ...app.QuotaValue) {
	_, err := s.compute.UpdateQuotaSet(projectID, userID, values, true)
	s.Require().NoError(err)
}

func withQuota(base map[string]int, resource string, limit int) map[string]int {
	values := map[string]int{}
	for key, value := range base {
		values[key] = value
	}
	values[resource] = limit
	return values
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L58-L95
func (s *ServersSuite) TestQuotaDefaultsFollowTheDefaultClassOnly() {
	s.Require().Equal(novaQuotaDefaults, s.compute.QuotaDefaults())

	updated := s.compute.UpdateQuotaClass("default", []app.QuotaValue{{Resource: app.QuotaInstances, Limit: 5}})
	s.compute.UpdateQuotaClass("gold", []app.QuotaValue{{Resource: app.QuotaCores, Limit: 2}})

	expected := withQuota(novaQuotaDefaults, "instances", 5)
	s.Equal(expected, updated)
	s.Equal(expected, s.compute.QuotaDefaults())
	s.Equal(expected, s.compute.QuotaSet(serverProject, ""))
	s.Equal(withQuota(novaQuotaDefaults, "cores", 2), s.compute.QuotaClass("gold"))
	s.Equal(novaQuotaDefaults, s.compute.QuotaClass("silver"))
	s.Equal(5, s.compute.Limits(serverProject).Instances)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L207-L245
func (s *ServersSuite) TestUserQuotasFallBackToTheProject() {
	s.setQuota(serverProject, "", app.QuotaValue{Resource: app.QuotaCores, Limit: 8})
	s.setQuota(serverProject, serverUser,
		app.QuotaValue{Resource: app.QuotaInstances, Limit: 3},
		app.QuotaValue{Resource: app.QuotaFloatingIPs, Limit: 4})

	project := s.compute.QuotaSet(serverProject, "")
	user := s.compute.QuotaSet(serverProject, serverUser)

	s.Equal(withQuota(withQuota(novaQuotaDefaults, "cores", 8), "floating_ips", 4), project)
	s.Equal(withQuota(project, "instances", 3), user)
	s.Equal(8, s.compute.Limits(serverProject).Cores)
	s.Equal(novaQuotaDefaults, s.compute.QuotaSet(otherProject, ""))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L146-L205
func (s *ServersSuite) TestQuotaDetailCountsProjectOrUserUsage() {
	s.bootWithFlavor("small", serverImage, app.FixtureSmallFlavorID)
	_, err := s.serverGroups().Create(s.request("req-group"), "web", domain.PolicyAffinity, nil)
	s.Require().NoError(err)
	_, err = s.serverGroups().Create(app.ActionRequest{ProjectID: serverProject, UserID: "second"},
		"db", domain.PolicyAffinity, nil)
	s.Require().NoError(err)

	project := s.compute.QuotaDetail(serverProject, "")
	user := s.compute.QuotaDetail(serverProject, "second")

	s.Equal(app.QuotaUsage{Limit: 10, InUse: 2}, project[app.QuotaInstances])
	s.Equal(app.QuotaUsage{Limit: 20, InUse: 1}, project[app.QuotaCores])
	s.Equal(app.QuotaUsage{Limit: 51200, InUse: 2048}, project[app.QuotaRAM])
	s.Equal(app.QuotaUsage{Limit: 10, InUse: 2}, project[app.QuotaServerGroups])
	s.Equal(app.QuotaUsage{Limit: 100}, project[app.QuotaKeyPairs])
	s.Equal(app.QuotaUsage{Limit: 10}, project[app.QuotaServerGroupMembers])
	s.Equal(app.QuotaUsage{Limit: 10}, user[app.QuotaInstances])
	s.Equal(app.QuotaUsage{Limit: 10, InUse: 1}, user[app.QuotaServerGroups])
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L64-L79
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L300-L349
func (s *ServersSuite) TestQuotaUpdateValidatesEveryValueBeforeStoring() {
	s.bootWithFlavor("small", serverImage, app.FixtureSmallFlavorID)
	s.setQuota(serverProject, serverUser, app.QuotaValue{Resource: app.QuotaCores, Limit: 6})
	s.setQuota(serverProject, "second", app.QuotaValue{Resource: app.QuotaCores, Limit: 4})

	_, belowUsage := s.compute.UpdateQuotaSet(serverProject, "", []app.QuotaValue{
		{Resource: app.QuotaRAM, Limit: 4096}, {Resource: app.QuotaInstances, Limit: 1},
	}, false)
	ramAfterRejection := s.compute.QuotaSet(serverProject, "")[app.QuotaRAM]
	_, belowUsers := s.compute.UpdateQuotaSet(serverProject, "",
		[]app.QuotaValue{{Resource: app.QuotaCores, Limit: 9}}, false)
	_, aboveProject := s.compute.UpdateQuotaSet(serverProject, serverUser,
		[]app.QuotaValue{{Resource: app.QuotaCores, Limit: 17}}, false)
	_, userBelowUsage := s.compute.UpdateQuotaSet(serverProject, serverUser,
		[]app.QuotaValue{{Resource: app.QuotaRAM, Limit: 1024}}, false)
	unlimited, unlimitedErr := s.compute.UpdateQuotaSet(serverProject, "",
		[]app.QuotaValue{{Resource: app.QuotaInstances, Limit: -1}}, false)
	forced, forcedErr := s.compute.UpdateQuotaSet(serverProject, "",
		[]app.QuotaValue{{Resource: app.QuotaRAM, Limit: 0}}, true)

	s.ErrorIs(belowUsage, app.ErrInvalidQuotaLimit)
	s.EqualError(belowUsage,
		"Quota limit 1 for instances must be greater than or equal to already used and reserved 2.")
	s.Equal(51200, ramAfterRejection)
	s.EqualError(belowUsers,
		"Quota limit 9 for cores must be greater than or equal to already used and reserved 10.")
	s.EqualError(aboveProject, "Quota limit 17 for cores must be less than or equal to 16.")
	s.EqualError(userBelowUsage,
		"Quota limit 1024 for ram must be greater than or equal to already used and reserved 2048.")
	s.Require().NoError(unlimitedErr)
	s.Equal(-1, unlimited[app.QuotaInstances])
	s.Require().NoError(forcedErr)
	s.Equal(0, forced[app.QuotaRAM])
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/quotas.py#L148-L170
func (s *ServersSuite) TestQuotaDeleteAndResetRemoveStoredLimits() {
	s.setQuota(serverProject, "", app.QuotaValue{Resource: app.QuotaInstances, Limit: 4})
	s.setQuota(serverProject, serverUser, app.QuotaValue{Resource: app.QuotaCores, Limit: 2})
	s.setQuota(serverProject, "second", app.QuotaValue{Resource: app.QuotaCores, Limit: 3})

	s.compute.DeleteQuotaSet(serverProject, serverUser)

	s.Equal(withQuota(novaQuotaDefaults, "instances", 4), s.compute.QuotaSet(serverProject, serverUser))
	s.Equal(3, s.compute.QuotaSet(serverProject, "second")[app.QuotaCores])

	s.compute.DeleteQuotaSet(serverProject, "")

	s.Equal(novaQuotaDefaults, s.compute.QuotaSet(serverProject, "second"))

	s.setQuota(serverProject, "", app.QuotaValue{Resource: app.QuotaKeyPairs, Limit: 1})
	s.compute.UpdateQuotaClass("default", []app.QuotaValue{{Resource: app.QuotaRAM, Limit: 1}})
	s.compute.Reset()

	s.Equal(novaQuotaDefaults, s.compute.QuotaSet(serverProject, ""))
	s.Equal(novaQuotaDefaults, s.compute.QuotaDefaults())
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L1134-L1243
func (s *ServersSuite) TestServerCreateChecksInstanceCoreAndRAMQuotas() {
	s.setQuota(serverProject, "", app.QuotaValue{Resource: app.QuotaInstances, Limit: 1})
	_, instancesErr := s.servers.Create(s.request("req-instances"), app.ServerCreate{
		Name: "web", ImageID: serverImage, FlavorID: app.FixtureFlavorID,
	})
	s.setQuota(serverProject, "",
		app.QuotaValue{Resource: app.QuotaInstances, Limit: 10},
		app.QuotaValue{Resource: app.QuotaCores, Limit: 0},
		app.QuotaValue{Resource: app.QuotaRAM, Limit: 1024})
	_, resourcesErr := s.servers.Create(s.request("req-resources"), app.ServerCreate{
		Name: "web", ImageID: serverImage, FlavorID: app.FixtureSmallFlavorID,
	})
	s.compute.DeleteQuotaSet(serverProject, "")
	s.setQuota(serverProject, serverUser, app.QuotaValue{Resource: app.QuotaInstances, Limit: 0})
	_, userErr := s.servers.Create(s.request("req-user"), app.ServerCreate{
		Name: "web", ImageID: serverImage, FlavorID: app.FixtureFlavorID,
	})

	s.ErrorIs(instancesErr, app.ErrQuotaExceeded)
	s.EqualError(instancesErr, "Quota exceeded for instances: Requested 1, but already used 1 of 1 instances")
	s.EqualError(resourcesErr,
		"Quota exceeded for cores, ram: Requested 1, 2048, but already used 0, 0 of 0, 1024 cores, ram")
	s.EqualError(userErr, "Quota exceeded for instances: Requested 1, but already used 1 of 0 instances")
	s.Len(s.servers.List(serverProject, app.ListFilter{}), 1)
	s.Equal(1, s.compute.Limits(serverProject).Usage.Instances)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4093-L4140
func (s *ServersSuite) TestResizeChecksAddedRAMAgainstQuota() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	serverID := s.bootFromImage("web", serverImage)
	s.setQuota(serverProject, "", app.QuotaValue{Resource: app.QuotaRAM, Limit: 1024})

	resizeErr := s.servers.Resize(s.request("req-resize"), serverID, app.FixtureSmallFlavorID, nil)

	s.ErrorIs(resizeErr, app.ErrQuotaExceeded)
	s.EqualError(resizeErr, "Quota exceeded for ram: Requested 1536, but already used 512 of 1024 ram")
	server, err := s.servers.Get(serverProject, serverID)
	s.Require().NoError(err)
	s.Equal(app.FixtureFlavorID, server.FlavorID)

	s.setQuota(serverProject, "", app.QuotaValue{Resource: app.QuotaRAM, Limit: 2048})

	s.NoError(s.servers.Resize(s.request("req-fits"), serverID, app.FixtureSmallFlavorID, nil))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L467-L617
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_groups.py#L222-L231
func (s *ServersSuite) TestKeyPairAndServerGroupQuotasUseStoredLimits() {
	s.setQuota(serverProject, "", app.QuotaValue{Resource: app.QuotaKeyPairs, Limit: 5})
	s.setQuota(serverProject, serverUser,
		app.QuotaValue{Resource: app.QuotaKeyPairs, Limit: 2},
		app.QuotaValue{Resource: app.QuotaServerGroups, Limit: 1})

	_, first := s.serverGroups().Create(s.request("req-first"), "first", domain.PolicyAffinity, nil)
	_, second := s.serverGroups().Create(s.request("req-second"), "second", domain.PolicyAffinity, nil)
	_, colleague := s.serverGroups().Create(app.ActionRequest{ProjectID: serverProject, UserID: "second"},
		"colleague", domain.PolicyAffinity, nil)

	s.Equal(2, s.compute.KeyPairQuota(serverProject, serverUser))
	s.Equal(5, s.compute.KeyPairQuota(serverProject, "second"))
	s.Equal(100, s.compute.KeyPairQuota(otherProject, serverUser))
	s.NoError(first)
	s.ErrorIs(second, app.ErrServerGroupQuota)
	s.NoError(colleague)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L530-L548
func (s *ServersSuite) TestMetadataItemsQuotaUsesStoredLimits() {
	s.setQuota(serverProject, "", app.QuotaValue{Resource: app.QuotaMetadataItems, Limit: 1})

	_, createErr := s.servers.Create(s.request("req-create"), app.ServerCreate{
		Name: "web", ImageID: serverImage, FlavorID: app.FixtureFlavorID,
		Metadata: map[string]string{"a": "1", "b": "2"},
	})
	_, mergeErr := s.compute.MergeMetadata(s.request("req-merge"), "fixture", map[string]string{"a": "1", "b": "2"})

	s.ErrorIs(createErr, app.ErrServerMetadataQuota)
	s.EqualError(createErr, "Maximum number of metadata items exceeds 1")
	s.ErrorIs(mergeErr, app.ErrServerMetadataQuota)
	s.Equal(1, s.compute.Limits(serverProject).MetadataItems)
}
