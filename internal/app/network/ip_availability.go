package network

import (
	"cmp"
	"encoding/binary"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type IPAvailability struct {
	NetworkID   string
	NetworkName string
	ProjectID   string
	TotalIPs    int
	UsedIPs     int
	Subnets     []SubnetIPAvailability
}

type SubnetIPAvailability struct {
	SubnetID   string
	SubnetName string
	CIDR       string
	IPVersion  int
	TotalIPs   int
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
			Subnets: []SubnetIPAvailability{},
		}
		for _, subnetID := range network.SubnetIDs {
			subnet := s.subnets[subnetID]
			if !matchesAnyValue(filter.IPVersions, "4") {
				continue
			}
			entry := SubnetIPAvailability{
				SubnetID: subnet.ID, SubnetName: subnet.Name, CIDR: subnet.CIDR.String(),
				IPVersion: 4, TotalIPs: allocatableAddresses(subnet), UsedIPs: used[subnet.ID],
			}
			availability.TotalIPs += entry.TotalIPs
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

func allocatableAddresses(subnet domain.Subnet) int {
	if len(subnet.AllocationPools) == 0 {
		return 1 << (32 - subnet.CIDR.Bits())
	}
	total := 0
	for _, pool := range subnet.AllocationPools {
		total += int(binary.BigEndian.Uint32(pool.End.AsSlice())-binary.BigEndian.Uint32(pool.Start.AsSlice())) + 1
	}
	return total
}
