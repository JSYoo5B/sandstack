package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
func TestSecurityGroupNamePagesUseAscendingIDTiesAndCurrentMarkerNames(t *testing.T) {
	next := 10
	service := app.New(domain.Network{ID: fixtureID(1), ProjectID: "owner"}, func() string {
		next++
		return fixtureID(next)
	})
	groups := make([]domain.SecurityGroup, 0, 4)
	for _, name := range []string{"beta", "alpha", "beta", ""} {
		group, err := service.CreateSecurityGroup("owner", name, "candidate", true)
		require.NoError(t, err)
		groups = append(groups, group)
	}
	foreign, err := service.CreateSecurityGroup("foreign", "alpha", "candidate", true)
	require.NoError(t, err)
	filter := app.SecurityGroupFilter{Descriptions: []string{"candidate"}}
	for _, tc := range []struct {
		name  string
		order app.SecurityGroupListOrder
		want  []domain.SecurityGroup
	}{
		{"ascending", app.SecurityGroupOrderNameAscending, []domain.SecurityGroup{groups[3], groups[1], groups[0], groups[2]}},
		{"descending", app.SecurityGroupOrderNameDescending, []domain.SecurityGroup{groups[0], groups[2], groups[1], groups[3]}},
		{"default IDs", app.SecurityGroupOrderID, groups},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var marker string
			for i, group := range tc.want {
				options := app.SecurityGroupPageOptions{
					PageOptions: app.PageOptions{Marker: marker, Limit: 1}, Order: tc.order,
				}
				page := listSecurityGroupsPage(t, service, "owner", filter, options)
				require.Len(t, page.Items, 1)
				assert.Equal(t, group, page.Items[0])
				assert.Equal(t, app.PageLinks{
					Next: true, Previous: true, NextMarker: group.ID, PreviousMarker: group.ID,
				}, page.PageLinks)
				if i > 0 {
					options.Marker = group.ID
					options.Reverse = true
					previous := listSecurityGroupsPage(t, service, "owner", filter, options)
					assert.Equal(t, []domain.SecurityGroup{tc.want[i-1]}, previous.Items)
				}
				marker = group.ID
			}
		})
	}
	options := app.SecurityGroupPageOptions{
		PageOptions: app.PageOptions{Marker: groups[1].ID, Limit: 1}, Order: app.SecurityGroupOrderNameAscending,
	}
	page := listSecurityGroupsPage(t, service, "owner", app.SecurityGroupFilter{Names: []string{"beta"}}, options)
	assert.Equal(t, []domain.SecurityGroup{groups[0]}, page.Items)
	name := "aardvark"
	renamed, err := service.UpdateSecurityGroup("owner", groups[2].ID, app.SecurityGroupUpdate{Name: &name})
	require.NoError(t, err)
	options.Marker = ""
	options.Limit = 2
	page = listSecurityGroupsPage(t, service, "owner", filter, options)
	assert.Equal(t, []domain.SecurityGroup{groups[3], renamed}, page.Items)
	for _, reverse := range []bool{false, true} {
		options.Reverse = reverse
		options.Marker = ""
		baseline := listSecurityGroupsPage(t, service, "owner", filter, options)
		for _, absent := range []string{"missing", foreign.ID} {
			options.Marker = absent
			assert.Equal(t, baseline, listSecurityGroupsPage(t, service, "owner", filter, options))
		}
	}
	defaults := listSecurityGroups(t, service, "owner", app.SecurityGroupFilter{Names: []string{"default"}})
	require.Len(t, defaults, 1)
	assert.Len(t, defaults[0].Rules, 4)
}
