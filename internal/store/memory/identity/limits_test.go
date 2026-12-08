package identity_test

import (
	"fmt"
	"testing"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLimitStorageAtomicityDetachedPointersAndRegistrationReferences(t *testing.T) {
	resources := store.NewResources()
	require.True(t, resources.CreateService(domain.Service{ID: "service"}))
	registration := domain.RegisteredLimit{ID: "registration", ServiceID: "service", ResourceName: "cores"}
	require.True(t, resources.CreateRegisteredLimits([]domain.RegisteredLimit{registration}))
	project, description := "project", "original"
	first := domain.Limit{ID: "first", RegisteredLimitID: registration.ID, ProjectID: &project, Description: &description}
	second := first
	second.ID = "second"
	require.False(t, resources.CreateLimits([]domain.Limit{first, second}))
	assert.Empty(t, resources.ListLimits())
	second.RegisteredLimitID = "absent"
	require.False(t, resources.CreateLimits([]domain.Limit{first, second}))
	assert.Empty(t, resources.ListLimits())
	require.True(t, resources.CreateLimits([]domain.Limit{first}))
	project, description = "caller project", "caller description"
	current, found := resources.GetLimit(first.ID)
	require.True(t, found)
	assert.Equal(t, "project", *current.ProjectID)
	assert.Equal(t, "original", *current.Description)
	*current.Description = "detached"
	assert.Equal(t, "original", *resources.ListLimits()[0].Description)
	assert.False(t, resources.UpdateRegisteredLimit(registration))
	assert.False(t, resources.DeleteRegisteredLimit(registration.ID))
	require.True(t, resources.DeleteLimit(first.ID))
	assert.True(t, resources.DeleteRegisteredLimit(registration.ID))
	resources.Clear()
	assert.Empty(t, resources.ListLimits())
}

func TestLimitProjectCleanupLeavesDomainOwnedRows(t *testing.T) {
	resources := store.NewResources()
	require.True(t, resources.CreateService(domain.Service{ID: "service"}))
	require.True(t, resources.CreateRegisteredLimits([]domain.RegisteredLimit{{
		ID: "registration", ServiceID: "service", ResourceName: "cores",
	}}))
	require.True(t, resources.CreateDomain(domain.DomainRecord{ID: "domain", Name: "domain"}))
	require.True(t, resources.CreateProject(domain.ProjectRecord{ID: "project", DomainID: "domain", Name: "project"}))
	project, owner := "project", "domain"
	require.True(t, resources.CreateLimits([]domain.Limit{
		{ID: "project-limit", RegisteredLimitID: "registration", ProjectID: &project},
		{ID: "domain-limit", RegisteredLimitID: "registration", DomainID: &owner},
	}))
	require.True(t, resources.DeleteDomain(owner))
	_, found := resources.GetLimit("project-limit")
	assert.False(t, found)
	remaining, found := resources.GetLimit("domain-limit")
	require.True(t, found)
	assert.Equal(t, owner, *remaining.DomainID)
	assert.False(t, resources.DeleteRegisteredLimit("registration"))
	resources.Clear()
	assert.Empty(t, resources.ListLimits())
}

func TestConcurrentLimitCreatesHaveOneOwnerTupleWinner(t *testing.T) {
	resources := store.NewResources()
	require.True(t, resources.CreateService(domain.Service{ID: "service"}))
	require.True(t, resources.CreateRegisteredLimits([]domain.RegisteredLimit{{
		ID: "registration", ServiceID: "service", ResourceName: "cores",
	}}))
	const attempts = 16
	start := make(chan struct{})
	results := make(chan bool, attempts)
	for i := range attempts {
		go func() {
			<-start
			owner := "project"
			results <- resources.CreateLimits([]domain.Limit{{
				ID: fmt.Sprint(i), RegisteredLimitID: "registration", ProjectID: &owner,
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
	assert.Len(t, resources.ListLimits(), 1)
}
