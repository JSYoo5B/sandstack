package network_test

import (
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/utils.py#L172-L191
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/model_query.py#L134-L173
func TestAllProjectNetworkListsKeepFiltersOrderAndMarkers(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	other, err := service.Create("other", "beta", false)
	require.NoError(t, err)
	own, err := service.Create("owner", "alpha", false)
	require.NoError(t, err)

	scoped := service.List("owner", app.ListFilter{})
	all := service.List("owner", app.ListFilter{AllProjects: true})
	filtered := service.List("owner", app.ListFilter{AllProjects: true, ProjectIDs: []string{"other"}})
	byTenant := service.List("owner", app.ListFilter{AllProjects: true, TenantIDs: []string{"admin"}})
	page, pageErr := service.GetListPage("owner", app.ListFilter{AllProjects: true}, app.NetworkPageOptions{
		PageOptions: app.PageOptions{Marker: fixtureID(2000), Limit: 1},
	})
	scopedPage, scopedErr := service.GetListPage("owner", app.ListFilter{}, app.NetworkPageOptions{
		PageOptions: app.PageOptions{Marker: other.ID, Limit: 1},
	})
	named, namedErr := service.ListNetworksPage("owner", app.ListFilter{AllProjects: true}, app.NetworkPageOptions{
		PageOptions: app.PageOptions{Sort: []app.SortKey{{Field: "name"}}},
	})

	assert.Equal(t, []string{fixtureID(1000), fixtureID(2000), own.ID}, networkIDs(scoped))
	assert.Equal(t, []string{fixtureID(1000), fixtureID(2000), other.ID, own.ID}, networkIDs(all))
	assert.Equal(t, []string{other.ID}, networkIDs(filtered))
	assert.Equal(t, []string{fixtureID(2000)}, networkIDs(byTenant))
	require.NoError(t, pageErr)
	assert.Equal(t, []string{other.ID}, networkIDs(page.Items))
	assert.ErrorIs(t, scopedErr, app.ErrNetworkNotFound)
	assert.Empty(t, scopedPage.Items)
	require.NoError(t, namedErr)
	assert.Equal(t, []string{own.ID, other.ID, fixtureID(2000), fixtureID(1000)}, networkIDs(named.Items))
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/utils.py#L172-L191
func TestAllProjectListsIncludeEveryProjectsResources(t *testing.T) {
	seed, external, _, service := newExternalNetworkFixture("203.0.113.0/24")
	router, err := service.CreateRouterWithGateway("other", "edge", "", true,
		app.RouterGatewayUpdate{NetworkID: external.ID})
	require.NoError(t, err)
	floatingIP, err := service.CreateFloatingIP("other", app.FloatingIPCreate{NetworkID: external.ID})
	require.NoError(t, err)
	group, err := service.CreateSecurityGroup("other", "web", "", true)
	require.NoError(t, err)
	policy, err := service.CreateRBACPolicy("other", app.RBACPolicyCreate{
		ObjectType: domain.RBACObjectSecurityGroup, ObjectID: group.ID,
		Action: domain.RBACActionAccessShared, TargetProject: "third",
	})
	require.NoError(t, err)

	ownPorts := service.ListPorts(seed.ProjectID, app.PortListFilter{})
	allPorts := service.ListPorts(seed.ProjectID, app.PortListFilter{AllProjects: true})
	routers := service.ListRouters(seed.ProjectID, app.RouterListFilter{AllProjects: true})
	floatingIPs := service.ListFloatingIPs(seed.ProjectID, app.FloatingIPListFilter{AllProjects: true})
	groups, groupErr := service.ListSecurityGroups(seed.ProjectID, app.SecurityGroupFilter{
		AllProjects: true, ProjectIDs: []string{"other"},
	})
	rules, ruleErr := service.ListSecurityGroupRules(seed.ProjectID, app.SecurityGroupRuleFilter{
		AllProjects: true, GroupIDs: []string{group.ID},
	})
	policies := service.ListRBACPolicies(seed.ProjectID, app.RBACPolicyFilter{AllProjects: true, ObjectTypes: []string{"security_group"}})
	subnets := service.ListSubnets("third", app.SubnetListFilter{AllProjects: true})

	assert.Empty(t, ownPorts)
	assert.Len(t, allPorts, 2)
	assert.ElementsMatch(t, []string{router.Gateway.PortID, floatingIP.FloatingPortID},
		[]string{allPorts[0].ID, allPorts[1].ID})
	assert.Equal(t, []string{router.ID}, []string{routers[0].ID})
	assert.Equal(t, floatingIP.ID, floatingIPs[0].ID)
	require.NoError(t, groupErr)
	assert.Len(t, groups, 2)
	require.NoError(t, ruleErr)
	assert.Len(t, rules, 2)
	assert.Equal(t, []domain.RBACPolicy{policy}, policies)
	assert.Len(t, subnets, 1)
}
