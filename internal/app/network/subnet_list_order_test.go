package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// https://github.com/openstack/neutron/blob/67bc7d90880916d27afca40ac976fd6435888fdf/neutron/api/api_common.py#L375-L381
func TestSubnetNameSortingUsesCurrentTupleForPagesAndRenames(t *testing.T) {
	seed := domain.Network{ID: fixtureID(1), ProjectID: "owner"}
	ids := []int{9, 3, 7, 5}
	next := 100
	service := app.New(seed, func() string {
		if len(ids) > 0 {
			id := ids[0]
			ids = ids[1:]
			return fixtureID(id)
		}
		next++
		return fixtureID(next)
	})
	subnets := make([]domain.Subnet, 0, 4)
	for i, name := range []string{"beta", "alpha", "beta", ""} {
		address := netip.AddrFrom4([4]byte{10, byte(i + 1), 0, 0})
		subnet, err := service.CreateSubnet("owner", seed.ID, app.SubnetCreate{
			Name: name, CIDR: netip.PrefixFrom(address, 24),
		})
		require.NoError(t, err)
		subnets = append(subnets, subnet)
	}
	for _, tc := range []struct {
		name  string
		order []app.SortKey
		want  []domain.Subnet
	}{
		{"ascending", []app.SortKey{{Field: "name"}}, []domain.Subnet{subnets[3], subnets[1], subnets[2], subnets[0]}},
		{"descending", []app.SortKey{{Field: "name", Descending: true}}, []domain.Subnet{subnets[2], subnets[0], subnets[1], subnets[3]}},
		{"default IDs", []app.SortKey(nil), []domain.Subnet{subnets[1], subnets[3], subnets[2], subnets[0]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var marker string
			for i, want := range tc.want {
				options := app.SubnetPageOptions{
					PageOptions: app.PageOptions{Marker: marker, Limit: 1, Sort: tc.order},
				}
				page := service.ListSubnetsPage("owner", app.SubnetListFilter{}, options)
				require.Len(t, page.Items, 1)
				assert.Equal(t, want, page.Items[0])
				assert.Equal(t, app.PageLinks{
					Next: true, Previous: true, NextMarker: want.ID, PreviousMarker: want.ID,
				}, page.PageLinks)
				if i > 0 {
					options.Marker = want.ID
					options.Reverse = true
					previous := service.ListSubnetsPage("owner", app.SubnetListFilter{}, options)
					require.Len(t, previous.Items, 1)
					assert.Equal(t, tc.want[i-1], previous.Items[0])
				}
				marker = want.ID
			}
		})
	}

	options := app.SubnetPageOptions{
		PageOptions: app.PageOptions{Marker: subnets[1].ID, Limit: 1, Sort: []app.SortKey{{Field: "name"}}},
	}
	page := service.ListSubnetsPage("owner", app.SubnetListFilter{Names: []string{"beta"}}, options)
	require.Len(t, page.Items, 1)
	assert.Equal(t, subnets[2], page.Items[0])
	name := "aardvark"
	renamed, err := service.UpdateSubnet("owner", subnets[0].ID, app.SubnetUpdate{Name: &name})
	require.NoError(t, err)
	options.Marker = ""
	options.Limit = 2
	page = service.ListSubnetsPage("owner", app.SubnetListFilter{}, options)
	require.Len(t, page.Items, 2)
	assert.Equal(t, []domain.Subnet{subnets[3], renamed}, page.Items)
	page.Items[1].AllocationPools[0].Start = netip.MustParseAddr("192.0.2.1")
	current, err := service.GetSubnet("owner", renamed.ID)
	require.NoError(t, err)
	assert.Equal(t, renamed, current)

	foreignNetwork, err := service.Create("foreign", "private", false)
	require.NoError(t, err)
	foreignSubnet, err := service.CreateSubnet("foreign", foreignNetwork.ID, app.SubnetCreate{
		Name: "alpha", CIDR: netip.MustParsePrefix("192.0.2.0/24"),
	})
	require.NoError(t, err)
	for _, reverse := range []bool{false, true} {
		options.Reverse = reverse
		options.Marker = ""
		baseline := service.ListSubnetsPage("owner", app.SubnetListFilter{}, options)
		for _, marker := range []string{"missing", foreignSubnet.ID} {
			options.Marker = marker
			assert.Equal(t, baseline, service.ListSubnetsPage("owner", app.SubnetListFilter{}, options))
		}
	}
	options.Limit = 0
	options.Marker = "missing"
	options.Reverse = true
	unpaged := service.ListSubnetsPage("owner", app.SubnetListFilter{}, options)
	assert.Equal(t, []domain.Subnet{subnets[2], subnets[1], renamed, subnets[3]}, unpaged.Items)
}
