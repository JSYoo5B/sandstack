package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/db/securitygroups_db.py#L165-L199
func TestSecurityGroupPagesPreserveDefaultScopeAndDetachedRules(t *testing.T) {
	next := 10
	service := app.New(domain.Network{ID: fixtureID(1), ProjectID: "owner"}, func() string {
		next++
		return fixtureID(next)
	})
	initial := listSecurityGroups(t, service, "owner", app.SecurityGroupFilter{})
	require.Len(t, initial, 1)
	defaultGroup := initial[0]
	first, err := service.CreateSecurityGroup("owner", "candidate", "first", true)
	require.NoError(t, err)
	excluded, err := service.CreateSecurityGroup("owner", "excluded", "", true)
	require.NoError(t, err)
	second, err := service.CreateSecurityGroup("owner", "candidate", "second", true)
	require.NoError(t, err)
	foreign, err := service.CreateSecurityGroup("foreign", "candidate", "", true)
	require.NoError(t, err)
	baseline := listSecurityGroups(t, service, "owner", app.SecurityGroupFilter{})
	require.Len(t, baseline, 4)
	assert.Equal(t, defaultGroup, baseline[3])
	var marker string
	for i, group := range baseline {
		page := listSecurityGroupsPage(t, service, "owner", app.SecurityGroupFilter{}, app.SecurityGroupPageOptions{
			PageOptions: app.PageOptions{Marker: marker, Limit: 1},
		})
		require.Len(t, page.Items, 1)
		assert.Equal(t, group, page.Items[0])
		assert.Equal(t, app.PageLinks{
			Next: true, Previous: true, NextMarker: group.ID, PreviousMarker: group.ID,
		}, page.PageLinks)
		if i > 0 {
			previous := listSecurityGroupsPage(t, service, "owner", app.SecurityGroupFilter{}, app.SecurityGroupPageOptions{
				PageOptions: app.PageOptions{Marker: group.ID, Limit: 1, Reverse: true},
			})
			assert.Equal(t, []domain.SecurityGroup{baseline[i-1]}, previous.Items)
		}
		marker = group.ID
	}
	filter := app.SecurityGroupFilter{Names: []string{"candidate"}}
	page := listSecurityGroupsPage(t, service, "owner", filter, app.SecurityGroupPageOptions{
		PageOptions: app.PageOptions{Marker: excluded.ID, Limit: 1},
	})
	assert.Equal(t, []domain.SecurityGroup{second}, page.Items)
	for _, reverse := range []bool{false, true} {
		options := app.SecurityGroupPageOptions{PageOptions: app.PageOptions{Limit: 1, Reverse: reverse}}
		start := listSecurityGroupsPage(t, service, "owner", filter, options)
		for _, absent := range []string{"missing", foreign.ID} {
			options.Marker = absent
			assert.Equal(t, start, listSecurityGroupsPage(t, service, "owner", filter, options))
		}
	}
	unpaged := listSecurityGroupsPage(t, service, "owner", filter, app.SecurityGroupPageOptions{
		PageOptions: app.PageOptions{Marker: "missing", Reverse: true},
	})
	assert.Equal(t, []domain.SecurityGroup{first, second}, unpaged.Items)
	assert.Zero(t, unpaged.PageLinks)
	require.Len(t, unpaged.Items, 2)
	require.Len(t, unpaged.Items[0].Rules, 2)
	unpaged.Items[0].Rules[0].Description = "caller mutation"
	unpaged.Items[0].Rules = nil
	stored, err := service.GetSecurityGroup("owner", first.ID)
	require.NoError(t, err)
	assert.Equal(t, first, stored)
	assert.Equal(t, baseline, listSecurityGroups(t, service, "owner", app.SecurityGroupFilter{}))
}
