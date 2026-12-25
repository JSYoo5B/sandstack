package network

import domain "github.com/JSYoo5B/sandstack/internal/domain/network"

// Bootstrap attributes belong to separate resource namespaces, even if two
// fixtures have the same public ID. Reset restores these values without changing
// the clock used by later client-created resources.
type fixtureStandardAttributes struct {
	segments map[string]domain.StandardAttributes
	pools    map[string]domain.StandardAttributes
	seed     domain.StandardAttributes
	external domain.StandardAttributes
	subnet   domain.StandardAttributes
	group    domain.StandardAttributes
	rules    map[string]domain.StandardAttributes
}

// Called only when construction or WithClock establishes a fixture baseline.
func (s *Service) captureFixtureAttributes() {
	group := s.securityGroups[s.defaultSecurityGroups[s.seed.ProjectID]]
	attributes := fixtureStandardAttributes{
		seed:     s.networks[s.seed.ID].StandardAttributes,
		external: s.networks[s.external.ID].StandardAttributes,
		subnet:   s.subnets[s.externalSubnet.ID].StandardAttributes,
		group:    group.StandardAttributes,
		rules:    make(map[string]domain.StandardAttributes, len(group.Rules)),
	}
	for _, rule := range group.Rules {
		attributes.rules[rule.ID] = rule.StandardAttributes
	}
	attributes.pools = make(map[string]domain.StandardAttributes, len(s.defaultPools))
	for _, pool := range s.defaultPools {
		attributes.pools[pool.ID] = s.subnetPools[pool.ID].StandardAttributes
	}
	attributes.segments = make(map[string]domain.StandardAttributes)
	for _, id := range []string{s.seed.ID, s.external.ID} {
		for _, segment := range s.networks[id].Segments {
			attributes.segments[segment.ID] = segment.StandardAttributes
		}
	}
	s.fixtureAttributes = attributes
}

// Called with the service write lock held, immediately after fixture rebuild.
func (s *Service) restoreFixtureAttributes() {
	seed := s.networks[s.seed.ID]
	seed.StandardAttributes = s.fixtureAttributes.seed
	s.networks[seed.ID] = seed
	if s.external.External {
		external := s.networks[s.external.ID]
		external.StandardAttributes = s.fixtureAttributes.external
		s.networks[external.ID] = external
	}
	if s.externalSubnet.ID != "" {
		subnet := s.subnets[s.externalSubnet.ID]
		subnet.StandardAttributes = s.fixtureAttributes.subnet
		s.subnets[subnet.ID] = subnet
	}
	for id, attributes := range s.fixtureAttributes.pools {
		pool := s.subnetPools[id]
		pool.StandardAttributes = attributes
		s.subnetPools[id] = pool
	}
	for _, id := range []string{s.seed.ID, s.external.ID} {
		for index, segment := range s.networks[id].Segments {
			s.networks[id].Segments[index].StandardAttributes = s.fixtureAttributes.segments[segment.ID]
		}
	}
	group := s.securityGroups[s.defaultSecurityGroups[s.seed.ProjectID]]
	group.StandardAttributes = s.fixtureAttributes.group
	for index := range group.Rules {
		group.Rules[index].StandardAttributes = s.fixtureAttributes.rules[group.Rules[index].ID]
	}
	s.securityGroups[group.ID] = group
}
