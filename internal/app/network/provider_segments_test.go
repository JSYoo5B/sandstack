package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestNetworksReceiveProviderSegments(t *testing.T) {
	seed := domain.Network{ID: fixtureID(1), ProjectID: "owner"}
	external := domain.Network{ID: fixtureID(2), ProjectID: "admin"}
	id := 2
	service := app.NewWithExternalNetwork(seed, external, domain.Subnet{}, func() string {
		id++
		return fixtureID(id)
	})

	first, err := service.CreateNetworkWithRequest("owner", app.NetworkCreate{Name: "first"})
	require.NoError(t, err)
	second, err := service.CreateNetworkWithRequest("other", app.NetworkCreate{Name: "second"})
	require.NoError(t, err)
	require.NoError(t, service.Delete("owner", first.ID))
	third, err := service.CreateNetworkWithRequest("owner", app.NetworkCreate{Name: "third"})
	require.NoError(t, err)
	storedSeed, err := service.Get("owner", seed.ID)
	require.NoError(t, err)
	storedExternal, err := service.Get("owner", external.ID)
	require.NoError(t, err)

	assert.Equal(t, domain.GeneveSegment(1), storedSeed.Segment)
	assert.Equal(t, domain.Segment{NetworkType: "flat", PhysicalNetwork: "public"}, storedExternal.Segment)
	assert.Equal(t, domain.GeneveSegment(2), first.Segment)
	assert.Equal(t, domain.GeneveSegment(3), second.Segment)
	assert.Equal(t, domain.GeneveSegment(2), third.Segment)
}

func TestResetRestoresSeedProviderSegment(t *testing.T) {
	seed, service := newPortFixture()
	_, err := service.CreateNetworkWithRequest(seed.ProjectID, app.NetworkCreate{Name: "created"})
	require.NoError(t, err)

	service.Reset()
	restored, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	recreated, err := service.CreateNetworkWithRequest(seed.ProjectID, app.NetworkCreate{Name: "again"})
	require.NoError(t, err)

	assert.Equal(t, domain.GeneveSegment(1), restored.Segment)
	assert.Equal(t, domain.GeneveSegment(2), recreated.Segment)
}
