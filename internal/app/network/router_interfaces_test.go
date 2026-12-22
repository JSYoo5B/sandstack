package network_test

import (
	"net/netip"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestRouterInterfaceOwnsOnlyItsManagedGatewayPort(t *testing.T) {
	seed, service := newPortFixture()
	subnet, err := service.CreateSubnet(
		seed.ProjectID, seed.ID, app.SubnetCreate{
			CIDR:       netip.MustParsePrefix("10.0.0.0/30"),
			EnableDHCP: true,
		},
	)
	require.NoError(t, err)
	router, err := service.CreateRouter(seed.ProjectID, "", "", false)
	require.NoError(t, err)
	ordinary, err := service.CreatePort(seed.ProjectID, seed.ID, "ordinary", false, nil)
	require.NoError(t, err)

	managed, err := service.AddRouterInterface(seed.ProjectID, router.ID, subnet.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, managed.RevisionNumber)
	assert.Equal(t, domain.Port{
		StandardAttributes:   managed.StandardAttributes,
		ID:                   managed.ID,
		NetworkID:            seed.ID,
		ProjectID:            seed.ProjectID,
		MACAddress:           managed.MACAddress,
		DeviceID:             router.ID,
		DeviceOwner:          domain.DeviceOwnerRouterInterface,
		SubnetID:             subnet.ID,
		FixedIP:              subnet.Gateway,
		PortSecurityDisabled: true,
		Binding:              domain.PortBinding{Host: domain.BindingHost},
		RouterID:             router.ID,
		RouterPortType:       domain.DeviceOwnerRouterInterface,
	}, managed)
	assert.NotEmpty(t, managed.MACAddress)
	assert.NotEqual(t, ordinary.MACAddress, managed.MACAddress)
	require.Len(t, subnet.AllocationPools, 1)
	assert.Equal(t, subnet.AllocationPools[0].Start, ordinary.FixedIP)
	networkFilter := app.PortListFilter{NetworkIDs: []string{seed.ID}}
	assert.Equal(t, []domain.Port{ordinary, managed}, service.ListPorts(seed.ProjectID, networkFilter))
	routerFilter := app.PortListFilter{DeviceIDs: []string{router.ID}}
	assert.Equal(t, []domain.Port{managed}, service.ListPorts(seed.ProjectID, routerFilter))
	assert.Empty(t, service.ListPorts("foreign-project", routerFilter))
	assert.ErrorIs(t, service.DeletePort(seed.ProjectID, managed.ID), app.ErrServicePortInUse)
	assert.ErrorIs(t, service.DeleteRouter(seed.ProjectID, router.ID), app.ErrRouterInUse)

	removed, err := service.RemoveRouterInterface(seed.ProjectID, router.ID, subnet.ID)
	require.NoError(t, err)
	assert.Equal(t, managed, removed)
	_, err = service.RemoveRouterInterface(seed.ProjectID, router.ID, subnet.ID)
	assert.ErrorIs(t, err, app.ErrRouterInterfaceNotFound)
	_, err = service.GetPort(seed.ProjectID, managed.ID)
	assert.ErrorIs(t, err, app.ErrPortNotFound)
	assert.Equal(t, []domain.Port{ordinary}, service.ListPorts(seed.ProjectID, networkFilter))
	assert.Empty(t, service.ListPorts(seed.ProjectID, routerFilter))

	_, err = service.AddRouterInterface(seed.ProjectID, router.ID, subnet.ID)
	require.NoError(t, err)
	require.NoError(t, service.DeletePort(seed.ProjectID, ordinary.ID))
	assert.ErrorIs(t, service.DeleteSubnet(seed.ProjectID, subnet.ID), app.ErrSubnetInUse)
	assert.ErrorIs(t, service.Delete(seed.ProjectID, seed.ID), app.ErrNetworkInUse)

	service.Reset()
	assert.Empty(t, service.ListPorts(seed.ProjectID, app.PortListFilter{}))
	assert.Empty(t, service.ListRouters(seed.ProjectID, app.RouterListFilter{}))
	assert.Empty(t, service.ListSubnets(seed.ProjectID, app.SubnetListFilter{}))
}

func TestRouterInterfaceRejectsWrongScopeAndConflictingSubnets(t *testing.T) {
	seed, service := newPortFixture()
	prefix := netip.MustParsePrefix("10.0.0.0/24")
	subnet, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{
		CIDR:       prefix,
		EnableDHCP: true,
	})
	require.NoError(t, err)
	router, err := service.CreateRouter(seed.ProjectID, "", "", true)
	require.NoError(t, err)
	otherRouter, err := service.CreateRouter(seed.ProjectID, "", "", true)
	require.NoError(t, err)
	otherNetwork, err := service.Create(seed.ProjectID, "", false)
	require.NoError(t, err)
	overlap, err := service.CreateSubnet(
		seed.ProjectID, otherNetwork.ID, app.SubnetCreate{
			CIDR:       netip.MustParsePrefix("10.0.0.128/25"),
			EnableDHCP: true,
		},
	)
	require.NoError(t, err)
	foreignNetwork, err := service.Create("foreign", "", false)
	require.NoError(t, err)
	foreignSubnet, err := service.CreateSubnet(foreignNetwork.ProjectID, foreignNetwork.ID, app.SubnetCreate{
		CIDR:       prefix,
		EnableDHCP: true,
	})
	require.NoError(t, err)

	_, err = service.AddRouterInterface(foreignNetwork.ProjectID, router.ID, subnet.ID)
	assert.ErrorIs(t, err, app.ErrRouterNotFound)
	_, err = service.AddRouterInterface(seed.ProjectID, router.ID, foreignSubnet.ID)
	assert.ErrorIs(t, err, app.ErrSubnetNotFound)
	_, err = service.RemoveRouterInterface(seed.ProjectID, router.ID, foreignSubnet.ID)
	assert.ErrorIs(t, err, app.ErrSubnetNotFound)
	attached, err := service.AddRouterInterface(seed.ProjectID, router.ID, subnet.ID)
	require.NoError(t, err)
	_, err = service.AddRouterInterface(seed.ProjectID, router.ID, subnet.ID)
	assert.ErrorIs(t, err, app.ErrRouterSubnetAttached)
	_, err = service.AddRouterInterface(seed.ProjectID, router.ID, overlap.ID)
	assert.ErrorIs(t, err, app.ErrRouterSubnetOverlap)
	_, err = service.AddRouterInterface(seed.ProjectID, otherRouter.ID, subnet.ID)
	assert.ErrorIs(t, err, app.ErrPortIPAlreadyAllocated)
	_, err = service.RemoveRouterInterface(seed.ProjectID, otherRouter.ID, subnet.ID)
	assert.ErrorIs(t, err, app.ErrRouterInterfaceNotFound)
	assert.Equal(t, []domain.Port{attached}, service.ListPorts(seed.ProjectID, app.PortListFilter{}))

	_, err = service.RemoveRouterInterface(seed.ProjectID, router.ID, subnet.ID)
	require.NoError(t, err)
	require.NoError(t, service.DeleteRouter(seed.ProjectID, router.ID))
	_, err = service.AddRouterInterface(seed.ProjectID, otherRouter.ID, subnet.ID)
	require.NoError(t, err)
}

func TestConcurrentRouterInterfacesAllocateGatewayOnlyOnce(t *testing.T) {
	seed, service := newPortFixture()
	subnet, err := service.CreateSubnet(
		seed.ProjectID, seed.ID, app.SubnetCreate{
			CIDR:       netip.MustParsePrefix("10.0.0.0/24"),
			EnableDHCP: true,
		},
	)
	require.NoError(t, err)
	first, err := service.CreateRouter(seed.ProjectID, "", "", true)
	require.NoError(t, err)
	second, err := service.CreateRouter(seed.ProjectID, "", "", true)
	require.NoError(t, err)

	var firstErr, secondErr error
	var wait sync.WaitGroup
	wait.Go(func() { _, firstErr = service.AddRouterInterface(seed.ProjectID, first.ID, subnet.ID) })
	wait.Go(func() { _, secondErr = service.AddRouterInterface(seed.ProjectID, second.ID, subnet.ID) })
	wait.Wait()

	if firstErr == nil {
		assert.ErrorIs(t, secondErr, app.ErrPortIPAlreadyAllocated)
	} else {
		assert.ErrorIs(t, firstErr, app.ErrPortIPAlreadyAllocated)
		assert.NoError(t, secondErr)
	}
	assert.Len(t, service.ListPorts(seed.ProjectID, app.PortListFilter{}), 1)
}
