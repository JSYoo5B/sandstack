package identity_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
)

func TestRegisteredLimitStoragePublishesBatchesAtomicallyAndDetachesPointers(t *testing.T) {
	resources := store.NewResources()
	require.True(t, resources.CreateService(domain.Service{ID: "service"}))
	require.True(t, resources.CreateRegion(domain.Region{ID: "region"}))
	region, description := "region", "original"
	first := domain.RegisteredLimit{ID: "first", ServiceID: "service", ResourceName: "cores", DefaultLimit: 1}
	regional := domain.RegisteredLimit{
		ID: "regional", ServiceID: "service", RegionID: &region, ResourceName: "cores", DefaultLimit: -1, Description: &description,
	}
	require.False(t, resources.CreateRegisteredLimits([]domain.RegisteredLimit{first, first}))
	assert.Empty(t, resources.ListRegisteredLimits())
	missing := first
	missing.ID, missing.ServiceID = "missing", "absent"
	require.False(t, resources.CreateRegisteredLimits([]domain.RegisteredLimit{first, missing}))
	assert.Empty(t, resources.ListRegisteredLimits())
	require.True(t, resources.CreateRegisteredLimits([]domain.RegisteredLimit{first, regional}))
	region, description = "caller region", "caller description"
	current, found := resources.GetRegisteredLimit(regional.ID)
	require.True(t, found)
	require.NotNil(t, current.RegionID)
	require.NotNil(t, current.Description)
	assert.Equal(t, "region", *current.RegionID)
	assert.Equal(t, "original", *current.Description)
	*current.RegionID = "another caller"
	listed := resources.ListRegisteredLimits()
	require.Len(t, listed, 2)
	assert.Equal(t, "region", *listed[1].RegionID)
	duplicate := first
	duplicate.ID = regional.ID
	assert.False(t, resources.UpdateRegisteredLimit(duplicate))
	assert.False(t, resources.DeleteService("service"))
	assert.False(t, resources.DeleteRegion("region"))
	_, found = resources.GetService("service")
	assert.True(t, found)
	_, found = resources.GetRegion("region")
	assert.True(t, found)
	resources.Clear()
	assert.Empty(t, resources.ListRegisteredLimits())
}

func TestConcurrentRegisteredLimitCreatesHaveOneUniqueTupleWinner(t *testing.T) {
	resources := store.NewResources()
	require.True(t, resources.CreateService(domain.Service{ID: "service"}))
	const attempts = 16
	start := make(chan struct{})
	results := make(chan bool, attempts)
	for i := range attempts {
		go func() {
			<-start
			results <- resources.CreateRegisteredLimits([]domain.RegisteredLimit{{
				ID: fmt.Sprintf("id-%d", i), ServiceID: "service", ResourceName: "cores", DefaultLimit: 1,
			}})
		}()
	}
	close(start)
	winners := 0
	for range attempts {
		if <-results {
			winners++
		}
	}
	assert.Equal(t, 1, winners)
	assert.Len(t, resources.ListRegisteredLimits(), 1)
}
