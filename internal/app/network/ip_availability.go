package network

import (
	"cmp"
	"math/big"
	"slices"
	"strconv"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type IPAvailability struct {
	NetworkID   string
	NetworkName string
	ProjectID   string
	TotalIPs    *big.Int
	UsedIPs     int
	Subnets     []SubnetIPAvailability
}

type SubnetIPAvailability struct {
	SubnetID   string
	SubnetName string
	CIDR       string
	IPVersion  int
	TotalIPs   *big.Int
	UsedIPs    int
}

type IPAvailabilityFilter struct {
	NetworkIDs   []string
	NetworkNames []string
	ProjectIDs   []string
	TenantIDs    []string
	IPVersions   []string
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/network_ip_availability_db.py#L53-L182
func (s *Service) ListIPAvailabilities(filter IPAvailabilityFilter) []IPAvailability {
	s.mu.RLock()
	defer s.mu.RUnlock()

	used := make(map[string]int)
	for _, port := range s.ports {
		for _, fixedIP := range port.FixedIPs() {
			used[fixedIP.SubnetID]++
		}
	}
	availabilities := []IPAvailability{}
	for _, network := range s.networks {
		if !matchesAnyValue(filter.NetworkIDs, network.ID) ||
			!matchesAnyValue(filter.NetworkNames, network.Name) ||
			!matchesAnyValue(filter.ProjectIDs, network.ProjectID) ||
			!matchesAnyValue(filter.TenantIDs, network.ProjectID) {
			continue
		}
		availability := IPAvailability{
			NetworkID: network.ID, NetworkName: network.Name, ProjectID: network.ProjectID,
			Subnets: []SubnetIPAvailability{}, TotalIPs: new(big.Int),
		}
		for _, subnetID := range network.SubnetIDs {
			subnet := s.subnets[subnetID]
			version := prefixIPVersion(subnet.CIDR)
			if !matchesAnyValue(filter.IPVersions, strconv.Itoa(version)) {
				continue
			}
			entry := SubnetIPAvailability{
				SubnetID: subnet.ID, SubnetName: subnet.Name, CIDR: subnet.CIDR.String(),
				IPVersion: version, TotalIPs: allocatableAddresses(subnet), UsedIPs: used[subnet.ID],
			}
			availability.TotalIPs.Add(availability.TotalIPs, entry.TotalIPs)
			availability.UsedIPs += entry.UsedIPs
			availability.Subnets = append(availability.Subnets, entry)
		}
		if filter.IPVersions != nil && len(availability.Subnets) == 0 {
			continue
		}
		availabilities = append(availabilities, availability)
	}
	slices.SortFunc(availabilities, func(a, b IPAvailability) int {
		return cmp.Compare(a.NetworkID, b.NetworkID)
	})
	return availabilities
}

func allocatableAddresses(subnet domain.Subnet) *big.Int {
	if len(subnet.AllocationPools) == 0 {
		return new(big.Int).Lsh(big.NewInt(1), uint(subnet.CIDR.Addr().BitLen()-subnet.CIDR.Bits()))
	}
	total := new(big.Int)
	for _, pool := range subnet.AllocationPools {
		size := new(big.Int).SetBytes(pool.End.AsSlice())
		size.Sub(size, new(big.Int).SetBytes(pool.Start.AsSlice()))
		total.Add(total, size.Add(size, big.NewInt(1)))
	}
	return total
}
