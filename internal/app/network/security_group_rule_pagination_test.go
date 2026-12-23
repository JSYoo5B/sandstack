package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// Rule collection paging uses admin context before response policy filtering.
// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/securitygroups_db.py#L1045-L1083
func TestSecurityGroupRulePagesUseGlobalAnchorsAndScopedSnapshots(t *testing.T) {
	next := 10
	service := app.New(domain.Network{ID: fixtureID(1), ProjectID: "owner"}, func() string {
		next++
		return fixtureID(next)
	})
	group, err := service.CreateSecurityGroup("owner", "selected", "", true)
	require.NoError(t, err)
	foreignGroup, err := service.CreateSecurityGroup("foreign", "private", "", true)
	require.NoError(t, err)
	port := 22
	rule := domain.SecurityGroupRule{
		Direction: "ingress", EtherType: "IPv4", Protocol: "tcp", PortRangeMin: &port, PortRangeMax: &port,
	}
	first, err := service.CreateSecurityGroupRule("owner", group.ID, rule)
	require.NoError(t, err)
	foreign, err := service.CreateSecurityGroupRule("foreign", foreignGroup.ID, rule)
	require.NoError(t, err)
	port = 443
	second, err := service.CreateSecurityGroupRule("owner", group.ID, rule)
	require.NoError(t, err)
	require.Less(t, first.Rule.ID, foreign.Rule.ID)
	require.Less(t, foreign.Rule.ID, second.Rule.ID)
	filter := app.SecurityGroupRuleFilter{GroupIDs: []string{group.ID}, Protocols: []string{"tcp"}}
	baseline := listSecurityGroupRules(t, service, "owner", filter)
	assert.Equal(t, []app.SecurityGroupRuleDetail{first, second}, baseline)

	page := listSecurityGroupRulesPage(t, service, "owner", filter, app.PageOptions{Limit: 1})
	assert.Equal(t, []app.SecurityGroupRuleDetail{first}, page.Items)
	assert.Equal(t, app.PageLinks{
		Next: true, Previous: true, NextMarker: first.Rule.ID, PreviousMarker: first.Rule.ID,
	}, page.PageLinks)
	page = listSecurityGroupRulesPage(t, service, "owner", filter, app.PageOptions{Marker: first.Rule.ID, Limit: 1})
	assert.Equal(t, []app.SecurityGroupRuleDetail{second}, page.Items)
	assert.Equal(t, app.PageLinks{
		Next: true, Previous: true, NextMarker: second.Rule.ID, PreviousMarker: second.Rule.ID,
	}, page.PageLinks)
	for _, tc := range []struct {
		reverse bool
		want    app.SecurityGroupRuleDetail
	}{
		{false, second}, {true, first},
	} {
		page = listSecurityGroupRulesPage(t, service, "owner", filter, app.PageOptions{
			Marker: foreign.Rule.ID, Limit: 1, Reverse: tc.reverse,
		})
		assert.Equal(t, []app.SecurityGroupRuleDetail{tc.want}, page.Items)
		missing := listSecurityGroupRulesPage(t, service, "owner", filter, app.PageOptions{
			Marker: "missing", Limit: 1, Reverse: tc.reverse,
		})
		withoutMarker := listSecurityGroupRulesPage(t, service, "owner", filter, app.PageOptions{Limit: 1, Reverse: tc.reverse})
		assert.Equal(t, withoutMarker, missing)
	}
	unpaged := listSecurityGroupRulesPage(t, service, "owner", filter, app.PageOptions{
		Marker: second.Rule.ID, Reverse: true,
	})
	require.Len(t, unpaged.Items, 2)
	assert.Equal(t, []app.SecurityGroupRuleDetail{baseline[1], baseline[0]}, unpaged.Items)
	require.NotNil(t, unpaged.Items[0].Rule.PortRangeMin)
	require.NotNil(t, unpaged.Items[0].Rule.PortRangeMax)
	*unpaged.Items[0].Rule.PortRangeMin = 1
	*unpaged.Items[0].Rule.PortRangeMax = 2
	current, err := service.GetSecurityGroupRule("owner", first.Rule.ID)
	require.NoError(t, err)
	assert.Equal(t, first, current)
	assert.False(t, current.BelongsToDefault)
	defaults := listSecurityGroups(t, service, "owner", app.SecurityGroupFilter{Names: []string{"default"}})
	require.Len(t, defaults, 1)
	defaultPage := listSecurityGroupRulesPage(t, service, "owner", app.SecurityGroupRuleFilter{
		GroupIDs: []string{defaults[0].ID},
	}, app.PageOptions{Limit: 1})
	require.Len(t, defaultPage.Items, 1)
	assert.True(t, defaultPage.Items[0].BelongsToDefault)
	require.NoError(t, service.DeleteSecurityGroupRule("owner", first.Rule.ID))
	assert.Equal(t, []app.SecurityGroupRuleDetail{second}, listSecurityGroupRules(t, service, "owner", filter))
	remaining, err := service.GetSecurityGroup("owner", group.ID)
	require.NoError(t, err)
	assert.Len(t, remaining.Rules, 3)
}
