package network_test

import (
	"testing"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNetworkResetRestoresOriginalFixtureAttributesWithAdvancingClock(t *testing.T) {
	seed, external, externalSubnet, service := newExternalNetworkFixture("203.0.113.0/29")
	now := time.Date(2026, 12, 10, 1, 2, 3, 0, time.UTC)
	service.WithClock(func() time.Time { return now })
	originalSeed, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	originalExternal, err := service.Get(seed.ProjectID, external.ID)
	require.NoError(t, err)
	originalSubnet, err := service.GetSubnet(seed.ProjectID, externalSubnet.ID)
	require.NoError(t, err)
	groups, err := service.ListSecurityGroups(seed.ProjectID, app.SecurityGroupFilter{})
	require.NoError(t, err)
	require.Len(t, groups, 1)
	originalGroup := groups[0]
	require.Len(t, originalGroup.Rules, 4)

	now = now.Add(time.Hour)
	changedName := "changed"
	_, err = service.Update(seed.ProjectID, seed.ID, app.NetworkUpdate{Name: &changedName})
	require.NoError(t, err)
	_, err = service.UpdateSubnet(external.ProjectID, externalSubnet.ID, app.SubnetUpdate{Name: &changedName})
	require.NoError(t, err)
	_, err = service.UpdateSecurityGroup(seed.ProjectID, originalGroup.ID,
		app.SecurityGroupUpdate{Description: &changedName})
	require.NoError(t, err)
	require.NoError(t, service.DeleteSecurityGroupRule(seed.ProjectID, originalGroup.Rules[0].ID))
	_, err = service.Create(seed.ProjectID, "temporary", false)
	require.NoError(t, err)

	for range 2 {
		now = now.Add(time.Hour)
		service.Reset()

		restoredSeed, err := service.Get(seed.ProjectID, seed.ID)
		require.NoError(t, err)
		assert.Equal(t, originalSeed, restoredSeed)
		restoredExternal, err := service.Get(seed.ProjectID, external.ID)
		require.NoError(t, err)
		assert.Equal(t, originalExternal, restoredExternal)
		restoredSubnet, err := service.GetSubnet(seed.ProjectID, externalSubnet.ID)
		require.NoError(t, err)
		assert.Equal(t, originalSubnet, restoredSubnet)
		restoredGroup, err := service.GetSecurityGroup(seed.ProjectID, originalGroup.ID)
		require.NoError(t, err)
		assert.Equal(t, originalGroup, restoredGroup)

		created, err := service.Create(seed.ProjectID, "new-at-current-time", false)
		require.NoError(t, err)
		assert.Equal(t, now, created.CreatedAt)
		assert.Equal(t, now, created.UpdatedAt)
		assert.Greater(t, created.StandardAttrID, originalGroup.Rules[3].StandardAttrID)
		createdSubnet, err := service.CreateSubnet(seed.ProjectID, created.ID, app.SubnetCreate{
			CIDR: originalSubnet.CIDR,
		})
		require.NoError(t, err)
		assert.Equal(t, now, createdSubnet.CreatedAt)
		assert.Equal(t, now, createdSubnet.UpdatedAt)
	}
}

func TestNetworkWithClockEstablishesNewFixtureAttributeBaseline(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	service.WithClock(func() time.Time { return now })
	now = now.Add(time.Hour)
	service.WithClock(func() time.Time { return now })
	baseline, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	assert.Equal(t, now, baseline.CreatedAt)
	now = now.Add(time.Hour)

	service.Reset()

	restored, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	assert.Equal(t, baseline, restored)
}

// Fixture IDs live in separate resource namespaces. Attribute restoration must
// not conflate a network and the default security group with the same ID.
func TestNetworkResetFixtureAttributesKeepResourceNamespacesSeparate(t *testing.T) {
	initial, _ := newNetworkQuotaFixture()
	groups, err := initial.ListSecurityGroups("owner", app.SecurityGroupFilter{})
	require.NoError(t, err)
	require.Len(t, groups, 1)
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	service := app.New(domain.Network{ID: groups[0].ID, ProjectID: "owner"}, nil).
		WithClock(func() time.Time { return now })
	network, err := service.Get("owner", groups[0].ID)
	require.NoError(t, err)
	group, err := service.GetSecurityGroup("owner", groups[0].ID)
	require.NoError(t, err)
	now = now.Add(time.Hour)

	service.Reset()

	restoredNetwork, err := service.Get("owner", network.ID)
	require.NoError(t, err)
	assert.Equal(t, network, restoredNetwork)
	restoredGroup, err := service.GetSecurityGroup("owner", group.ID)
	require.NoError(t, err)
	assert.Equal(t, group, restoredGroup)
}
