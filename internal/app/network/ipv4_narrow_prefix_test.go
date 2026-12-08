package network_test

import (
	"net/netip"
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func narrowSubnet(t *testing.T, service *app.Service, cidr string) domain.Subnet {
	t.Helper()
	noGateway := netip.Addr{}
	subnet, err := service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{
		CIDR: netip.MustParsePrefix(cidr), Gateway: &noGateway,
	})
	require.NoError(t, err)
	return subnet
}

func assertExhaustedNetwork(t *testing.T, err error, networkID string) {
	t.Helper()
	require.ErrorIs(t, err, app.ErrPortIPExhausted)
	var exhausted *app.PortIPExhaustedError
	require.ErrorAs(t, err, &exhausted)
	assert.Equal(t, networkID, exhausted.NetworkID)
}

// Auto pools include both /31 endpoints and the sole /32 host. Explicit address
// validation follows the separate check_subnet_ip network/broadcast rules.
// https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/ipam/utils.py#L20-L78
func TestIPv4NarrowPrefixAutomaticCapacityAndReuse(t *testing.T) {
	for _, test := range []struct {
		cidr      string
		addresses []string
	}{
		{"10.42.0.0/31", []string{"10.42.0.0", "10.42.0.1"}},
		{"10.42.0.9/32", []string{"10.42.0.9"}},
		{"255.255.255.255/32", []string{"255.255.255.255"}},
	} {
		t.Run(test.cidr, func(t *testing.T) {
			service, generated := newNetworkQuotaFixture()
			subnet := narrowSubnet(t, service, test.cidr)
			require.Len(t, subnet.AllocationPools, 1)
			assert.Equal(t, netip.MustParseAddr(test.addresses[0]), subnet.AllocationPools[0].Start)
			assert.Equal(t, netip.MustParseAddr(test.addresses[len(test.addresses)-1]), subnet.AllocationPools[0].End)
			var first domain.Port
			for index, address := range test.addresses {
				created, err := service.CreatePort("owner", fixtureID(1000), "automatic", false, nil)
				require.NoError(t, err)
				assert.Equal(t, netip.MustParseAddr(address), created.FixedIP)
				if index == 0 {
					first = created
				}
			}
			beforeIDs := *generated
			_, err := service.CreatePort("owner", fixtureID(1000), "exhausted", false, nil)
			assertExhaustedNetwork(t, err, fixtureID(1000))
			assert.Equal(t, beforeIDs, *generated)

			require.NoError(t, service.DeletePort("owner", first.ID))
			reused, err := service.CreatePort("owner", fixtureID(1000), "reused", false, nil)
			require.NoError(t, err)
			assert.Equal(t, first.FixedIP, reused.FixedIP)
		})
	}
}

func TestIPv4NarrowPrefixExplicitEndpointAsymmetry(t *testing.T) {
	for _, cidr := range []string{"10.42.0.0/31", "10.42.0.9/32"} {
		t.Run(cidr, func(t *testing.T) {
			service, _ := newNetworkQuotaFixture()
			subnet := narrowSubnet(t, service, cidr)
			lower := subnet.CIDR.Addr()
			_, err := service.CreatePortWithFixedIP("owner", fixtureID(1000), "lower", false, &subnet.ID, lower)
			require.ErrorIs(t, err, app.ErrPortInvalidIPForSubnet)
			var invalidSubnet *app.PortInvalidIPForSubnetError
			require.ErrorAs(t, err, &invalidSubnet)
			assert.Equal(t, lower, invalidSubnet.Address)
			_, err = service.CreatePortWithFixedIP("owner", fixtureID(1000), "lower", false, nil, lower)
			require.ErrorIs(t, err, app.ErrPortInvalidIPForNetwork)
			var invalidNetwork *app.PortInvalidIPForNetworkError
			require.ErrorAs(t, err, &invalidNetwork)
			assert.Equal(t, lower, invalidNetwork.Address)
			if subnet.CIDR.Bits() == 31 {
				upper := lower.Next()
				port, err := service.CreatePortWithFixedIP("owner", fixtureID(1000), "upper", false, &subnet.ID, upper)
				require.NoError(t, err)
				assert.Equal(t, upper, port.FixedIP)
			}
		})
	}
}

func TestIPv4NarrowPrefixExplicitPoolRawBounds(t *testing.T) {
	for _, cidr := range []string{"10.42.0.0/31", "10.42.0.9/32"} {
		t.Run(cidr, func(t *testing.T) {
			service, _ := newNetworkQuotaFixture()
			prefix := netip.MustParsePrefix(cidr)
			first, last := prefix.Addr(), prefix.Addr()
			if prefix.Bits() == 31 {
				last = last.Next()
			}
			noGateway := netip.Addr{}
			subnet, err := service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{
				CIDR: prefix, Gateway: &noGateway,
				AllocationPools: []domain.AllocationPool{{Start: first, End: last}},
			})
			require.NoError(t, err)
			before := subnet
			_, err = service.UpdateSubnet("owner", subnet.ID, app.SubnetUpdate{
				AllocationPools: []domain.AllocationPool{{Start: first.Prev(), End: last}},
			})
			assert.ErrorIs(t, err, app.ErrSubnetAllocationPoolBounds)
			after, err := service.GetSubnet("owner", subnet.ID)
			require.NoError(t, err)
			assert.Equal(t, before, after)
		})
	}
}

// Gateway endpoint checks use raw first/last, including /31 and /32. An omitted
// /31 gateway is generated then rejected by IPAM; explicit endpoints fail earlier.
// https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/ipam/requests.py#L131-L148
func TestIPv4NarrowPrefixGatewayModes(t *testing.T) {
	for _, test := range []struct {
		cidr, gateway          string
		omitted, ipam, invalid bool
	}{
		{cidr: "10.42.0.0/31", omitted: true, ipam: true},
		{cidr: "10.42.0.0/31", gateway: "10.42.0.0", invalid: true},
		{cidr: "10.42.0.0/31", gateway: "10.42.0.1", invalid: true},
		{cidr: "10.42.0.0/31", gateway: "192.0.2.1"},
		{cidr: "10.42.0.9/32", omitted: true},
		{cidr: "10.42.0.9/32", gateway: "10.42.0.9", invalid: true},
		{cidr: "10.42.0.9/32", gateway: "192.0.2.1"},
	} {
		t.Run(test.cidr+"/"+test.gateway, func(t *testing.T) {
			service, generated := newNetworkQuotaFixture()
			request := app.SubnetCreate{CIDR: netip.MustParsePrefix(test.cidr)}
			if !test.omitted {
				gateway := netip.MustParseAddr(test.gateway)
				request.Gateway = &gateway
			}
			subnet, err := service.CreateSubnet("owner", fixtureID(1000), request)
			switch {
			case test.ipam:
				var conflict *app.SubnetGatewayIPAMError
				require.ErrorAs(t, err, &conflict)
				assert.Equal(t, request.CIDR, conflict.CIDR)
				assert.Equal(t, request.CIDR.Addr().Next(), conflict.Gateway)
				assert.Zero(t, *generated)
			case test.invalid:
				var invalid *app.SubnetGatewayError
				require.ErrorAs(t, err, &invalid)
				assert.ErrorIs(t, err, app.ErrSubnetGateway)
				assert.Equal(t, *request.Gateway, invalid.Gateway)
				assert.Zero(t, *generated)
			default:
				require.NoError(t, err)
				if test.omitted {
					assert.Equal(t, request.CIDR.Addr().Next(), subnet.Gateway)
				} else {
					assert.Equal(t, *request.Gateway, subnet.Gateway)
				}
			}
		})
	}
}

func TestIPv4NarrowPrefixDHCPAndGatewayUpdateFailuresAreAtomic(t *testing.T) {
	for _, cidr := range []string{"10.42.0.0/31", "10.42.0.9/32"} {
		t.Run(cidr, func(t *testing.T) {
			service, generated := newNetworkQuotaFixture()
			noGateway := netip.Addr{}
			_, err := service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{
				CIDR: netip.MustParsePrefix(cidr), Gateway: &noGateway, EnableDHCP: true,
			})
			assert.ErrorIs(t, err, app.ErrSubnetDHCPIncompatible)
			assert.Zero(t, *generated)
			subnet := narrowSubnet(t, service, cidr)
			beforeNetwork, err := service.Get("owner", fixtureID(1000))
			require.NoError(t, err)
			name, enable := "must-not-apply", true
			_, err = service.UpdateSubnet("owner", subnet.ID, app.SubnetUpdate{Name: &name, EnableDHCP: &enable})
			assert.ErrorIs(t, err, app.ErrSubnetDHCPIncompatible)
			endpoint := subnet.CIDR.Addr()
			_, err = service.UpdateSubnet("owner", subnet.ID, app.SubnetUpdate{Name: &name, Gateway: &endpoint})
			var gatewayErr *app.SubnetGatewayError
			require.ErrorAs(t, err, &gatewayErr)
			after, err := service.GetSubnet("owner", subnet.ID)
			require.NoError(t, err)
			assert.Equal(t, subnet, after)
			afterNetwork, err := service.Get("owner", fixtureID(1000))
			require.NoError(t, err)
			assert.Equal(t, beforeNetwork, afterNetwork)
		})
	}
}

func TestIPv4ExhaustionContextAcrossUpdateRouterAndFloatingIP(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	subnet := narrowSubnet(t, service, "10.42.0.9/32")
	_, err := service.CreatePort("owner", fixtureID(1000), "full", false, nil)
	require.NoError(t, err)
	noSubnet := ""
	addressless, err := service.CreatePort("owner", fixtureID(1000), "addressless", false, &noSubnet)
	require.NoError(t, err)
	_, err = service.UpdatePort("owner", addressless.ID, app.PortUpdate{
		FixedIPs: &app.PortFixedIPUpdate{SubnetID: &subnet.ID},
	})
	assertExhaustedNetwork(t, err, fixtureID(1000))
	unchanged, err := service.GetPort("owner", addressless.ID)
	require.NoError(t, err)
	assert.Equal(t, addressless, unchanged)

	seed, external, _, externalService := newExternalNetworkFixture("203.0.113.0/30")
	floating, err := externalService.CreateFloatingIP(seed.ProjectID, app.FloatingIPCreate{NetworkID: external.ID})
	require.NoError(t, err)
	_, err = externalService.CreateFloatingIP(seed.ProjectID, app.FloatingIPCreate{NetworkID: external.ID})
	assertExhaustedNetwork(t, err, external.ID)
	_, err = externalService.CreateRouterWithGateway(seed.ProjectID, "full", "", true,
		app.RouterGatewayUpdate{NetworkID: external.ID})
	assertExhaustedNetwork(t, err, external.ID)
	require.NoError(t, externalService.DeleteFloatingIP(seed.ProjectID, floating.ID))
	router, err := externalService.CreateRouterWithGateway(seed.ProjectID, "recovered", "", true,
		app.RouterGatewayUpdate{NetworkID: external.ID})
	require.NoError(t, err)
	require.NotNil(t, router.Gateway)
}

func TestIPv4InvalidFloatingAddressPreservesCategoryAndContext(t *testing.T) {
	seed, external, subnet, service := newExternalNetworkFixture("203.0.113.0/29")
	lower := subnet.CIDR.Addr()
	_, err := service.CreateFloatingIP(seed.ProjectID, app.FloatingIPCreate{
		NetworkID: external.ID, FloatingAddress: lower,
	})
	require.ErrorIs(t, err, app.ErrPortInvalidIPForNetwork)
	var invalidNetwork *app.PortInvalidIPForNetworkError
	require.ErrorAs(t, err, &invalidNetwork)
	assert.Equal(t, lower, invalidNetwork.Address)

	_, err = service.CreateFloatingIP(seed.ProjectID, app.FloatingIPCreate{
		NetworkID: external.ID, SubnetID: subnet.ID, FloatingAddress: lower,
	})
	require.ErrorIs(t, err, app.ErrFloatingIPInvalidIPForSubnet)
	var invalidSubnet *app.FloatingIPInvalidIPForSubnetError
	require.ErrorAs(t, err, &invalidSubnet)
	assert.Equal(t, lower, invalidSubnet.Address)
	assert.Zero(t, service.QuotaDetails(seed.ProjectID).Used.FloatingIP)
	assert.Zero(t, service.QuotaDetails("").Used.Port)
}

// The native default gateway computes network+1; netaddr raises IndexError at
// the maximum IPv4 address. Explicit null bypasses that computation.
func TestIPv4MaximumPrefixOmittedGatewayOverflowIsAtomic(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	before, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)

	_, err = service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{
		CIDR: netip.MustParsePrefix("255.255.255.255/32"),
	})
	assert.ErrorIs(t, err, app.ErrSubnetGatewayOverflow)
	assert.Zero(t, *generated)
	assert.Zero(t, service.QuotaDetails("owner").Used.Subnet)
	after, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	assert.Equal(t, before, after)

	subnet := narrowSubnet(t, service, "255.255.255.255/32")
	assert.False(t, subnet.Gateway.IsValid())
	port, err := service.CreatePort("owner", fixtureID(1000), "null-gateway", false, nil)
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("255.255.255.255"), port.FixedIP)
}
