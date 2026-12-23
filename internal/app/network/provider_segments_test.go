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

	assert.Equal(t, []domain.Segment{domain.GeneveSegment(1)}, providerValues(storedSeed.Segments))
	assert.Equal(t, []domain.Segment{domain.ExternalSegment()}, providerValues(storedExternal.Segments))
	assert.Equal(t, []domain.Segment{domain.GeneveSegment(2)}, providerValues(first.Segments))
	assert.Equal(t, []domain.Segment{domain.GeneveSegment(3)}, providerValues(second.Segments))
	assert.Equal(t, []domain.Segment{domain.GeneveSegment(2)}, providerValues(third.Segments))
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

	assert.Equal(t, []domain.Segment{domain.GeneveSegment(1)}, providerValues(restored.Segments))
	assert.Equal(t, []domain.Segment{domain.GeneveSegment(2)}, providerValues(recreated.Segments))
}

func TestProviderSegmentsReserveUpdateAndFilter(t *testing.T) {
	seed, service := newPortFixture()
	vlanType, public, tag, nextTag := "vlan", "public", 100, 200
	vlan, err := service.CreateNetworkWithRequest(seed.ProjectID, app.NetworkCreate{
		Provider: app.ProviderRequest{NetworkType: &vlanType, PhysicalNetwork: &public, SegmentationID: &tag},
	})
	require.NoError(t, err)

	_, duplicateErr := service.CreateNetworkWithRequest(seed.ProjectID, app.NetworkCreate{
		Provider: app.ProviderRequest{NetworkType: &vlanType, PhysicalNetwork: &public, SegmentationID: &tag},
	})
	updated, err := service.Update(seed.ProjectID, vlan.ID, app.NetworkUpdate{
		Provider: app.ProviderRequest{SegmentationID: &nextTag},
	})
	require.NoError(t, err)
	_, geneveErr := service.Update(seed.ProjectID, seed.ID, app.NetworkUpdate{
		Provider: app.ProviderRequest{SegmentationID: &nextTag},
	})
	filtered := service.List(seed.ProjectID, app.ListFilter{
		Provider: app.ProviderFilter{NetworkTypes: []string{"vlan"}, SegmentationIDs: []string{"200"}},
	})

	var inUse *app.SegmentationIDInUseError
	require.ErrorAs(t, duplicateErr, &inUse)
	assert.Equal(t, app.SegmentationIDInUseError{NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: 100},
		*inUse)
	assert.Equal(t, nextTag, *updated.Segments[0].SegmentationID)
	assert.Equal(t, vlan.RevisionNumber+1, updated.RevisionNumber)
	assert.Equal(t, 1500, updated.MTU())
	var input *app.ProviderInputError
	require.ErrorAs(t, geneveErr, &input)
	assert.Equal(t, "Only VLAN type networks can be updated.", input.Message)
	assert.Equal(t, []domain.Network{updated}, filtered)
}

func providerValues(segments []domain.Segment) []domain.Segment {
	values := make([]domain.Segment, 0, len(segments))
	for _, segment := range segments {
		values = append(values, domain.Segment{
			NetworkType: segment.NetworkType, PhysicalNetwork: segment.PhysicalNetwork,
			SegmentationID: segment.SegmentationID,
		})
	}
	return values
}
