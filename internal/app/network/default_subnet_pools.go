package network

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// WithDefaultSubnetPools starts the service with shared default subnet pools
// and marks its external network as the default one, which is what building a
// project's first network needs.
func (s *Service) WithDefaultSubnetPools(pools ...domain.SubnetPool) *Service {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.defaultPools = pools
	s.external.IsDefault = s.external.External
	s.restoreFixtures()
	s.captureFixtureAttributes()
	return s
}

func (s *Service) restoreDefaultSubnetPools() {
	for _, pool := range s.defaultPools {
		pool.IsDefault = true
		pool.Prefixes = slices.Clone(pool.Prefixes)
		pool.StandardAttributes = s.newStandardAttributes(0)
		s.subnetPools[pool.ID] = pool
		id := fixturePolicyID(domain.RBACActionAccessShared, pool.ID)
		s.rbacPolicies[id] = domain.RBACPolicy{
			ID: id, ProjectID: pool.ProjectID, ObjectType: domain.RBACObjectSubnetPool, ObjectID: pool.ID,
			TargetProject: domain.RBACTargetAllProjects, Action: domain.RBACActionAccessShared,
		}
	}
}
