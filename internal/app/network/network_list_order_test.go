package network_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
func TestNetworkNamePagesKeepAscendingIDTiesInBothDirections(t *testing.T) {
	seed := domain.Network{ID: "00000000-0000-4000-8000-000000000003", Name: "beta", ProjectID: "owner"}
	ids := []string{
		"00000000-0000-4000-8000-000000000001",
		"00000000-0000-4000-8000-000000000004",
		"00000000-0000-4000-8000-000000000002",
		"00000000-0000-4000-8000-000000000005",
	}
	nextID := 100
	service := app.New(seed, func() string {
		if len(ids) == 0 {
			nextID++
			return fmt.Sprintf("00000000-0000-4000-8000-%012d", nextID)
		}
		id := ids[0]
		ids = ids[1:]
		return id
	})
	alpha, err := service.Create("owner", "alpha", false)
	require.NoError(t, err)
	beta, err := service.Create("owner", "beta", false)
	require.NoError(t, err)
	empty, err := service.Create("owner", "", false)
	require.NoError(t, err)
	foreign, err := service.Create("foreign", "alpha", false)
	require.NoError(t, err)

	for _, tc := range []struct {
		name  string
		order []app.SortKey
		want  []string
	}{
		{"ascending", []app.SortKey{{Field: "name"}}, []string{empty.ID, alpha.ID, seed.ID, beta.ID}},
		{"descending", []app.SortKey{{Field: "name", Descending: true}}, []string{seed.ID, beta.ID, alpha.ID, empty.ID}},
		{"default IDs", []app.SortKey(nil), []string{alpha.ID, empty.ID, seed.ID, beta.ID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var marker string
			for i, id := range tc.want {
				page, err := service.ListNetworksPage("owner", app.ListFilter{}, app.NetworkPageOptions{
					PageOptions: app.PageOptions{Marker: marker, Limit: 1, Sort: tc.order},
				})
				require.NoError(t, err)
				require.Len(t, page.Items, 1)
				assert.Equal(t, id, page.Items[0].ID)
				assert.Equal(t, app.PageLinks{
					Next: true, Previous: true, NextMarker: id, PreviousMarker: id,
				}, page.PageLinks)
				if i > 0 {
					previous, err := service.ListNetworksPage("owner", app.ListFilter{}, app.NetworkPageOptions{
						PageOptions: app.PageOptions{Marker: id, Limit: 1, Reverse: true, Sort: tc.order},
					})
					require.NoError(t, err)
					require.Len(t, previous.Items, 1)
					assert.Equal(t, tc.want[i-1], previous.Items[0].ID)
				}
				marker = id
			}
		})
	}

	page, err := service.ListNetworksPage("owner", app.ListFilter{Names: []string{"beta"}}, app.NetworkPageOptions{
		PageOptions: app.PageOptions{Marker: alpha.ID, Limit: 1, Sort: []app.SortKey{{Field: "name"}}},
	})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, seed.ID, page.Items[0].ID)
	_, err = service.ListNetworksPage("owner", app.ListFilter{}, app.NetworkPageOptions{
		PageOptions: app.PageOptions{Marker: foreign.ID, Limit: 1, Sort: []app.SortKey{{Field: "name"}}},
	})
	assert.ErrorIs(t, err, app.ErrNetworkNotFound)
	unpaged, err := service.ListNetworksPage("owner", app.ListFilter{}, app.NetworkPageOptions{
		PageOptions: app.PageOptions{Marker: "missing", Reverse: true, Sort: []app.SortKey{{Field: "name"}}},
	})
	require.NoError(t, err)
	assert.Len(t, unpaged.Items, 4)

	name := "aardvark"
	_, err = service.Update("owner", beta.ID, app.NetworkUpdate{Name: &name})
	require.NoError(t, err)
	page, err = service.ListNetworksPage("owner", app.ListFilter{}, app.NetworkPageOptions{
		PageOptions: app.PageOptions{Limit: 2, Sort: []app.SortKey{{Field: "name"}}},
	})
	require.NoError(t, err)
	require.Len(t, page.Items, 2)
	assert.Equal(t, []string{empty.ID, beta.ID}, []string{page.Items[0].ID, page.Items[1].ID})
}
