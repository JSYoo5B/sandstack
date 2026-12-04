package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestNetworkStaleDetailRetainsBaselineWhileLiveOperationsChange(t *testing.T) {
	seed, service := newPortFixture()
	subnet, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.0.0.0/24"),
	})
	require.NoError(t, err)
	require.NoError(t, service.ReplaceResourceTags(seed.ProjectID, app.TagNetwork, seed.ID, []string{"before"}))
	baseline, err := service.GetDetail(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	require.NoError(t, service.SetStaleDetail(seed.ID, true))
	name, enabled := "changed live network", false

	updated, err := service.Update(seed.ProjectID, seed.ID, app.NetworkUpdate{
		Name: &name, AdminStateUp: &enabled,
	})
	require.NoError(t, err)
	require.NoError(t, service.SetDown(seed.ID, true))
	require.NoError(t, service.ReplaceResourceTags(seed.ProjectID, app.TagNetwork, seed.ID, []string{"after"}))
	require.NoError(t, service.DeleteSubnet(seed.ProjectID, subnet.ID))
	replacementSubnet, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.1.0.0/24"),
	})
	require.NoError(t, err)
	require.NoError(t, service.SetStaleDetail(seed.ID, true))

	stale, err := service.GetDetail(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	live, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	listed := service.List(seed.ProjectID, app.ListFilter{Names: []string{name}})

	assert.Equal(t, name, updated.Name)
	assert.True(t, updated.AdminDown)
	assert.Equal(t, baseline, stale)
	assert.Equal(t, name, live.Name)
	assert.True(t, live.AdminDown)
	assert.True(t, live.Down)
	assert.Equal(t, []string{"after"}, live.Tags)
	assert.Equal(t, []string{replacementSubnet.ID}, live.SubnetIDs)
	assert.Equal(t, []domain.Network{live}, listed)

	require.NoError(t, service.SetStaleDetail(seed.ID, false))
	require.NoError(t, service.SetStaleDetail(seed.ID, false))
	cleared, err := service.GetDetail(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, live, cleared)
	require.NoError(t, service.SetStaleDetail(seed.ID, true))
	newName := "changed after recapture"
	_, err = service.Update(seed.ProjectID, seed.ID, app.NetworkUpdate{Name: &newName})
	require.NoError(t, err)
	recaptured, err := service.GetDetail(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, live, recaptured)
}

func TestNetworkStaleDetailCopiesCapturedAndReturnedSlices(t *testing.T) {
	seed, service := newPortFixture()
	hints := []string{domain.AgentAvailabilityZone}
	created, err := service.CreateNetworkWithHints(seed.ProjectID, "with slices", false, true, hints)
	require.NoError(t, err)
	subnet, err := service.CreateSubnet(seed.ProjectID, created.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.0.0.0/24"),
	})
	require.NoError(t, err)
	tags := []string{"original"}
	require.NoError(t, service.ReplaceResourceTags(seed.ProjectID, app.TagNetwork, created.ID, tags))
	baseline, err := service.GetDetail(seed.ProjectID, created.ID)
	require.NoError(t, err)
	require.NoError(t, service.SetStaleDetail(created.ID, true))

	hints[0] = "changed input"
	tags[0] = "changed input"
	created.AvailabilityZoneHints[0] = "changed creation result"
	first, err := service.GetDetail(seed.ProjectID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, baseline, first)
	first.SubnetIDs[0] = "changed detail result"
	first.Tags[0] = "changed detail result"
	first.AvailabilityZoneHints[0] = "changed detail result"

	second, err := service.GetDetail(seed.ProjectID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, baseline, second)
	assert.Equal(t, []string{subnet.ID}, second.SubnetIDs)
	assert.Equal(t, []string{"original"}, second.Tags)
	assert.Equal(t, []string{domain.AgentAvailabilityZone}, second.AvailabilityZoneHints)
	assert.Equal(t, []string{"original"}, baseline.Tags)
}

func TestNetworkDetailOutagePrecedesStaleSnapshotAfterVisibilityChecks(t *testing.T) {
	seed, external, _, service := newExternalNetworkFixture("203.0.113.0/24")
	baseline, err := service.GetDetail(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	require.NoError(t, service.SetStaleDetail(seed.ID, true))
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	name := "live while stale"
	_, err = service.Update(seed.ProjectID, seed.ID, app.NetworkUpdate{Name: &name})
	require.NoError(t, err)

	foreign, foreignErr := service.GetDetail("foreign-project", seed.ID)
	missing, missingErr := service.GetDetail(seed.ProjectID, fixtureID(99))
	_, outageErr := service.GetDetail(seed.ProjectID, seed.ID)
	retry, retryErr := service.GetDetail(seed.ProjectID, seed.ID)

	assert.ErrorIs(t, foreignErr, app.ErrNetworkNotFound)
	assert.Zero(t, foreign)
	assert.ErrorIs(t, missingErr, app.ErrNetworkNotFound)
	assert.Zero(t, missing)
	assert.ErrorIs(t, outageErr, app.ErrDetailUnavailable)
	require.NoError(t, retryErr)
	assert.Equal(t, baseline, retry)
	for _, enabled := range []bool{false, true} {
		assert.ErrorIs(t, service.SetStaleDetail(fixtureID(99), enabled), app.ErrNetworkNotFound)
	}

	require.NoError(t, service.SetStaleDetail(external.ID, true))
	shared, err := service.GetDetail("another-project", external.ID)
	require.NoError(t, err)
	assert.Equal(t, external.ID, shared.ID)
	assert.True(t, shared.External)
}

func TestNetworkStaleDetailIsClearedOnDeletionIDReuseAndReset(t *testing.T) {
	seed := domain.Network{ID: fixtureID(1), ProjectID: "owner", Name: "fixture"}
	service := app.New(seed, func() string { return fixtureID(2) })
	seed = storedNetwork(t, service, seed)
	created, err := service.Create(seed.ProjectID, "old resource", false)
	require.NoError(t, err)
	require.NoError(t, service.SetStaleDetail(created.ID, true))

	require.NoError(t, service.Delete(seed.ProjectID, created.ID))
	_, deletedErr := service.GetDetail(seed.ProjectID, created.ID)
	assert.ErrorIs(t, deletedErr, app.ErrNetworkNotFound)
	assert.ErrorIs(t, service.SetStaleDetail(created.ID, false), app.ErrNetworkNotFound)
	replacement, err := service.Create(seed.ProjectID, "replacement", false)
	require.NoError(t, err)
	require.Equal(t, created.ID, replacement.ID)
	read, err := service.GetDetail(seed.ProjectID, replacement.ID)
	require.NoError(t, err)
	assert.Equal(t, replacement, read)
	require.NoError(t, service.SetStaleDetail(seed.ID, true))
	require.NoError(t, service.SetStaleDetail(replacement.ID, true))
	name := "changed seed"
	_, err = service.Update(seed.ProjectID, seed.ID, app.NetworkUpdate{Name: &name})
	require.NoError(t, err)

	service.Reset()

	reset, err := service.GetDetail(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, seed, reset)
	_, removedErr := service.GetDetail(seed.ProjectID, replacement.ID)
	assert.ErrorIs(t, removedErr, app.ErrNetworkNotFound)
	name = "after reset"
	_, err = service.Update(seed.ProjectID, seed.ID, app.NetworkUpdate{Name: &name})
	require.NoError(t, err)
	afterReset, err := service.GetDetail(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, name, afterReset.Name)
}
