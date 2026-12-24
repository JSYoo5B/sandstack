package placement_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	"github.com/JSYoo5B/sandstack/internal/app/placement"
	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
)

const (
	hostA      = "00000000-0000-4000-8000-00000000000a"
	hostB      = "00000000-0000-4000-8000-00000000000b"
	numaA0     = "00000000-0000-4000-8000-0000000000a0"
	numaA1     = "00000000-0000-4000-8000-0000000000a1"
	sharedDisk = "00000000-0000-4000-8000-00000000000d"
	aggregate  = "00000000-0000-4000-8000-0000000000e0"
	consumer   = "00000000-0000-4000-8000-0000000000c0"
)

type CandidateSuite struct {
	suite.Suite
	service *placement.Service
}

func TestCandidateSuite(t *testing.T) { suite.Run(t, new(CandidateSuite)) }

func (s *CandidateSuite) SetupTest() {
	next := 0
	s.service = placement.New(func() time.Time { return time.Unix(0, 0) }, func() string {
		next++
		return fmt.Sprintf("generated-%d", next)
	})
}

func (s *CandidateSuite) provide(uuid, parent string, amounts map[string]int, traits ...string) {
	s.T().Helper()
	request := placement.NewProvider{UUID: uuid, Name: uuid}
	if parent != "" {
		request.ParentUUID = &parent
	}
	_, err := s.service.CreateProvider(request)
	s.Require().NoError(err)
	inventories := []domain.Inventory{}
	for class, total := range amounts {
		inventories = append(inventories, domain.Inventory{
			ResourceClass: class, Total: total, MinUnit: 1, MaxUnit: total, StepSize: 1, AllocationRatio: 1,
		})
	}
	_, err = s.service.SetInventories(uuid, 0, inventories, placement.ReservedUpToTotal)
	s.Require().NoError(err)
	_, _, err = s.service.SetProviderTraits(uuid, traits, nil)
	s.Require().NoError(err)
}

func (s *CandidateSuite) share(uuids ...string) {
	s.T().Helper()
	for _, uuid := range uuids {
		_, err := s.service.SetAggregates(uuid, []string{aggregate}, nil)
		s.Require().NoError(err)
	}
}

func (s *CandidateSuite) search(query placement.CandidateQuery) ([]placement.Candidate, []placement.ProviderSummary) {
	s.T().Helper()
	query.NestedAware = true
	candidates, summaries, err := s.service.AllocationCandidates(query)
	s.Require().NoError(err)
	return candidates, summaries
}

// providersOf lists the providers that each candidate takes resources from.
func providersOf(candidates []placement.Candidate) [][]string {
	used := [][]string{}
	for _, candidate := range candidates {
		var providers []string
		for _, held := range candidate.Allocations {
			providers = append(providers, held.ProviderUUID)
		}
		used = append(used, providers)
	}
	return used
}

func amounts(pairs ...any) []placement.ResourceAmount {
	var resources []placement.ResourceAmount
	for i := 0; i < len(pairs); i += 2 {
		resources = append(resources, placement.ResourceAmount{Class: pairs[i].(string), Amount: pairs[i+1].(int)})
	}
	return resources
}

func (s *CandidateSuite) TestUnsuffixedGroupSpansATree() {
	s.provide(hostA, "", map[string]int{"DISK_GB": 100})
	s.provide(numaA0, hostA, map[string]int{"VCPU": 4})
	s.provide(numaA1, hostA, map[string]int{"VCPU": 4}, "HW_CPU_X86_AVX2")
	s.provide(hostB, "", map[string]int{"VCPU": 4})

	all, summaries := s.search(placement.CandidateQuery{Groups: []placement.RequestGroup{
		{Resources: amounts("VCPU", 2, "DISK_GB", 10)},
	}})
	required, _ := s.search(placement.CandidateQuery{Groups: []placement.RequestGroup{
		{Resources: amounts("VCPU", 2, "DISK_GB", 10), Required: [][]string{{"HW_CPU_X86_AVX2"}}},
	}})
	forbidden, _ := s.search(placement.CandidateQuery{Groups: []placement.RequestGroup{
		{Resources: amounts("VCPU", 2, "DISK_GB", 10), ForbiddenTraits: []string{"HW_CPU_X86_AVX2"}},
	}})

	s.Equal([][]string{{numaA0, hostA}, {numaA1, hostA}}, providersOf(all))
	s.Len(summaries, 3)
	s.Equal([][]string{{numaA1, hostA}}, providersOf(required))
	s.Equal([][]string{{numaA0, hostA}}, providersOf(forbidden))
}

func (s *CandidateSuite) TestSuffixedGroupsFollowThePolicyAndSubtree() {
	s.provide(hostA, "", map[string]int{"DISK_GB": 100})
	s.provide(numaA0, hostA, map[string]int{"VCPU": 4, "MEMORY_MB": 1024})
	s.provide(numaA1, hostA, map[string]int{"VCPU": 4, "MEMORY_MB": 1024})
	query := placement.CandidateQuery{Groups: []placement.RequestGroup{
		{Suffix: "_CPU", Resources: amounts("VCPU", 3)}, {Suffix: "_CPU2", Resources: amounts("VCPU", 1)},
	}}

	shared, _ := s.search(query)
	query.Isolate = true
	isolated, _ := s.search(query)
	query.Isolate, query.SameSubtrees = false, [][]string{{"_CPU", "_CPU2"}}
	together, _ := s.search(query)
	query.Groups[1].Resources = amounts("VCPU", 2)
	crowded, _ := s.search(query)

	s.Equal([][]string{{numaA0}, {numaA0, numaA1}, {numaA1, numaA0}, {numaA1}}, providersOf(shared))
	s.Equal(amounts("VCPU", 4), shared[0].Allocations[0].Resources)
	s.Equal([][]string{{numaA0, numaA1}, {numaA1, numaA0}}, providersOf(isolated))
	s.Equal([][]string{{numaA0}, {numaA1}}, providersOf(together))
	s.Empty(crowded)
}

func (s *CandidateSuite) TestSharingProviderServesItsAggregate() {
	s.provide(hostA, "", map[string]int{"VCPU": 4})
	s.provide(hostB, "", map[string]int{"VCPU": 4})
	s.provide(sharedDisk, "", map[string]int{"DISK_GB": 100}, domain.TraitSharesViaAggregate)
	s.share(hostA, sharedDisk)

	candidates, summaries := s.search(placement.CandidateQuery{Groups: []placement.RequestGroup{
		{Resources: amounts("VCPU", 1, "DISK_GB", 10)},
	}})

	s.Equal([][]string{{hostA, sharedDisk}}, providersOf(candidates))
	s.Len(summaries, 2)
}

func (s *CandidateSuite) TestRootTraitsTreesAndLimit() {
	s.provide(hostA, "", map[string]int{"VCPU": 4}, "COMPUTE_NODE")
	s.provide(hostB, "", map[string]int{"VCPU": 4})
	group := placement.RequestGroup{Resources: amounts("VCPU", 1)}

	marked, _ := s.search(placement.CandidateQuery{
		Groups: []placement.RequestGroup{group}, RootRequired: []string{"COMPUTE_NODE"},
	})
	unmarked, _ := s.search(placement.CandidateQuery{
		Groups: []placement.RequestGroup{group}, RootForbidden: []string{"COMPUTE_NODE"},
	})
	limited, described := s.search(placement.CandidateQuery{Groups: []placement.RequestGroup{group}, Limit: 1})
	group.InTree = hostB
	inTree, _ := s.search(placement.CandidateQuery{Groups: []placement.RequestGroup{group}})

	s.Equal([][]string{{hostA}}, providersOf(marked))
	s.Equal([][]string{{hostB}}, providersOf(unmarked))
	s.Equal([][]string{{hostA}}, providersOf(limited))
	s.Len(described, 1)
	s.Equal([][]string{{hostB}}, providersOf(inTree))
}

func (s *CandidateSuite) TestOlderClientsDoNotSeeSplitTrees() {
	s.provide(hostA, "", map[string]int{"DISK_GB": 100, "VCPU": 1})
	s.provide(numaA0, hostA, map[string]int{"VCPU": 4})

	candidates, summaries, err := s.service.AllocationCandidates(placement.CandidateQuery{
		Groups: []placement.RequestGroup{{Resources: amounts("VCPU", 1, "DISK_GB", 10)}},
	})

	s.Require().NoError(err)
	s.Equal([][]string{{hostA}}, providersOf(candidates))
	s.Len(summaries, 1)
}

func TestReplaceAllocationsAcceptsASmallerExcess(t *testing.T) {
	service := placement.New(func() time.Time { return time.Unix(0, 0) }, func() string { return hostA })
	_, err := service.CreateProvider(placement.NewProvider{UUID: hostA, Name: "host"})
	require.NoError(t, err)
	inventory := domain.Inventory{
		ResourceClass: "VCPU", Total: 8, MinUnit: 1, MaxUnit: 8, StepSize: 1, AllocationRatio: 1,
	}
	provider, err := service.AddInventory(hostA, inventory, placement.ReservedUpToTotal)
	require.NoError(t, err)
	hold := func(amount int) error {
		return service.ReplaceAllocations([]placement.ConsumerAllocations{{
			ConsumerUUID: consumer,
			Providers:    []placement.ProviderResources{{ProviderUUID: hostA, Resources: amounts("VCPU", amount)}},
		}}, placement.IgnoreGeneration)
	}
	require.NoError(t, hold(8))
	inventory.Total = 4
	_, err = service.UpdateInventory(hostA, provider.Generation+1, inventory, placement.ReservedUpToTotal)
	require.NoError(t, err)

	reduced := hold(6)
	raised := hold(7)

	assert.NoError(t, reduced)
	assert.ErrorIs(t, raised, placement.ErrInvalidInventory)
	assert.EqualError(t, raised, "Unable to create allocation for 'VCPU' on resource provider '"+hostA+
		"'. The requested amount would exceed the capacity.")
}

func (s *CandidateSuite) provideDevices(count int) {
	s.T().Helper()
	s.provide(hostA, "", nil)
	for i := range count {
		s.provide(fmt.Sprintf("00000000-0000-4000-8000-%012d", i), hostA, map[string]int{"VGPU": 1})
	}
}

func deviceQuery(groups int) placement.CandidateQuery {
	query := placement.CandidateQuery{Isolate: true, NestedAware: true}
	for i := range groups {
		query.Groups = append(query.Groups, placement.RequestGroup{
			Suffix: fmt.Sprint(i + 1), Resources: amounts("VGPU", 1),
		})
	}
	return query
}

func (s *CandidateSuite) TestSearchWithoutALimitEnds() {
	s.provideDevices(12)
	separate := deviceQuery(8)
	separate.SameSubtrees = [][]string{{"1", "2"}}

	many, summaries, err := s.service.AllocationCandidates(deviceQuery(8))
	s.Require().NoError(err)
	none, _, err := s.service.AllocationCandidates(separate)
	s.Require().NoError(err)

	s.Len(many, 100_000)
	s.Len(summaries, 13)
	s.Empty(none)
}

// The race detector finds state that a search shares with other requests.
func (s *CandidateSuite) TestSearchRunsBesideChanges() {
	s.provideDevices(4)
	const device = "00000000-0000-4000-8000-000000000000"
	var changing sync.WaitGroup
	changing.Go(func() {
		for i := range 50 {
			_, _, err := s.service.SetProviderTraits(device, [][]string{nil, {"HW_NUMA_ROOT"}}[i%2], nil)
			s.NoError(err)
			s.service.ReportHost(reportedHost(), []domain.Claim{claimOf(i + 1)})
		}
	})

	for range 50 {
		candidates, _, err := s.service.AllocationCandidates(deviceQuery(2))
		s.Require().NoError(err)
		s.Len(candidates, 4*3)
	}
	changing.Wait()
}
