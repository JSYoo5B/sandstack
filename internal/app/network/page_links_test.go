package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// https://github.com/openstack/neutron/blob/d1f42cc3c03afe83c7b58c7630abb2a3af1c682a/neutron/api/api_common.py#L262-L276
func TestNetworkPagesLinkLikeNeutronPaginationHelper(t *testing.T) {
	next := 10
	service := app.New(domain.Network{ID: fixtureID(1), ProjectID: "owner"}, func() string {
		next++
		return fixtureID(next)
	})
	second, err := service.Create("owner", "second", false)
	require.NoError(t, err)
	third, err := service.Create("owner", "third", false)
	require.NoError(t, err)
	first := fixtureID(1)

	for _, tc := range []struct {
		name    string
		options app.PageOptions
		items   []string
		links   app.PageLinks
	}{
		{
			name:    "full first page",
			options: app.PageOptions{Limit: 2},
			items:   []string{first, second.ID},
			links:   app.PageLinks{Next: true, Previous: true, NextMarker: second.ID, PreviousMarker: first},
		},
		{
			name:    "short forward page",
			options: app.PageOptions{Marker: second.ID, Limit: 2},
			items:   []string{third.ID},
			links:   app.PageLinks{Previous: true, NextMarker: third.ID, PreviousMarker: third.ID},
		},
		{
			name:    "empty forward page",
			options: app.PageOptions{Marker: third.ID, Limit: 2},
			items:   []string{},
			links:   app.PageLinks{Previous: true},
		},
		{
			name:    "short reverse page",
			options: app.PageOptions{Marker: second.ID, Limit: 2, Reverse: true},
			items:   []string{first},
			links:   app.PageLinks{Next: true, NextMarker: first, PreviousMarker: first},
		},
		{
			name:    "full reverse page",
			options: app.PageOptions{Limit: 2, Reverse: true},
			items:   []string{second.ID, third.ID},
			links:   app.PageLinks{Next: true, Previous: true, NextMarker: third.ID, PreviousMarker: second.ID},
		},
		{
			name:    "unlimited list",
			options: app.PageOptions{Reverse: true},
			items:   []string{first, second.ID, third.ID},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, err := service.ListNetworksPage("owner", app.ListFilter{}, app.NetworkPageOptions{
				PageOptions: tc.options,
			})
			require.NoError(t, err)

			ids := []string{}
			for _, network := range page.Items {
				ids = append(ids, network.ID)
			}
			assert.Equal(t, tc.items, ids)
			assert.Equal(t, tc.links, page.PageLinks)
		})
	}
}
