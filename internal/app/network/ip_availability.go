package network

import (
	"cmp"
	"math/big"
	"net/netip"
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
	Details     IPAvailabilityDetails
	Subnets     []SubnetIPAvailability
}

type SubnetIPAvailability struct {
	SubnetID   string
	SubnetName string
	CIDR       string
	IPVersion  int
	TotalIPs   *big.Int
	UsedIPs    int
	Details    IPAvailabilityDetails
}

// IPAvailabilityDetails counts a subnet or network twice: over its whole CIDRs
// and over its allocation pools alone.
type IPAvailabilityDetails struct {
	TotalInSubnet *big.Int
	TotalInPools  *big.Int
	UsedInSubnet  int
	UsedInPools   int
}

type IPAvailabilityFilter struct {
	NetworkIDs   []string
	NetworkNames []string
	ProjectIDs   []string
	TenantIDs    []string
	IPVersions   []string
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/network_ip_availability_db.py#L53-L182
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/network_ip_availability_details_db.py#L31-L228
func (s *Service) ListIPAvailabilities(filter IPAvailabilityFilter) []IPAvailability {
	s.mu.RLock()
	defer s.mu.RUnlock()

	used := make(map[string][]netip.Addr)
	for _, port := range s.ports {
		for _, fixedIP := range port.FixedIPs() {
			used[fixedIP.SubnetID] = append(used[fixedIP.SubnetID], fixedIP.Address)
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
			Details: IPAvailabilityDetails{TotalInSubnet: new(big.Int), TotalInPools: new(big.Int)},
		}
		for _, subnetID := range network.SubnetIDs {
			subnet := s.subnets[subnetID]
			version := prefixIPVersion(subnet.CIDR)
			if !matchesAnyValue(filter.IPVersions, strconv.Itoa(version)) {
				continue
			}
			entry := SubnetIPAvailability{
				SubnetID: subnet.ID, SubnetName: subnet.Name, CIDR: subnet.CIDR.String(),
				IPVersion: version, TotalIPs: allocatableAddresses(subnet), UsedIPs: len(used[subnet.ID]),
				Details: ipAvailabilityDetails(subnet, used[subnet.ID]),
			}
			availability.Details.add(entry.Details)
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
		return prefixAddresses(subnet.CIDR)
	}
	return pooledAddresses(subnet)
}

func prefixAddresses(prefix netip.Prefix) *big.Int {
	return new(big.Int).Lsh(big.NewInt(1), uint(prefix.Addr().BitLen()-prefix.Bits()))
}

func pooledAddresses(subnet domain.Subnet) *big.Int {
	total := new(big.Int)
	for _, pool := range subnet.AllocationPools {
		size := new(big.Int).SetBytes(pool.End.AsSlice())
		size.Sub(size, new(big.Int).SetBytes(pool.Start.AsSlice()))
		total.Add(total, size.Add(size, big.NewInt(1)))
	}
	return total
}

func ipAvailabilityDetails(subnet domain.Subnet, used []netip.Addr) IPAvailabilityDetails {
	details := IPAvailabilityDetails{
		TotalInSubnet: prefixAddresses(subnet.CIDR), TotalInPools: pooledAddresses(subnet),
		UsedInSubnet: len(used),
	}
	if subnet.CIDR.Addr().Is4() {
		details.TotalInSubnet.Sub(details.TotalInSubnet, big.NewInt(2))
	}
	for _, address := range used {
		if slices.ContainsFunc(subnet.AllocationPools, func(pool domain.AllocationPool) bool {
			return pool.Start.Compare(address) <= 0 && address.Compare(pool.End) <= 0
		}) {
			details.UsedInPools++
		}
	}
	return details
}

func (d *IPAvailabilityDetails) add(other IPAvailabilityDetails) {
	d.TotalInSubnet.Add(d.TotalInSubnet, other.TotalInSubnet)
	d.TotalInPools.Add(d.TotalInPools, other.TotalInPools)
	d.UsedInSubnet += other.UsedInSubnet
	d.UsedInPools += other.UsedInPools
}
