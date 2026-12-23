package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
func TestRouterNameSortingPreservesIDTiesAndScopedMarkerValidation(t *testing.T) {
	ids := []int{9, 3, 7, 5, 11}
	service := app.New(domain.Network{ID: fixtureID(1), ProjectID: "owner"}, func() string {
		id := ids[0]
		ids = ids[1:]
		return fixtureID(id)
	})
	routers := make([]domain.Router, 0, 4)
	for _, name := range []string{"beta", "alpha", "beta", ""} {
		router, err := service.CreateRouter("owner", name, "", true)
		require.NoError(t, err)
		routers = append(routers, router)
	}
	foreign, err := service.CreateRouter("foreign", "alpha", "", true)
	require.NoError(t, err)

	for _, tc := range []struct {
		name  string
		order []app.SortKey
		want  []domain.Router
	}{
		{"ascending", []app.SortKey{{Field: "name"}}, []domain.Router{routers[3], routers[1], routers[2], routers[0]}},
		{"descending", []app.SortKey{{Field: "name", Descending: true}}, []domain.Router{routers[2], routers[0], routers[1], routers[3]}},
		{"default IDs", []app.SortKey(nil), []domain.Router{routers[1], routers[3], routers[2], routers[0]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var marker string
			for i, want := range tc.want {
				options := app.RouterPageOptions{
					PageOptions: app.PageOptions{Marker: marker, Limit: 1, Sort: tc.order},
				}
				page, err := service.ListRoutersPage("owner", app.RouterListFilter{}, options)
				require.NoError(t, err)
				require.Len(t, page.Items, 1)
				assert.Equal(t, want, page.Items[0])
				assert.Equal(t, app.PageLinks{
					Next: true, Previous: true, NextMarker: want.ID, PreviousMarker: want.ID,
				}, page.PageLinks)
				if i > 0 {
					options.Marker = want.ID
					options.Reverse = true
					previous, err := service.ListRoutersPage("owner", app.RouterListFilter{}, options)
					require.NoError(t, err)
					require.Len(t, previous.Items, 1)
					assert.Equal(t, tc.want[i-1], previous.Items[0])
				}
				marker = want.ID
			}
		})
	}

	options := app.RouterPageOptions{
		PageOptions: app.PageOptions{Marker: routers[1].ID, Limit: 1, Sort: []app.SortKey{{Field: "name"}}},
	}
	page, err := service.ListRoutersPage("owner", app.RouterListFilter{Names: []string{"beta"}}, options)
	require.NoError(t, err)
	assert.Equal(t, []domain.Router{routers[2]}, page.Items)
	for _, marker := range []string{"missing", foreign.ID} {
		options.Marker = marker
		_, err = service.ListRoutersPage("owner", app.RouterListFilter{}, options)
		assert.ErrorIs(t, err, app.ErrRouterNotFound)
	}
	name := "aardvark"
	renamed, err := service.UpdateRouter("owner", routers[0].ID, app.RouterUpdate{Name: &name})
	require.NoError(t, err)
	options.Marker = "missing"
	options.Limit = 0
	options.Reverse = true
	unpaged, err := service.ListRoutersPage("owner", app.RouterListFilter{}, options)
	require.NoError(t, err)
	assert.Equal(t, []domain.Router{routers[2], routers[1], renamed, routers[3]}, unpaged.Items)
	options.Marker = ""
	options.Limit = 2
	options.Reverse = false
	page, err = service.ListRoutersPage("owner", app.RouterListFilter{}, options)
	require.NoError(t, err)
	assert.Equal(t, []domain.Router{routers[3], renamed}, page.Items)
}
