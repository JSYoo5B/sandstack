package compute_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1637-L1663
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3856-L3866
func (s *ServersSuite) TestTrustedCertsAreKeptAndReplacedByRebuild() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	created, err := s.servers.Create(s.request("req-create"), app.ServerCreate{
		Name: "web", ImageID: serverImage, FlavorID: app.FixtureFlavorID, TrustedCerts: []string{"cert-a"},
	})
	s.Require().NoError(err)
	serverID := created.Server.ID

	kept, keepErr := s.servers.Rebuild(s.request("req-keep"), serverID, app.ServerRebuild{ImageID: serverImage})
	replaced, replaceErr := s.servers.Rebuild(s.request("req-replace"), serverID, app.ServerRebuild{
		ImageID: serverImage, SetTrustedCerts: true, TrustedCerts: []string{"cert-b", "cert-c"},
	})
	unset, unsetErr := s.servers.Rebuild(s.request("req-unset"), serverID, app.ServerRebuild{
		ImageID: serverImage, SetTrustedCerts: true,
	})

	s.Equal([]string{"cert-a"}, created.Server.TrustedCerts)
	s.Require().NoError(keepErr)
	s.Equal([]string{"cert-a"}, kept.Server.TrustedCerts)
	s.Require().NoError(replaceErr)
	s.Equal([]string{"cert-b", "cert-c"}, replaced.Server.TrustedCerts)
	s.Require().NoError(unsetErr)
	s.Nil(unset.Server.TrustedCerts)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1743-L1752
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3880-L3893
func (s *ServersSuite) TestTrustedCertsAreRefusedForVolumeBackedServers() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	boot := volumeBoot("web", app.BlockDevice{
		SourceType: app.BlockDeviceSourceVolume, UUID: s.bootableVolume(), BootIndex: bootIndex(0),
	})
	trusted := boot
	trusted.TrustedCerts = []string{"cert-a"}

	_, createErr := s.servers.Create(s.request("req-refused"), trusted)
	created, err := s.servers.Create(s.request("req-create"), boot)
	s.Require().NoError(err)
	_, rebuildErr := s.servers.Rebuild(s.request("req-rebuild"), created.Server.ID, app.ServerRebuild{
		ImageID: serverImage, SetTrustedCerts: true, TrustedCerts: []string{"cert-a"},
	})

	s.ErrorIs(createErr, app.ErrCertificateValidation)
	s.EqualError(createErr, "Image certificate validation is not supported when booting from volume")
	s.ErrorIs(rebuildErr, app.ErrCertificateValidation)
	s.EqualError(rebuildErr, "Image certificate validation is not supported for volume-backed servers.")
	s.Equal([]string{domain.ActionCreate}, s.actionNames(created.Server.ID))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_groups.py#L216-L258
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/filters/affinity_filter.py#L82-L128
func (s *ServersSuite) TestAntiAffinityRuleAllowsServersPerHost() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	groups := s.serverGroups()
	limit := 2
	_, refused := groups.Create(s.request("req-refused"), "web", domain.PolicyAffinity, &limit)
	group, err := groups.Create(s.request("req-group"), "web", domain.PolicyAntiAffinity, &limit)
	s.Require().NoError(err)
	limit = 5

	first := s.groupMember(group.ID, "first")
	second := s.groupMember(group.ID, "second")
	third := s.groupMember(group.ID, "third")

	s.ErrorIs(refused, app.ErrServerGroupRules)
	s.Require().NotNil(group.MaxServerPerHost)
	s.Equal(2, *group.MaxServerPerHost)
	s.Equal(domain.StatusActive, first.Server.Status())
	s.Equal(domain.StatusActive, second.Server.Status())
	s.Equal(domain.StatusError, third.Server.Status())
	s.Equal(noValidHost, third.Server.Fault.Message)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1608-L1631
func TestChangesBeforeKeepsServersUpdatedAtOrBefore(t *testing.T) {
	now := time.Date(2026, time.December, 3, 4, 5, 6, 0, time.UTC)
	service := app.New(domain.Server{
		ID: "updated", ProjectID: "owner", CreatedAt: now, UpdatedAt: now,
	}, func() time.Time { return now }, nil)
	before := now.Add(-time.Nanosecond)
	since := now

	assert.Len(t, service.List("owner", app.ListFilter{ChangesBefore: &now}), 1)
	assert.Empty(t, service.List("owner", app.ListFilter{ChangesBefore: &before}))
	assert.Len(t, service.List("owner", app.ListFilter{ChangesSince: &since, ChangesBefore: &now}), 1)
	unknown := app.New(domain.Server{ID: "unknown", ProjectID: "owner", CreatedAt: now},
		func() time.Time { return now }, nil)
	assert.Empty(t, unknown.List("owner", app.ListFilter{ChangesBefore: &now}))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L3896-L3928
func TestPageActionsKeepsActionsUpdatedAtOrBefore(t *testing.T) {
	now := time.Date(2026, time.December, 3, 4, 5, 6, 0, time.UTC)
	actions := []domain.Action{
		{RequestID: "req-newer", StartTime: now.Add(time.Hour)},
		{RequestID: "req-exact", StartTime: now.Add(500 * time.Nanosecond)},
		{RequestID: "req-older", StartTime: now.Add(-time.Hour)},
	}
	since := now.Add(-time.Minute)

	before, err := app.PageActions(actions, app.ActionPage{Before: &now, Limit: 10})
	require.NoError(t, err)
	window, windowErr := app.PageActions(actions, app.ActionPage{Since: &since, Before: &now, Limit: 10})
	require.NoError(t, windowErr)

	assert.Equal(t, []string{"req-exact", "req-older"}, actionRequestIDs(before))
	assert.Equal(t, []string{"req-exact"}, actionRequestIDs(window))
}

func actionRequestIDs(actions []domain.Action) []string {
	ids := make([]string, len(actions))
	for i, action := range actions {
		ids[i] = action.RequestID
	}
	return ids
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L1964-L2030
func (s *ServersSuite) TestImageRootVolumeUsesRequestedVolumeType() {
	s.addSubnet(serverNetwork, "10.20.0.0/24")
	gold, err := s.volumes.CreateVolumeType(appvolume.VolumeTypeCreate{Name: "gold", Public: true})
	s.Require().NoError(err)
	_, err = s.volumes.CreateVolumeType(appvolume.VolumeTypeCreate{Name: "hidden"})
	s.Require().NoError(err)
	boot := func(volumeType string) (app.CreatedServer, error) {
		return s.servers.Create(s.request("req-"+volumeType), volumeBoot("web", app.BlockDevice{
			SourceType: app.BlockDeviceSourceImage, UUID: serverImage, BootIndex: bootIndex(0), VolumeSize: 1,
			VolumeType: volumeType,
		}))
	}

	_, missingErr := boot("missing")
	_, hiddenErr := boot("hidden")
	created, err := boot(gold.ID)

	s.ErrorIs(missingErr, app.ErrVolumeTypeNotFound)
	s.EqualError(missingErr, "Volume type missing could not be found.")
	s.ErrorIs(hiddenErr, app.ErrVolumeTypeNotFound)
	s.Require().NoError(err)
	detail, err := s.servers.Get(serverProject, created.Server.ID)
	s.Require().NoError(err)
	s.Require().Len(detail.AttachedVolumeIDs, 1)
	root, err := s.volumes.Get(serverProject, detail.AttachedVolumeIDs[0])
	s.Require().NoError(err)
	s.Equal(gold.ID, root.TypeID)
}
