package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestAvailabilityZonesListAgentZonePerResource(t *testing.T) {
	service := app.New(domain.Network{ID: fixtureID(1), ProjectID: "owner"}, nil)
	networkZone := domain.AvailabilityZone{Name: "nova", Resource: "network", State: "available"}
	routerZone := domain.AvailabilityZone{Name: "nova", Resource: "router", State: "available"}

	all := service.ListAvailabilityZones(app.AvailabilityZoneFilter{})
	routers := service.ListAvailabilityZones(app.AvailabilityZoneFilter{Resources: []string{"router"}})
	either := service.ListAvailabilityZones(app.AvailabilityZoneFilter{
		Names: []string{"nova"}, Resources: []string{"network", "router"}, States: []string{"available"},
	})
	unavailable := service.ListAvailabilityZones(app.AvailabilityZoneFilter{States: []string{"unavailable"}})
	unknown := service.ListAvailabilityZones(app.AvailabilityZoneFilter{Names: []string{"zone-b"}})

	assert.Equal(t, []domain.AvailabilityZone{networkZone, routerZone}, all)
	assert.Equal(t, []domain.AvailabilityZone{routerZone}, routers)
	assert.Equal(t, []domain.AvailabilityZone{networkZone, routerZone}, either)
	assert.Equal(t, []domain.AvailabilityZone{}, unavailable)
	assert.Equal(t, []domain.AvailabilityZone{}, unknown)
}

func TestAvailabilityZoneHintsAreValidatedAndKept(t *testing.T) {
	seed := domain.Network{ID: fixtureID(1), ProjectID: "owner"}
	next := 1
	service := app.New(seed, func() string {
		next++
		return fixtureID(next)
	})

	network, networkErr := service.CreateNetworkWithHints(seed.ProjectID, "zoned", false, true, []string{"nova"})
	router, routerErr := service.CreateRouterWithHints(
		seed.ProjectID, "zoned", "", true, app.RouterGatewayUpdate{}, []string{"nova"},
	)
	_, unknownNetworkErr := service.CreateNetworkWithHints(
		seed.ProjectID, "unknown", false, true, []string{"zone-b", "nova", "zone-a"},
	)
	_, unknownRouterErr := service.CreateRouterWithHints(
		seed.ProjectID, "unknown", "", true, app.RouterGatewayUpdate{}, []string{"zone-a"},
	)

	require.NoError(t, networkErr)
	require.NoError(t, routerErr)
	assert.Equal(t, []string{"nova"}, network.AvailabilityZoneHints)
	assert.Equal(t, []string{"nova"}, service.NetworkAvailabilityZones(network))
	assert.Equal(t, []string{"nova"}, router.AvailabilityZoneHints)
	assert.Equal(t, []string{"nova"}, service.RouterAvailabilityZones(router))
	assert.ErrorIs(t, unknownNetworkErr, app.ErrAvailabilityZoneNotFound)
	assert.Equal(t, app.AvailabilityZoneNotFoundError{Name: "zone-a"}, unknownNetworkErr)
	assert.Equal(t, app.AvailabilityZoneNotFoundError{Name: "zone-a"}, unknownRouterErr)
	listed := service.List(seed.ProjectID, app.ListFilter{Names: []string{"zoned", "unknown"}})
	assert.Equal(t, []string{"zoned"}, networkNames(listed))
	assert.Len(t, service.ListRouters(seed.ProjectID, app.RouterListFilter{}), 1)
}

func networkNames(networks []domain.Network) []string {
	names := make([]string, len(networks))
	for i, network := range networks {
		names[i] = network.Name
	}
	return names
}
