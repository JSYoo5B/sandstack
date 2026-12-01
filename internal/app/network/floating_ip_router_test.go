package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestCreateFloatingIPUsesExplicitRouterWithoutDirectInterface(t *testing.T) {
	f := newFloatingIPFixture(t, "203.0.113.0/29")
	projectID := f.seed.ProjectID
	_, err := f.service.RemoveRouterInterface(projectID, f.router.ID, f.subnet.ID)
	require.NoError(t, err)

	_, automaticErr := f.service.CreateFloatingIP(projectID, app.FloatingIPCreate{
		NetworkID: f.external.ID, PortID: f.port.ID,
	})
	created, explicitErr := f.service.CreateFloatingIP(projectID, app.FloatingIPCreate{
		NetworkID: f.external.ID, PortID: f.port.ID, RouterID: f.router.ID,
	})

	assert.ErrorIs(t, automaticErr, app.ErrExternalGatewayForFloatingIPNotFound)
	require.NoError(t, explicitErr)
	assert.Equal(t, f.router.ID, created.RouterID)
	assert.Equal(t, f.port.ID, created.PortID)
	assert.Equal(t, f.port.FixedIP, created.FixedIP)
	assert.Equal(t, netip.MustParseAddr("203.0.113.3"), created.FloatingAddress)
	assert.Equal(t, domain.FloatingIPStatusDown, created.Status)
	read, err := f.service.GetFloatingIP(projectID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.FloatingIPStatusActive, read.Status)
}

func TestRouterOnlyFloatingIPPreservesRouterAndProtectsGateway(t *testing.T) {
	f := newFloatingIPFixture(t, "203.0.113.0/29")
	projectID := f.seed.ProjectID
	_, err := f.service.RemoveRouterInterface(projectID, f.router.ID, f.subnet.ID)
	require.NoError(t, err)
	created, err := f.service.CreateFloatingIP(projectID, app.FloatingIPCreate{
		NetworkID: f.external.ID, RouterID: f.router.ID,
	})
	require.NoError(t, err)
	description := "reserved for edge"

	updated, updateErr := f.service.UpdateFloatingIP(projectID, created.ID, app.FloatingIPUpdate{
		Description: &description,
	})
	_, gatewayErr := f.service.UpdateRouter(projectID, f.router.ID, app.RouterUpdate{
		Gateway: &app.RouterGatewayUpdate{},
	})
	deleteErr := f.service.DeleteRouter(projectID, f.router.ID)

	require.NoError(t, updateErr)
	assert.Equal(t, f.router.ID, created.RouterID)
	assert.Equal(t, f.router.ID, updated.RouterID)
	assert.Empty(t, updated.PortID)
	assert.False(t, updated.FixedIP.IsValid())
	assert.Equal(t, description, updated.Description)
	assert.Equal(t, domain.FloatingIPStatusDown, created.Status)
	assert.Equal(t, domain.FloatingIPStatusDown, updated.Status)
	assert.ErrorIs(t, gatewayErr, app.ErrRouterGatewayInUseByFloatingIP)
	assert.ErrorIs(t, deleteErr, app.ErrRouterGatewayInUseByFloatingIP)
	read, err := f.service.GetFloatingIP(projectID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, updated, read)

	require.NoError(t, f.service.DeleteFloatingIP(projectID, created.ID))
	cleared, err := f.service.UpdateRouter(projectID, f.router.ID, app.RouterUpdate{
		Gateway: &app.RouterGatewayUpdate{},
	})
	require.NoError(t, err)
	assert.Nil(t, cleared.Gateway)
	assert.NoError(t, f.service.DeleteRouter(projectID, f.router.ID))
}

func TestCreateFloatingIPRejectsInvalidRouterWithoutAllocating(t *testing.T) {
	f := newFloatingIPFixture(t, "203.0.113.0/29")
	projectID := f.seed.ProjectID
	foreign, err := f.service.CreateRouterWithGateway("other-project", "foreign", "", true,
		app.RouterGatewayUpdate{NetworkID: f.external.ID})
	require.NoError(t, err)
	withoutGateway, err := f.service.CreateRouter(projectID, "isolated", "", true)
	require.NoError(t, err)

	for _, tc := range []struct {
		name     string
		routerID string
		want     error
	}{
		{name: "unknown", routerID: fixtureID(99), want: app.ErrRouterNotFound},
		{name: "foreign", routerID: foreign.ID, want: app.ErrRouterNotFound},
		{name: "without gateway", routerID: withoutGateway.ID, want: app.ErrFloatingIPRouterGatewayMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.service.CreateFloatingIP(projectID, app.FloatingIPCreate{
				NetworkID: f.external.ID, RouterID: tc.routerID,
			})

			assert.ErrorIs(t, err, tc.want)
			assert.Empty(t, f.service.ListFloatingIPs(projectID, app.FloatingIPListFilter{}))
		})
	}

	created, err := f.service.CreateFloatingIP(projectID, app.FloatingIPCreate{
		NetworkID: f.external.ID, RouterID: f.router.ID,
	})
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("203.0.113.4"), created.FloatingAddress)
}
