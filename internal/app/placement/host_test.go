package placement_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/app/placement"
	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
)

func reportedHost(traits ...string) domain.Host {
	return domain.Host{
		UUID: hostA, Name: "host", Traits: traits,
		Inventories: []domain.Inventory{{
			ResourceClass: "VCPU", Total: 1, MinUnit: 1, MaxUnit: 1, StepSize: 1, AllocationRatio: 1,
		}},
	}
}

func claimOf(amount int) domain.Claim {
	return domain.Claim{
		ConsumerUUID: consumer, ProjectID: "project", UserID: "user",
		Resources: []domain.ClaimedResource{{Class: "VCPU", Amount: amount}},
	}
}

func TestReportHostKeepsWhatClientsChange(t *testing.T) {
	service := placement.New(func() time.Time { return time.Unix(0, 0) }, func() string { return hostB })
	service.ReportHost(reportedHost("COMPUTE_NODE"), []domain.Claim{claimOf(4)})
	first, err := service.Provider(hostA)
	require.NoError(t, err)
	service.EnsureTrait("CUSTOM_FAST")
	_, _, err = service.SetProviderTraits(hostA, []string{"COMPUTE_NODE", "CUSTOM_FAST"}, nil)
	require.NoError(t, err)
	require.NoError(t, service.DeleteAllocations(consumer))
	changed, err := service.Provider(hostA)
	require.NoError(t, err)

	service.ReportHost(reportedHost("COMPUTE_NODE"), []domain.Claim{claimOf(4)})
	same, err := service.Provider(hostA)
	require.NoError(t, err)
	released := service.ConsumerAllocations(consumer)
	service.ReportHost(reportedHost("COMPUTE_NODE", "COMPUTE_STATUS_DISABLED"), []domain.Claim{claimOf(2)})
	_, traits, err := service.ProviderTraits(hostA)
	require.NoError(t, err)

	assert.Positive(t, first.Generation)
	assert.Equal(t, changed.Generation, same.Generation)
	assert.Empty(t, released)
	names := []string{}
	for _, trait := range traits {
		names = append(names, trait.Name)
	}
	assert.ElementsMatch(t, []string{"COMPUTE_NODE", "COMPUTE_STATUS_DISABLED", "CUSTOM_FAST"}, names)
	assert.Len(t, service.ConsumerAllocations(consumer), 1)
}

func TestRemoveHostDropsItsTree(t *testing.T) {
	service := placement.New(func() time.Time { return time.Unix(0, 0) }, func() string { return hostB })
	service.ReportHost(reportedHost(), []domain.Claim{claimOf(1)})
	parent := hostA
	_, err := service.CreateProvider(placement.NewProvider{UUID: numaA0, Name: "numa", ParentUUID: &parent})
	require.NoError(t, err)

	service.RemoveHost(hostA)

	remaining, err := service.Providers(placement.ProviderFilter{})
	require.NoError(t, err)
	assert.Empty(t, remaining)
	assert.Empty(t, service.ConsumerAllocations(consumer))

	service.ReportHost(reportedHost(), []domain.Claim{claimOf(1)})

	assert.Len(t, service.ConsumerAllocations(consumer), 1)
}

// A report follows every change to a server and lists all the others too, so
// what it allocates must not grow with the claims that stay the same.
func TestReportHostCostsFollowTheChange(t *testing.T) {
	const count = 400
	service := placement.New(func() time.Time { return time.Unix(0, 0) }, func() string { return hostB })
	claims := make([]domain.Claim, count)
	for i := range claims {
		claims[i] = claimOf(1)
		claims[i].ConsumerUUID = fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
	}
	service.ReportHost(reportedHost(), claims)

	unchanged := testing.AllocsPerRun(1, func() { service.ReportHost(reportedHost(), claims) })
	changed := testing.AllocsPerRun(1, func() {
		claims = slices.Delete(slices.Clone(claims), count/2, count/2+1)
		service.ReportHost(reportedHost(), claims)
	})

	assert.Less(t, unchanged, 20.0)
	assert.Less(t, changed, 20.0)
	assert.Empty(t, service.ConsumerAllocations(fmt.Sprintf("00000000-0000-4000-8000-%012d", count/2)))
	assert.Len(t, service.ConsumerAllocations(fmt.Sprintf("00000000-0000-4000-8000-%012d", count-1)), 1)
}
