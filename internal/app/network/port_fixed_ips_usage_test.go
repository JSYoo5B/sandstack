package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func addSecondFixedIP(t *testing.T, service *app.Service, port domain.Port, subnetID string) domain.Port {
	t.Helper()
	updated, err := service.UpdatePort(port.ProjectID, port.ID, app.PortUpdate{
		FixedIPs: &[]app.FixedIPRequest{{Address: port.FixedIP}, {SubnetID: subnetID}},
	})
	require.NoError(t, err)
	require.Len(t, updated.FixedIPs(), 2)
	return updated
}

func TestFloatingIPOnPortWithSeveralIPv4AddressesNeedsFixedIP(t *testing.T) {
	f := newFloatingIPFixture(t, "203.0.113.0/29")
	port := addSecondFixedIP(t, f.service, f.port, f.subnet.ID)
	secondary := port.FixedIPs()[1].Address

	_, err := f.service.CreateFloatingIP(f.seed.ProjectID, app.FloatingIPCreate{
		NetworkID: f.external.ID, PortID: port.ID,
	})
	var multiple *app.FloatingIPPortMultipleIPv4Error
	require.ErrorAs(t, err, &multiple)
	assert.Equal(t, port.ID, multiple.PortID)
	assert.Empty(t, f.service.ListFloatingIPs(f.seed.ProjectID, app.FloatingIPListFilter{}))

	created, err := f.service.CreateFloatingIP(f.seed.ProjectID, app.FloatingIPCreate{
		NetworkID: f.external.ID, PortID: port.ID, FixedIP: secondary,
	})
	require.NoError(t, err)
	assert.Equal(t, secondary, created.FixedIP)
	assert.Equal(t, f.router.ID, created.RouterID)

	_, err = f.service.UpdatePort(f.seed.ProjectID, port.ID, app.PortUpdate{
		FixedIPs: &[]app.FixedIPRequest{{Address: port.FixedIP}},
	})
	assert.ErrorAs(t, err, new(app.PortFloatingFixedIPError))
	kept, err := f.service.UpdatePort(f.seed.ProjectID, port.ID, app.PortUpdate{
		FixedIPs: &[]app.FixedIPRequest{{Address: secondary}},
	})
	require.NoError(t, err)
	assert.Equal(t, []domain.FixedIP{{SubnetID: f.subnet.ID, Address: secondary}}, kept.FixedIPs())
}

func TestRouterInterfaceByPortRejectsSeveralFixedIPs(t *testing.T) {
	seed, service := newPortFixture()
	first, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.0.2.0/24"),
	})
	require.NoError(t, err)
	second, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.0.3.0/24"),
	})
	require.NoError(t, err)
	router, err := service.CreateRouter(seed.ProjectID, "edge", "", true)
	require.NoError(t, err)
	created, err := service.CreatePort(seed.ProjectID, seed.ID, "two subnets", false, &first.ID)
	require.NoError(t, err)
	twoSubnets := addSecondFixedIP(t, service, created, second.ID)
	created, err = service.CreatePort(seed.ProjectID, seed.ID, "one subnet", false, &first.ID)
	require.NoError(t, err)
	oneSubnet := addSecondFixedIP(t, service, created, first.ID)

	for _, port := range []domain.Port{twoSubnets, oneSubnet} {
		_, err = service.AddRouterInterfaceByPort(seed.ProjectID, router.ID, port.ID)

		assert.ErrorIs(t, err, app.ErrRouterPortMultipleIPv4)
		stored, err := service.GetPort(seed.ProjectID, port.ID)
		require.NoError(t, err)
		assert.Equal(t, port, stored)
	}
}

func TestPortUpdateEntryWithoutKeysFailsWithoutChanges(t *testing.T) {
	seed, service := newPortFixture()
	subnet, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.0.2.0/24"),
	})
	require.NoError(t, err)
	port, err := service.CreatePort(seed.ProjectID, seed.ID, "port", false, &subnet.ID)
	require.NoError(t, err)

	_, err = service.UpdatePort(seed.ProjectID, port.ID, app.PortUpdate{
		FixedIPs: &[]app.FixedIPRequest{{SubnetID: subnet.ID}, {}},
	})

	assert.ErrorIs(t, err, app.ErrPortFixedIPUpdateWithoutKeys)
	stored, err := service.GetPort(seed.ProjectID, port.ID)
	require.NoError(t, err)
	assert.Equal(t, port, stored)
}
