package network_test

import (
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestPortAllocationExhaustionReuseAndDeletionConstraints(t *testing.T) {
	seed, service := newPortFixture()
	subnet, err := service.CreateSubnet(
		seed.ProjectID, seed.ID, app.SubnetCreate{
			CIDR:       netip.MustParsePrefix("10.0.0.0/30"),
			EnableDHCP: true,
		},
	)
	require.NoError(t, err)
	first, err := service.CreatePort(seed.ProjectID, seed.ID, "worker", false, nil)
	require.NoError(t, err)
	assert.Equal(t, subnet.ID, first.SubnetID)
	assert.Equal(t, netip.MustParseAddr("10.0.0.2"), first.FixedIP)

	_, err = service.CreatePort(seed.ProjectID, seed.ID, "another worker", false, nil)
	assert.ErrorIs(t, err, app.ErrPortIPExhausted)
	assert.ErrorIs(t, service.DeleteSubnet(seed.ProjectID, subnet.ID), app.ErrSubnetInUse)
	assert.ErrorIs(t, service.Delete(seed.ProjectID, seed.ID), app.ErrNetworkInUse)

	noSubnet := ""
	noIP, err := service.CreatePort(seed.ProjectID, seed.ID, "without IP", true, &noSubnet)
	require.NoError(t, err)
	assert.Empty(t, noIP.SubnetID)
	assert.False(t, noIP.FixedIP.IsValid())
	assert.True(t, noIP.AdminDown)

	require.NoError(t, service.DeletePort(seed.ProjectID, first.ID))
	_, err = service.GetPort(seed.ProjectID, first.ID)
	assert.ErrorIs(t, err, app.ErrPortNotFound)
	reused, err := service.CreatePort(seed.ProjectID, seed.ID, "replacement", false, &subnet.ID)
	require.NoError(t, err)
	assert.Equal(t, first.FixedIP, reused.FixedIP)
	assert.NotEqual(t, noIP.MACAddress, reused.MACAddress)
	mac, err := net.ParseMAC(reused.MACAddress)
	require.NoError(t, err)
	assert.Equal(t, byte(0b10), mac[0]&0b11)

	require.NoError(t, service.DeletePort(seed.ProjectID, reused.ID))
	require.NoError(t, service.DeleteSubnet(seed.ProjectID, subnet.ID))
	assert.ErrorIs(t, service.Delete(seed.ProjectID, seed.ID), app.ErrNetworkInUse)
	require.NoError(t, service.DeletePort(seed.ProjectID, noIP.ID))
	require.NoError(t, service.Delete(seed.ProjectID, seed.ID))
}

func TestPortSubnetSelectionAndProjectScope(t *testing.T) {
	seed, service := newPortFixture()
	withoutIP, err := service.CreatePort(seed.ProjectID, seed.ID, "no subnets", false, nil)
	require.NoError(t, err)
	assert.False(t, withoutIP.FixedIP.IsValid())
	first, err := service.CreateSubnet(
		seed.ProjectID, seed.ID, app.SubnetCreate{
			CIDR:       netip.MustParsePrefix("10.0.0.0/24"),
			EnableDHCP: true,
		},
	)
	require.NoError(t, err)
	_, err = service.CreateSubnet(
		seed.ProjectID, seed.ID, app.SubnetCreate{
			CIDR:       netip.MustParsePrefix("10.0.1.0/24"),
			EnableDHCP: true,
		},
	)
	require.NoError(t, err)

	automatic, err := service.CreatePort(seed.ProjectID, seed.ID, "automatic", false, nil)
	require.NoError(t, err)
	assert.Equal(t, []domain.FixedIP{{SubnetID: first.ID, Address: first.AllocationPools[0].Start}}, automatic.FixedIPs())
	require.NoError(t, service.DeletePort(seed.ProjectID, automatic.ID))
	withIP, err := service.CreatePort(seed.ProjectID, seed.ID, "selected", false, &first.ID)
	require.NoError(t, err)
	assert.Equal(t, first.ID, withIP.SubnetID)
	require.Len(t, first.AllocationPools, 1)
	assert.Equal(t, first.AllocationPools[0].Start, withIP.FixedIP)

	other, err := service.Create("other-project", "private", false)
	require.NoError(t, err)
	foreignSubnet, err := service.CreateSubnet(
		other.ProjectID, other.ID, app.SubnetCreate{
			CIDR:       netip.MustParsePrefix("10.0.0.0/24"),
			EnableDHCP: true,
		},
	)
	require.NoError(t, err)
	foreignPort, err := service.CreatePort(other.ProjectID, other.ID, "", false, nil)
	require.NoError(t, err)

	_, err = service.CreatePort(seed.ProjectID, seed.ID, "", false, &foreignSubnet.ID)
	assert.ErrorIs(t, err, app.ErrPortInvalidSubnet)
	_, err = service.CreatePort(seed.ProjectID, other.ID, "", false, nil)
	assert.ErrorIs(t, err, app.ErrNetworkNotFound)
	_, err = service.GetPort(seed.ProjectID, foreignPort.ID)
	assert.ErrorIs(t, err, app.ErrPortNotFound)
	assert.ErrorIs(t, service.DeletePort(seed.ProjectID, foreignPort.ID), app.ErrPortNotFound)
	assert.ErrorIs(t, service.Delete(seed.ProjectID, other.ID), app.ErrNetworkNotFound)

	assert.Equal(t, []domain.Port{withoutIP, withIP}, service.ListPorts(seed.ProjectID, app.PortListFilter{}))
	assert.Empty(t, service.ListPorts(seed.ProjectID, app.PortListFilter{NetworkIDs: []string{other.ID}}))
	bothNetworks := app.PortListFilter{NetworkIDs: []string{seed.ID, other.ID}}
	assert.Equal(t, []domain.Port{foreignPort}, service.ListPorts(other.ProjectID, bothNetworks))
	_, err = service.ListPortsPage(seed.ProjectID, bothNetworks, app.PortPageOptions{
		PageOptions: app.PageOptions{Marker: foreignPort.ID, Limit: 1},
	})
	assert.ErrorIs(t, err, app.ErrPortNotFound)

	filtered := app.PortListFilter{Names: []string{withIP.Name}}
	page, err := service.ListPortsPage(seed.ProjectID, filtered, app.PortPageOptions{
		PageOptions: app.PageOptions{Marker: withoutIP.ID, Limit: 1},
	})
	require.NoError(t, err)
	assert.Equal(t, []domain.Port{withIP}, page.Items)
	assert.Equal(t, app.PageLinks{
		Next: true, Previous: true, NextMarker: withIP.ID, PreviousMarker: withIP.ID,
	}, page.PageLinks)

	service.Reset()
	assert.Empty(t, service.ListPorts(seed.ProjectID, app.PortListFilter{}))
	assert.Empty(t, service.ListPorts(other.ProjectID, app.PortListFilter{}))
	assert.Empty(t, service.ListSubnets(seed.ProjectID, app.SubnetListFilter{}))
	assert.Equal(t, []domain.Network{seed}, service.List(seed.ProjectID, app.ListFilter{}))
}

func TestConcurrentPortAllocationsNeverDuplicateFixedIPs(t *testing.T) {
	seed, service := newPortFixture()
	_, err := service.CreateSubnet(
		seed.ProjectID, seed.ID, app.SubnetCreate{
			CIDR:       netip.MustParsePrefix("10.0.0.0/29"),
			EnableDHCP: true,
		},
	)
	require.NoError(t, err)

	const attempts = 20
	errs := make(chan error, attempts)
	var wait sync.WaitGroup
	for range attempts {
		wait.Go(func() {
			_, err := service.CreatePort(seed.ProjectID, seed.ID, "", false, nil)
			errs <- err
		})
	}
	wait.Wait()
	close(errs)

	exhausted := 0
	for err := range errs {
		if errors.Is(err, app.ErrPortIPExhausted) {
			exhausted++
		} else {
			assert.NoError(t, err)
		}
	}
	ports := service.ListPorts(seed.ProjectID, app.PortListFilter{})
	require.Len(t, ports, 5)
	assert.Equal(t, attempts-len(ports), exhausted)
	for i, port := range ports {
		assert.Equal(t, netip.AddrFrom4([4]byte{10, 0, 0, byte(i + 2)}), port.FixedIP)
	}
}

func newPortFixture() (domain.Network, *app.Service) {
	seed := domain.Network{ID: fixtureID(1), ProjectID: "owner"}
	id := 1
	service := app.New(seed, func() string {
		id++
		return fixtureID(id)
	})
	stored, _ := service.Get(seed.ProjectID, seed.ID)
	return stored, service
}
