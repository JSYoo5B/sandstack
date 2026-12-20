package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestRouterGatewayAllocatesRequestedExternalFixedIP(t *testing.T) {
	seed, external, externalSubnet, service := newExternalNetworkFixture("203.0.113.0/29")
	second, err := service.CreateSubnet(external.ProjectID, external.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("198.51.100.0/29"),
	})
	require.NoError(t, err)
	gateway := func(fixedIP app.FixedIPRequest) app.RouterGatewayUpdate {
		return app.RouterGatewayUpdate{NetworkID: external.ID, ExternalFixedIPs: []app.FixedIPRequest{fixedIP}}
	}

	bySubnetAndAddress, err := service.CreateRouterWithGateway(seed.ProjectID, "both", "", true, gateway(
		app.FixedIPRequest{SubnetID: externalSubnet.ID, Address: netip.MustParseAddr("203.0.113.5")}))
	require.NoError(t, err)
	byAddress, err := service.CreateRouterWithGateway(seed.ProjectID, "address", "", true, gateway(
		app.FixedIPRequest{Address: netip.MustParseAddr("198.51.100.6")}))
	require.NoError(t, err)
	bySubnet, err := service.CreateRouterWithGateway(seed.ProjectID, "subnet", "", true, gateway(
		app.FixedIPRequest{SubnetID: second.ID}))
	require.NoError(t, err)
	defaulted, err := service.CreateRouterWithGateway(seed.ProjectID, "default", "", true, app.RouterGatewayUpdate{
		NetworkID: external.ID, ExternalFixedIPs: []app.FixedIPRequest{},
	})
	require.NoError(t, err)

	for _, tc := range []struct {
		name    string
		router  domain.Router
		subnet  string
		address string
	}{
		{name: "subnet and address", router: bySubnetAndAddress, subnet: externalSubnet.ID, address: "203.0.113.5"},
		{name: "address only", router: byAddress, subnet: second.ID, address: "198.51.100.6"},
		{name: "subnet only", router: bySubnet, subnet: second.ID, address: "198.51.100.2"},
		{name: "empty list", router: defaulted, subnet: externalSubnet.ID, address: "203.0.113.2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NotNil(t, tc.router.Gateway)
			assert.Equal(t, domain.RouterGateway{
				NetworkID:  external.ID,
				PortID:     tc.router.Gateway.PortID,
				SubnetID:   tc.subnet,
				Address:    netip.MustParseAddr(tc.address),
				EnableSNAT: true,
			}, *tc.router.Gateway)
		})
	}
}

func TestRouterGatewayUpdatesExternalFixedIPInPlace(t *testing.T) {
	seed, external, externalSubnet, service := newExternalNetworkFixture("203.0.113.0/29")
	router, err := service.CreateRouterWithGateway(seed.ProjectID, "edge", "", true,
		app.RouterGatewayUpdate{NetworkID: external.ID})
	require.NoError(t, err)
	require.NotNil(t, router.Gateway)
	update := func(fixedIPs []app.FixedIPRequest) (domain.Router, error) {
		return service.UpdateRouter(seed.ProjectID, router.ID, app.RouterUpdate{Gateway: &app.RouterGatewayUpdate{
			NetworkID: external.ID, ExternalFixedIPs: fixedIPs,
		}})
	}

	moved, err := update([]app.FixedIPRequest{{Address: netip.MustParseAddr("203.0.113.6")}})
	require.NoError(t, err)
	sameSubnet, err := update([]app.FixedIPRequest{{SubnetID: externalSubnet.ID}})
	require.NoError(t, err)
	omitted, err := update(nil)
	require.NoError(t, err)
	other, err := service.CreateRouterWithGateway(seed.ProjectID, "other", "", true,
		app.RouterGatewayUpdate{NetworkID: external.ID})
	require.NoError(t, err)

	require.NotNil(t, moved.Gateway)
	assert.Equal(t, router.Gateway.PortID, moved.Gateway.PortID)
	assert.Equal(t, netip.MustParseAddr("203.0.113.6"), moved.Gateway.Address)
	assert.Greater(t, moved.RevisionNumber, router.RevisionNumber)
	assert.Equal(t, moved.Gateway, sameSubnet.Gateway)
	assert.Equal(t, moved.Gateway, omitted.Gateway)
	require.NotNil(t, other.Gateway)
	assert.Equal(t, netip.MustParseAddr("203.0.113.2"), other.Gateway.Address)
}

func TestRouterGatewayRejectsUnusableExternalFixedIPs(t *testing.T) {
	seed, external, externalSubnet, service := newExternalNetworkFixture("203.0.113.0/29")
	private, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("192.0.2.0/24"),
	})
	require.NoError(t, err)
	holder, err := service.CreateRouterWithGateway(seed.ProjectID, "holder", "", true,
		app.RouterGatewayUpdate{NetworkID: external.ID})
	require.NoError(t, err)
	router, err := service.CreateRouterWithGateway(seed.ProjectID, "edge", "", true,
		app.RouterGatewayUpdate{NetworkID: external.ID})
	require.NoError(t, err)
	require.NotNil(t, router.Gateway)
	address := netip.MustParseAddr

	for _, tc := range []struct {
		name     string
		fixedIPs []app.FixedIPRequest
		want     error
	}{
		{
			name:     "subnet gateway address",
			fixedIPs: []app.FixedIPRequest{{Address: address("203.0.113.1")}},
			want:     &app.RouterGatewaySubnetGatewayIPError{Address: address("203.0.113.1")},
		},
		{
			name:     "address outside every subnet",
			fixedIPs: []app.FixedIPRequest{{Address: address("198.51.100.5")}},
			want:     &app.PortInvalidIPForNetworkError{Address: address("198.51.100.5")},
		},
		{
			name:     "broadcast address",
			fixedIPs: []app.FixedIPRequest{{Address: address("203.0.113.7")}},
			want:     &app.PortInvalidIPForNetworkError{Address: address("203.0.113.7")},
		},
		{
			name:     "address outside the subnet",
			fixedIPs: []app.FixedIPRequest{{SubnetID: externalSubnet.ID, Address: address("198.51.100.5")}},
			want:     &app.PortInvalidIPForSubnetError{Address: address("198.51.100.5")},
		},
		{
			name:     "unknown subnet",
			fixedIPs: []app.FixedIPRequest{{SubnetID: fixtureID(99)}},
			want:     &app.FixedIPSubnetNotFoundError{SubnetID: fixtureID(99)},
		},
		{
			name:     "subnet on another network",
			fixedIPs: []app.FixedIPRequest{{SubnetID: private.ID}},
			want:     &app.FixedIPSubnetError{NetworkID: external.ID, SubnetID: private.ID},
		},
		{
			name:     "neither subnet nor address",
			fixedIPs: []app.FixedIPRequest{{}},
			want:     app.ErrFixedIPSelector,
		},
		{
			name:     "allocated address",
			fixedIPs: []app.FixedIPRequest{{Address: holder.Gateway.Address}},
			want:     &app.PortIPAllocatedError{Address: holder.Gateway.Address, SubnetID: externalSubnet.ID},
		},
		{
			name: "allocated address after a free one",
			fixedIPs: []app.FixedIPRequest{
				{Address: address("203.0.113.5")}, {Address: holder.Gateway.Address},
			},
			want: &app.PortIPAllocatedError{Address: holder.Gateway.Address, SubnetID: externalSubnet.ID},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway := app.RouterGatewayUpdate{NetworkID: external.ID, ExternalFixedIPs: tc.fixedIPs}
			before := service.ListRouters(seed.ProjectID, app.RouterListFilter{})

			_, createErr := service.CreateRouterWithGateway(seed.ProjectID, "rejected", "", true, gateway)
			_, updateErr := service.UpdateRouter(seed.ProjectID, router.ID, app.RouterUpdate{Gateway: &gateway})

			assert.Equal(t, tc.want, createErr)
			assert.Equal(t, tc.want, updateErr)
			assert.Equal(t, before, service.ListRouters(seed.ProjectID, app.RouterListFilter{}))
		})
	}
}

func TestRouterGatewayChangeChecksRoutesAgainstTheNewGatewaySubnets(t *testing.T) {
	seed, external, _, service := newExternalNetworkFixture("203.0.113.0/29")
	router, err := service.CreateRouterWithGateway(seed.ProjectID, "edge", "", true,
		app.RouterGatewayUpdate{NetworkID: external.ID})
	require.NoError(t, err)
	router, err = service.UpdateRouter(seed.ProjectID, router.ID, app.RouterUpdate{Routes: []domain.RouterRoute{{
		Destination: netip.MustParsePrefix("192.0.2.0/24"), NextHop: netip.MustParseAddr("203.0.113.5"),
	}}})
	require.NoError(t, err)

	_, clearErr := service.UpdateRouter(seed.ProjectID, router.ID, app.RouterUpdate{Gateway: &app.RouterGatewayUpdate{}})
	read, err := service.GetRouter(seed.ProjectID, router.ID)
	require.NoError(t, err)
	moved, moveErr := service.UpdateRouter(seed.ProjectID, router.ID, app.RouterUpdate{Gateway: &app.RouterGatewayUpdate{
		NetworkID:        external.ID,
		ExternalFixedIPs: []app.FixedIPRequest{{Address: netip.MustParseAddr("203.0.113.5")}},
	}})

	assert.ErrorIs(t, clearErr, app.ErrInvalidRouterRoutes)
	assert.Equal(t, router, read)
	require.NoError(t, moveErr)
	assert.Equal(t, netip.MustParseAddr("203.0.113.5"), moved.Gateway.Address)
	assert.Equal(t, router.Routes, moved.Routes)
}

func TestRouterRoutesRejectEverySecondaryGatewayAddressAsNextHop(t *testing.T) {
	seed, external, externalSubnet, service := newExternalNetworkFixture("203.0.113.0/29")
	router, err := service.CreateRouterWithGateway(seed.ProjectID, "edge", "", true, app.RouterGatewayUpdate{
		NetworkID: external.ID,
		ExternalFixedIPs: []app.FixedIPRequest{
			{Address: netip.MustParseAddr("203.0.113.3")}, {Address: netip.MustParseAddr("203.0.113.4")},
		},
	})
	require.NoError(t, err)
	require.Equal(t, externalSubnet.ID, router.Gateway.FixedIPs()[1].SubnetID)
	route := func(nextHop string) []domain.RouterRoute {
		return []domain.RouterRoute{{
			Destination: netip.MustParsePrefix("192.0.2.0/24"), NextHop: netip.MustParseAddr(nextHop),
		}}
	}

	_, secondaryErr := service.UpdateRouter(seed.ProjectID, router.ID, app.RouterUpdate{Routes: route("203.0.113.4")})
	updated, otherErr := service.UpdateRouter(seed.ProjectID, router.ID, app.RouterUpdate{Routes: route("203.0.113.5")})

	assert.ErrorIs(t, secondaryErr, app.ErrInvalidRouterRoutes)
	require.NoError(t, otherErr)
	assert.Equal(t, route("203.0.113.5"), updated.Routes)
}

func TestRouterGatewayReleasesRequestedExternalFixedIP(t *testing.T) {
	seed, external, _, service := newExternalNetworkFixture("203.0.113.0/29")
	requested := app.RouterGatewayUpdate{
		NetworkID:        external.ID,
		ExternalFixedIPs: []app.FixedIPRequest{{Address: netip.MustParseAddr("203.0.113.4")}},
	}
	cleared, err := service.CreateRouterWithGateway(seed.ProjectID, "cleared", "", true, requested)
	require.NoError(t, err)
	_, err = service.UpdateRouter(seed.ProjectID, cleared.ID, app.RouterUpdate{Gateway: &app.RouterGatewayUpdate{}})
	require.NoError(t, err)

	deleted, clearedErr := service.CreateRouterWithGateway(seed.ProjectID, "deleted", "", true, requested)
	require.NoError(t, clearedErr)
	require.NoError(t, service.DeleteRouter(seed.ProjectID, deleted.ID))
	reused, deletedErr := service.CreateRouterWithGateway(seed.ProjectID, "reused", "", true, requested)

	require.NoError(t, deletedErr)
	assert.Equal(t, netip.MustParseAddr("203.0.113.4"), reused.Gateway.Address)
}

func TestRouterGatewayHoldsSeveralExternalFixedIPs(t *testing.T) {
	seed, external, externalSubnet, service := newExternalNetworkFixture("203.0.113.0/28")
	address := netip.MustParseAddr
	fixedIP := func(text string) domain.FixedIP {
		return domain.FixedIP{SubnetID: externalSubnet.ID, Address: address(text)}
	}

	router, err := service.CreateRouterWithGateway(seed.ProjectID, "edge", "", true, app.RouterGatewayUpdate{
		NetworkID: external.ID,
		ExternalFixedIPs: []app.FixedIPRequest{
			{SubnetID: externalSubnet.ID}, {Address: address("203.0.113.9")}, {SubnetID: externalSubnet.ID},
		},
	})
	require.NoError(t, err)
	created := []domain.FixedIP{fixedIP("203.0.113.2"), fixedIP("203.0.113.3"), fixedIP("203.0.113.9")}
	assert.Equal(t, created, router.Gateway.FixedIPs())
	port, err := service.GetPort("", router.Gateway.PortID)
	require.NoError(t, err)
	assert.Equal(t, created, port.FixedIPs())

	kept, err := service.UpdateRouter(seed.ProjectID, router.ID, app.RouterUpdate{
		Gateway: &app.RouterGatewayUpdate{NetworkID: external.ID},
	})
	require.NoError(t, err)
	assert.Equal(t, created, kept.Gateway.FixedIPs())
	updated, err := service.UpdateRouter(seed.ProjectID, router.ID, app.RouterUpdate{
		Gateway: &app.RouterGatewayUpdate{NetworkID: external.ID, ExternalFixedIPs: []app.FixedIPRequest{
			{Address: address("203.0.113.9")}, {Address: address("203.0.113.12")},
		}},
	})
	require.NoError(t, err)

	replaced := []domain.FixedIP{fixedIP("203.0.113.12"), fixedIP("203.0.113.9")}
	assert.Equal(t, replaced, updated.Gateway.FixedIPs())
	assert.Equal(t, router.Gateway.PortID, updated.Gateway.PortID)
	port, err = service.GetPort("", router.Gateway.PortID)
	require.NoError(t, err)
	assert.Equal(t, replaced, port.FixedIPs())
	other, err := service.CreateRouterWithGateway(seed.ProjectID, "other", "", true,
		app.RouterGatewayUpdate{NetworkID: external.ID})
	require.NoError(t, err)
	assert.Equal(t, []domain.FixedIP{fixedIP("203.0.113.2")}, other.Gateway.FixedIPs())
}
