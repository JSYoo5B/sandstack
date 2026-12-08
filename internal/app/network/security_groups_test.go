package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestDefaultSecurityGroupFiltersAndRulesStayScoped(t *testing.T) {
	const projectID = "owner"
	service := app.New(domain.Network{ID: "network", ProjectID: projectID}, nil)
	groups := listSecurityGroups(t, service, projectID, app.SecurityGroupFilter{})
	require.Len(t, groups, 1)
	group := groups[0]
	require.Len(t, group.Rules, 4)
	assert.True(t, group.Stateful)
	assert.Equal(t, "default", group.Name)
	assert.Equal(t, projectID, group.ProjectID)
	filters := app.SecurityGroupFilter{
		IDs: []string{"unknown", group.ID}, Names: []string{"other", "default"},
		ProjectIDs: []string{"other", projectID}, TenantIDs: []string{projectID},
	}
	assert.Equal(t, []domain.SecurityGroup{group}, listSecurityGroups(t, service, projectID, filters))
	filters.TenantIDs = []string{"other"}
	assert.Empty(t, listSecurityGroups(t, service, projectID, filters))
	foreign, err := service.ListSecurityGroups("foreign", app.SecurityGroupFilter{})
	assert.ErrorIs(t, err, app.ErrNetworkIDGeneration)
	assert.Empty(t, foreign)
	_, err = service.GetSecurityGroup("foreign", group.ID)
	assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound)
	_, err = service.GetSecurityGroup(projectID, "missing")
	assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound)

	detail, err := service.GetSecurityGroup(projectID, group.ID)
	require.NoError(t, err)
	assert.Equal(t, group, detail)
	detail.Rules[0].Direction = "mutated by caller"
	assert.Equal(t, []domain.SecurityGroup{group}, listSecurityGroups(t, service, projectID, app.SecurityGroupFilter{}))
}

func TestCustomSecurityGroupsShareFiltersAndRemainProjectOwned(t *testing.T) {
	const projectID = "owner"
	sequence := 0
	service := app.New(domain.Network{ID: "network", ProjectID: projectID}, func() string {
		sequence++
		return fixtureID(sequence)
	})
	defaultGroups := listSecurityGroups(t, service, projectID, app.SecurityGroupFilter{})
	require.Len(t, defaultGroups, 1)
	assert.ErrorIs(t, service.DeleteSecurityGroup(projectID, defaultGroups[0].ID), app.ErrSecurityGroupDefaultDelete)
	assert.ErrorIs(t, service.DeleteSecurityGroup("foreign", defaultGroups[0].ID), app.ErrSecurityGroupNotFound)
	_, err := service.CreateSecurityGroup(projectID, "dEFault", "", true)
	assert.ErrorIs(t, err, app.ErrSecurityGroupDefaultName)

	first, err := service.CreateSecurityGroup(projectID, "custom", "stateful disabled", false)
	require.NoError(t, err)
	second, err := service.CreateSecurityGroup(projectID, "custom", "", true)
	require.NoError(t, err)
	foreign, err := service.CreateSecurityGroup("foreign", "custom", "", true)
	require.NoError(t, err)
	assert.False(t, first.Stateful)
	assert.Equal(t, "stateful disabled", first.Description)
	assert.Equal(t, []domain.SecurityGroupRule{
		{
			StandardAttributes: first.Rules[0].StandardAttributes, ID: fixtureID(2),
			Direction: "egress", EtherType: "IPv4", NullDescription: true,
		},
		{
			StandardAttributes: first.Rules[1].StandardAttributes, ID: fixtureID(3),
			Direction: "egress", EtherType: "IPv6", NullDescription: true,
		},
	}, first.Rules)
	filter := app.SecurityGroupFilter{Names: []string{"custom"}}
	assert.Equal(t, []domain.SecurityGroup{first, second}, listSecurityGroups(t, service, projectID, filter))
	assert.Equal(t, []domain.SecurityGroup{foreign}, listSecurityGroups(t, service, "foreign", filter))
	assert.ErrorIs(t, service.DeleteSecurityGroup("foreign", first.ID), app.ErrSecurityGroupNotFound)
	_, err = service.GetSecurityGroup(projectID, foreign.ID)
	assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound)
	first.Rules[0].Direction = "mutated response"
	current, err := service.GetSecurityGroup(projectID, first.ID)
	require.NoError(t, err)
	assert.Equal(t, "egress", current.Rules[0].Direction)
	require.NoError(t, service.DeleteSecurityGroup(projectID, first.ID))
	assert.ErrorIs(t, service.DeleteSecurityGroup(projectID, first.ID), app.ErrSecurityGroupNotFound)
	service.Reset()
	assert.Equal(t, defaultGroups, listSecurityGroups(t, service, projectID, app.SecurityGroupFilter{}))
	assert.NotContains(t, listSecurityGroups(t, service, "foreign", app.SecurityGroupFilter{}), foreign)
}

func TestSecurityGroupCreationReservesEveryIDBeforePublishing(t *testing.T) {
	const projectID = "owner"
	seed := domain.Network{ID: "network", ProjectID: projectID}
	defaultGroups := listSecurityGroups(t, app.New(seed, nil), projectID, app.SecurityGroupFilter{})
	require.Len(t, defaultGroups, 1)
	groupID, ipv4ID, ipv6ID, networkID := fixtureID(1), fixtureID(2), fixtureID(3), fixtureID(4)
	ids := []string{
		defaultGroups[0].ID, groupID, groupID, ipv4ID, "invalid",
		groupID, ipv4ID, defaultGroups[0].Rules[0].ID, ipv6ID, ipv6ID, networkID,
	}
	service := app.New(seed, func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})

	_, err := service.CreateSecurityGroup(projectID, "partial", "", true)
	assert.ErrorIs(t, err, app.ErrNetworkIDGeneration)
	assert.Equal(t, defaultGroups, listSecurityGroups(t, service, projectID, app.SecurityGroupFilter{}))

	created, err := service.CreateSecurityGroup(projectID, "complete", "", true)
	require.NoError(t, err)
	assert.Equal(t, groupID, created.ID)
	require.Len(t, created.Rules, 2)
	assert.Equal(t, ipv4ID, created.Rules[0].ID)
	assert.Equal(t, ipv6ID, created.Rules[1].ID)
	createdNetwork, err := service.Create(projectID, "network", false)
	require.NoError(t, err)
	assert.Equal(t, networkID, createdNetwork.ID)
}

func TestAdditionalProjectGetsItsOwnDefaultSecurityGroup(t *testing.T) {
	const seedProject, otherProject = "owner", "other"
	sequence := 0
	service := app.New(domain.Network{ID: fixtureID(1000), ProjectID: seedProject}, func() string {
		sequence++
		return fixtureID(sequence)
	})
	seedGroups := listSecurityGroups(t, service, seedProject, app.SecurityGroupFilter{})
	require.Len(t, seedGroups, 1)

	network, err := service.Create(otherProject, "other", false)
	require.NoError(t, err)
	port, err := service.CreatePort(otherProject, network.ID, "", false, nil)
	require.NoError(t, err)
	groups := listSecurityGroups(t, service, otherProject, app.SecurityGroupFilter{})
	rules := listSecurityGroupRules(t, service, otherProject, app.SecurityGroupRuleFilter{})

	require.Len(t, groups, 1)
	group := groups[0]
	assert.NotEqual(t, seedGroups[0].ID, group.ID)
	assert.Equal(t, "default", group.Name)
	assert.Equal(t, otherProject, group.ProjectID)
	assert.True(t, group.Stateful)
	assert.Equal(t, []string{group.ID}, port.SecurityGroups)
	require.Len(t, group.Rules, 4)
	for i := range group.Rules {
		group.Rules[i].StandardAttributes = domain.StandardAttributes{}
	}
	assert.Equal(t, []domain.SecurityGroupRule{
		{ID: group.Rules[0].ID, Direction: "egress", EtherType: "IPv4", NullDescription: true},
		{ID: group.Rules[1].ID, Direction: "egress", EtherType: "IPv6", NullDescription: true},
		{ID: group.Rules[2].ID, Direction: "ingress", EtherType: "IPv4", RemoteGroupID: group.ID, NullDescription: true},
		{ID: group.Rules[3].ID, Direction: "ingress", EtherType: "IPv6", RemoteGroupID: group.ID, NullDescription: true},
	}, group.Rules)
	require.Len(t, rules, 4)
	for _, rule := range rules {
		assert.Equal(t, group.ID, rule.GroupID)
		assert.Equal(t, otherProject, rule.ProjectID)
		assert.True(t, rule.BelongsToDefault)
	}
	assert.Equal(t, seedGroups, listSecurityGroups(t, service, seedProject, app.SecurityGroupFilter{}))
	assert.ErrorIs(t, service.DeleteSecurityGroup(otherProject, group.ID), app.ErrSecurityGroupDefaultDelete)
	_, err = service.CreatePortWithOptions(seedProject, fixtureID(1000), "", false, nil, nil, &[]string{group.ID})
	assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound)
	_, err = service.CreateSecurityGroupRule(seedProject, seedGroups[0].ID, domain.SecurityGroupRule{
		Direction: "ingress", EtherType: "IPv4", RemoteGroupID: group.ID,
	})
	assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound)
}

func TestSecurityGroupTriggersCreateDefaultGroupOncePerProject(t *testing.T) {
	triggers := map[string]func(*testing.T, *app.Service, string){
		"list groups": func(t *testing.T, service *app.Service, projectID string) {
			listSecurityGroups(t, service, projectID, app.SecurityGroupFilter{Names: []string{"none"}})
		},
		"list rules": func(t *testing.T, service *app.Service, projectID string) {
			listSecurityGroupRules(t, service, projectID, app.SecurityGroupRuleFilter{})
		},
		"create group": func(t *testing.T, service *app.Service, projectID string) {
			_, err := service.CreateSecurityGroup(projectID, "custom", "", true)
			require.NoError(t, err)
		},
		"create network": func(t *testing.T, service *app.Service, projectID string) {
			_, err := service.Create(projectID, "network", false)
			require.NoError(t, err)
		},
	}
	for name, trigger := range triggers {
		t.Run(name, func(t *testing.T) {
			sequence := 0
			service := app.New(domain.Network{ID: fixtureID(1000), ProjectID: "owner"}, func() string {
				sequence++
				return fixtureID(sequence)
			})

			trigger(t, service, "other")
			trigger(t, service, "other")
			defaults := listSecurityGroups(t, service, "other", app.SecurityGroupFilter{Names: []string{"default"}})
			service.Reset()
			restored := listSecurityGroups(t, service, "owner", app.SecurityGroupFilter{})

			require.Len(t, defaults, 1)
			assert.Equal(t, "other", defaults[0].ProjectID)
			require.Len(t, restored, 1)
			assert.Equal(t, "owner", restored[0].ProjectID)
			_, err := service.GetSecurityGroup("other", defaults[0].ID)
			assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound)
		})
	}
}
