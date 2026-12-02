package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestPortAddressSubstringsUseLikeWildcardsAndAllocatedAddresses(t *testing.T) {
	seed, service := newPortFixture()
	subnet, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.12.0.0/16"),
	})
	require.NoError(t, err)
	first, err := service.CreatePortWithFixedIP(seed.ProjectID, seed.ID, "first", false, &subnet.ID,
		netip.MustParseAddr("10.12.13.14"))
	require.NoError(t, err)
	second, err := service.CreatePortWithFixedIP(seed.ProjectID, seed.ID, "second", false, &subnet.ID,
		netip.MustParseAddr("10.12.3.14"))
	require.NoError(t, err)
	noSubnet := ""
	addressless, err := service.CreatePort(seed.ProjectID, seed.ID, "addressless", false, &noSubnet)
	require.NoError(t, err)
	require.False(t, addressless.FixedIP.IsValid())
	for _, test := range []struct {
		name     string
		patterns []string
		want     []domain.Port
	}{
		{"unrestricted", nil, []domain.Port{first, second, addressless}},
		{"empty matches allocated only", []string{""}, []domain.Port{first, second}},
		{"percent matches allocated only", []string{"%"}, []domain.Port{first, second}},
		{"literal dots", []string{"12.13"}, []domain.Port{first}},
		{"dots are not arbitrary characters", []string{"12x13"}, nil},
		{"underscore matches a dot", []string{"12_13"}, []domain.Port{first}},
		{"percent can consume zero bytes", []string{"12%.13"}, []domain.Port{first}},
		{"repeated percent", []string{"12%%.13"}, []domain.Port{first}},
		{"wildcard backtracking", []string{"1%1_._4"}, []domain.Port{first}},
		{"failed repeated segment", []string{"12%12.13"}, nil},
		{"alternative operands", []string{"missing", "12.13"}, []domain.Port{first}},
		{"literal space does not match", []string{" 12.13"}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			listed := service.ListPorts(seed.ProjectID, app.PortListFilter{FixedAddressSubstrings: test.patterns})

			assert.ElementsMatch(t, test.want, listed)
		})
	}
	assert.Empty(t, service.ListPorts(seed.ProjectID, app.PortListFilter{
		FixedAddressSubstrings: []string{"12.13"}, Names: []string{second.Name},
	}))
	assert.Empty(t, service.ListPorts("foreign", app.PortListFilter{FixedAddressSubstrings: []string{""}}))

	changedAddress := netip.MustParseAddr("10.12.13.15")
	changed, err := service.UpdatePort(seed.ProjectID, first.ID, app.PortUpdate{
		FixedIPs: &app.PortFixedIPUpdate{SubnetID: &subnet.ID, Address: changedAddress},
	})
	require.NoError(t, err)
	assert.Empty(t, service.ListPorts(seed.ProjectID, app.PortListFilter{FixedAddressSubstrings: []string{"13.14"}}))
	assert.Equal(t, []domain.Port{changed}, service.ListPorts(seed.ProjectID,
		app.PortListFilter{FixedAddressSubstrings: []string{"13.15"}}))
	_, err = service.UpdatePort(seed.ProjectID, first.ID, app.PortUpdate{FixedIPs: &app.PortFixedIPUpdate{}})
	require.NoError(t, err)
	assert.Empty(t, service.ListPorts(seed.ProjectID, app.PortListFilter{FixedAddressSubstrings: []string{"13.15"}}))
	replacement, err := service.CreatePortWithFixedIP(seed.ProjectID, seed.ID, "replacement", false, &subnet.ID, changedAddress)
	require.NoError(t, err)
	assert.Equal(t, []domain.Port{replacement}, service.ListPorts(seed.ProjectID,
		app.PortListFilter{FixedAddressSubstrings: []string{"13.15"}}))
}
