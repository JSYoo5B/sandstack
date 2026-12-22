package network

import (
	"cmp"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func (s *Service) FloatingIPPools() []domain.Subnet {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var pools []domain.Subnet
	for _, subnet := range s.subnets {
		if s.networks[subnet.NetworkID].External && subnet.CIDR.Addr().Is4() {
			pools = append(pools, copySubnet(subnet))
		}
	}
	slices.SortFunc(pools, func(a, b domain.Subnet) int { return cmp.Compare(a.ID, b.ID) })
	return pools
}
