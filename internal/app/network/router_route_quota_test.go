package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestRouterRouteQuotaLimitsRoutesPerRouter(t *testing.T) {
	service, router, _ := routerWithInterface(t)
	limit := 1
	_, err := service.UpdateProjectQuota(router.ProjectID, []app.QuotaLimit{{Resource: "router_route", Limit: limit}}, false)
	require.NoError(t, err)
	destination := netip.MustParsePrefix("192.0.2.0/24")
	first := domain.RouterRoute{Destination: destination, NextHop: netip.MustParseAddr("10.0.0.23")}
	second := domain.RouterRoute{Destination: destination, NextHop: netip.MustParseAddr("10.0.0.24")}

	_, replaceErr := service.UpdateRouter(router.ProjectID, router.ID, app.RouterUpdate{
		Routes: []domain.RouterRoute{first, second},
	})
	added, addErr := service.AddRouterRoutes(router.ProjectID, router.ID, []domain.RouterRoute{first})
	_, overErr := service.AddRouterRoutes(router.ProjectID, router.ID, []domain.RouterRoute{second})
	loaded, getErr := service.GetRouter(router.ProjectID, router.ID)
	require.NoError(t, getErr)

	assert.ErrorIs(t, replaceErr, app.ErrRouterRouteOverQuota)
	require.NoError(t, addErr)
	assert.Equal(t, []domain.RouterRoute{first}, added.Routes)
	assert.ErrorIs(t, overErr, app.ErrRouterRouteOverQuota)
	assert.Equal(t, []domain.RouterRoute{first}, loaded.Routes)
	assert.Equal(t, 30, app.DefaultQuota().RouterRoute)
}
